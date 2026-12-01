package winfiles

import (
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/ShiQu1218/RaspAgent/internal/api"
)

var (
	ErrOutsideRoot = errors.New("path is outside the shared folder")
	ErrExists      = errors.New("file already exists; explicit overwrite confirmation is required")
	ErrInvalidName = errors.New("invalid Windows filename: reserved names, trailing dots or spaces, and special characters are not allowed")
)

const tempPrefix = ".raspagent-upload-"

type FS struct {
	roots []string
	err   error
}

// New overlays relative paths in root order; new files use the first matching parent.
func New(roots []string) *FS {
	f := &FS{}
	for _, root := range roots {
		canonical, err := canonicalPath(root)
		if err == nil {
			canonical, err = filepath.Abs(canonical)
		}
		if err == nil {
			err = cleanTemps(canonical)
		}
		if err != nil {
			f.err = err
			return f
		}
		f.roots = append(f.roots, canonical)
	}
	if len(roots) == 0 {
		f.err = ErrOutsideRoot
	}
	return f
}

func canonicalPath(path string) (string, error) {
	for range 255 {
		canonical, err := filepath.EvalSymlinks(path)
		if err == nil {
			path = canonical
		}
		// Go reports Windows junctions as irregular files; EvalSymlinks does not follow them.
		found := false
		for parent := path; parent != filepath.Dir(parent); parent = filepath.Dir(parent) {
			target, linkErr := os.Readlink(parent)
			if linkErr != nil {
				continue
			}
			suffix, relErr := filepath.Rel(parent, path)
			if relErr != nil {
				return "", relErr
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(parent), target)
			}
			path, found = filepath.Join(target, suffix), true
			break
		}
		if !found {
			return canonical, err
		}
	}
	return "", ErrOutsideRoot
}

func cleanTemps(path string) error {
	r, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer r.Close()
	return fs.WalkDir(r.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasPrefix(d.Name(), tempPrefix) && strings.HasSuffix(d.Name(), ".tmp") {
			return r.Remove(filepath.FromSlash(name))
		}
		return nil
	})
}

func validPath(name string) (string, error) {
	name = strings.ReplaceAll(name, `\`, "/")
	if strings.HasPrefix(name, "/") || len(name) >= 2 && name[1] == ':' {
		return "", ErrOutsideRoot
	}
	if !utf8.ValidString(name) {
		return "", ErrInvalidName
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return "", ErrOutsideRoot
		}
		if part == "" || part == "." {
			continue
		}
		base := strings.ToUpper(strings.SplitN(part, ".", 2)[0])
		reserved := base == "CON" || base == "PRN" || base == "AUX" || base == "NUL" || base == "CONIN$" || base == "CONOUT$"
		if strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT") {
			suffix := []rune(base[3:])
			reserved = reserved || len(suffix) == 1 && strings.ContainsRune("123456789¹²³", suffix[0])
		}
		if reserved || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || strings.HasPrefix(strings.ToLower(part), tempPrefix) {
			return "", ErrInvalidName
		}
		for _, c := range part {
			if c < 32 || strings.ContainsRune(`<>:"|?*`, c) {
				return "", ErrInvalidName
			}
		}
	}
	return filepath.Clean(filepath.FromSlash(name)), nil
}

func (f *FS) resolve(name string, create bool) (*os.Root, string, error) {
	if f.err != nil {
		return nil, "", f.err
	}
	name, err := validPath(name)
	if err != nil {
		return nil, "", err
	}
	var last error
	for _, base := range f.roots {
		full := filepath.Join(base, name)
		canonical, err := canonicalPath(full)
		if errors.Is(err, os.ErrNotExist) && create {
			// Resolve the parent even when the final name does not exist.
			canonical, err = canonicalPath(filepath.Dir(full))
			if err == nil {
				canonical = filepath.Join(canonical, filepath.Base(full))
			}
		}
		if err != nil {
			last = err
			continue
		}
		rel, err := filepath.Rel(base, canonical)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return nil, "", ErrOutsideRoot
		}
		r, err := os.OpenRoot(base)
		return r, rel, err
	}
	return nil, "", last
}

func entry(info os.FileInfo) api.FileEntry {
	return api.FileEntry{Name: info.Name(), IsDir: info.IsDir(), SizeBytes: info.Size(), ModifiedAt: info.ModTime().UTC()}
}

func (f *FS) Open(path string) (*os.File, error) {
	r, name, err := f.resolve(path, false)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	file, err := r.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = ErrInvalidName
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func (f *FS) List(path string) ([]api.FileEntry, error) {
	r, name, err := f.resolve(path, false)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	dir, err := r.Open(name)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	result := []api.FileEntry{}
	for _, d := range entries {
		if strings.HasPrefix(strings.ToLower(d.Name()), tempPrefix) {
			continue
		}
		if _, err := validPath(d.Name()); err != nil {
			continue
		}
		// Do not expose metadata through links that leave the share.
		check, _, err := f.resolve(filepath.Join(path, d.Name()), false)
		if errors.Is(err, ErrOutsideRoot) || errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		check.Close()
		info, err := r.Stat(filepath.Join(name, d.Name()))
		if err != nil {
			return nil, err
		}
		result = append(result, entry(info))
	}
	return result, nil
}

type Upload struct {
	file       *os.File
	parent     *os.Root
	temp, name string
	overwrite  bool
	link       func(string, string) error
}

func (f *FS) Create(path string, overwrite bool) (*Upload, error) {
	r, name, err := f.resolve(path, true)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if name == "." {
		return nil, ErrInvalidName
	}
	info, err := r.Stat(name)
	if err == nil {
		if !overwrite {
			return nil, ErrExists
		}
		if !info.Mode().IsRegular() {
			return nil, ErrInvalidName
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	parent, err := r.OpenRoot(filepath.Dir(name))
	if err != nil {
		return nil, err
	}
	temp := tempPrefix + rand.Text() + ".tmp"
	file, err := parent.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		parent.Close()
		return nil, err
	}
	return &Upload{file: file, parent: parent, temp: temp, name: filepath.Base(name), overwrite: overwrite, link: parent.Link}, nil
}

func (u *Upload) Write(p []byte) (int, error) { return u.file.Write(p) }

func (u *Upload) Commit() (api.FileEntry, error) {
	if err := u.file.Sync(); err != nil {
		return api.FileEntry{}, err
	}
	info, err := u.file.Stat()
	if err != nil {
		return api.FileEntry{}, err
	}
	if err := u.file.Close(); err != nil {
		return api.FileEntry{}, err
	}
	u.file = nil
	if u.overwrite {
		err = u.parent.Rename(u.temp, u.name)
	} else {
		// Hard linking publishes the complete file atomically without replacing a racing upload.
		// Exclusive creation preserves no-overwrite on filesystems without hard links.
		err = u.link(u.temp, u.name)
		if err != nil && !errors.Is(err, os.ErrExist) {
			err = u.copyExclusive()
		}
		if errors.Is(err, os.ErrExist) {
			return api.FileEntry{}, ErrExists
		}
		if err == nil {
			err = u.parent.Remove(u.temp)
		}
	}
	if err != nil {
		return api.FileEntry{}, err
	}
	u.temp = ""
	result := entry(info)
	result.Name = u.name
	return result, nil
}

func (u *Upload) Close() error {
	var err error
	if u.file != nil {
		err = u.file.Close()
		u.file = nil
	}
	if u.temp != "" {
		err = errors.Join(err, u.parent.Remove(u.temp))
		u.temp = ""
	}
	return errors.Join(err, u.parent.Close())
}

func (f *FS) Delete(path string) error {
	r, _, err := f.resolve(path, false)
	if err != nil {
		return err
	}
	defer r.Close()
	name, err := validPath(path)
	if err != nil {
		return err
	}
	if name == "." {
		return ErrOutsideRoot
	}
	info, err := r.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return ErrInvalidName
	}
	return r.Remove(name)
}

// shortcut: fallback exposes the file while copying; use a rooted no-replace rename when available.
func (u *Upload) copyExclusive() error {
	in, err := u.parent.Open(u.temp)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := u.parent.OpenFile(u.name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	err = errors.Join(copyErr, out.Sync(), out.Close())
	if err != nil {
		return errors.Join(err, u.parent.Remove(u.name))
	}
	return nil
}
