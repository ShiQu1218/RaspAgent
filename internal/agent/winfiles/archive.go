package winfiles

import (
	"archive/zip"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const extractSizeLimit int64 = 20 << 30
const extractEntryLimit = 100000

var errArchiveLimit = errors.New("archive exceeds 20 GiB or 100,000 entries")

type archiveConflict struct{ Paths []string }

func (e *archiveConflict) Error() string { return "archive conflicts with existing files" }

func (f *FS) CreateFolder(path string) (os.FileInfo, error) {
	r, name, err := f.resolve(path, true)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if name == "." {
		return nil, ErrInvalidName
	}
	if err := r.Mkdir(name, 0700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, ErrExists
		}
		return nil, err
	}
	return r.Stat(name)
}
func (f *FS) Archive(path string, w io.Writer) error {
	r, name, err := f.resolve(path, false)
	if err != nil {
		return err
	}
	defer r.Close()
	dir, err := r.OpenRoot(name)
	if err != nil {
		return err
	}
	defer dir.Close()
	z := zip.NewWriter(w)
	err = fs.WalkDir(dir.FS(), ".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == "." {
			return nil
		}
		if strings.HasPrefix(strings.ToLower(d.Name()), tempPrefix) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if _, err := validPath(path); err != nil {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		check, _, err := f.resolve(filepath.Join(name, filepath.FromSlash(path)), false)
		if errors.Is(err, ErrOutsideRoot) || errors.Is(err, os.ErrNotExist) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if err != nil {
			return err
		}
		check.Close()
		// Never follow links, including Windows junctions, while walking an archive.
		if d.Type()&os.ModeSymlink != 0 || d.Type()&os.ModeIrregular != 0 {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return nil
		}
		h, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		h.Name = filepath.ToSlash(path)
		h.Method = zip.Deflate
		if info.IsDir() {
			h.Name += "/"
		}
		out, err := z.CreateHeader(h)
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		in, err := dir.Open(filepath.FromSlash(path))
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, in)
		return errors.Join(copyErr, in.Close())
	})
	return errors.Join(err, z.Close())
}

// Extract stages and validates the entire archive before publishing any entry.
func (f *FS) Extract(path string, src io.Reader, overwrite bool) (resultErr error) {
	r, name, err := f.resolve(path, false)
	if err != nil {
		return err
	}
	defer r.Close()
	target, err := r.OpenRoot(name)
	if err != nil {
		return err
	}
	defer target.Close()
	stageName := tempPrefix + rand.Text() + ".tmp"
	if err := target.Mkdir(stageName, 0700); err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, target.RemoveAll(stageName)) }()
	stage, err := target.OpenRoot(stageName)
	if err != nil {
		return err
	}
	defer stage.Close()
	input, err := stage.OpenFile("archive.zip", os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer input.Close()
	n, err := io.Copy(input, io.LimitReader(src, extractSizeLimit+1))
	if err != nil {
		return err
	}
	if n > extractSizeLimit {
		return errArchiveLimit
	}
	z, err := zip.NewReader(input, n)
	if err != nil {
		return fmt.Errorf("%w: invalid zip", ErrInvalidName)
	}
	if len(z.File) > extractEntryLimit {
		return errArchiveLimit
	}
	var size uint64
	conflicts := []string{}
	seen := map[string]bool{}
	for _, e := range z.File {
		clean, err := validPath(e.Name)
		if err != nil {
			return err
		}
		if clean == "." {
			return ErrInvalidName
		}
		key := strings.ToLower(clean)
		if seen[key] {
			return ErrInvalidName
		}
		seen[key] = true
		if e.Mode()&os.ModeSymlink != 0 || !e.Mode().IsRegular() && !e.FileInfo().IsDir() {
			return ErrInvalidName
		}
		if e.UncompressedSize64 > uint64(extractSizeLimit)-size {
			return errArchiveLimit
		}
		size += e.UncompressedSize64
		info, err := target.Lstat(clean)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 || info.Mode()&os.ModeIrregular != 0 {
				return ErrOutsideRoot
			}
			if e.FileInfo().IsDir() != info.IsDir() {
				conflicts = append(conflicts, e.Name)
			} else if !info.IsDir() && !overwrite {
				conflicts = append(conflicts, e.Name)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		// Reject a linked ancestor even when the leaf does not yet exist.
		for p := filepath.Dir(clean); p != "."; p = filepath.Dir(p) {
			info, err := target.Lstat(p)
			if err == nil && (!info.IsDir() || info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0) {
				return ErrOutsideRoot
			}
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	if len(conflicts) > 0 {
		return &archiveConflict{conflicts}
	}
	if err := stage.Mkdir("files", 0700); err != nil {
		return err
	}
	staged, err := stage.OpenRoot("files")
	if err != nil {
		return err
	}
	defer staged.Close()
	var written int64
	for _, e := range z.File {
		clean, _ := validPath(e.Name)
		if e.FileInfo().IsDir() {
			if err := staged.MkdirAll(clean, 0700); err != nil {
				return err
			}
			continue
		}
		if err := staged.MkdirAll(filepath.Dir(clean), 0700); err != nil {
			return err
		}
		out, err := staged.OpenFile(clean, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		in, err := e.Open()
		if err != nil {
			out.Close()
			return err
		}
		n, copyErr := io.Copy(out, io.LimitReader(in, extractSizeLimit-written+1))
		written += n
		err = errors.Join(copyErr, in.Close(), out.Close())
		if written > extractSizeLimit {
			return errArchiveLimit
		}
		if err != nil {
			return fmt.Errorf("%w: invalid zip content", ErrInvalidName)
		}
	}
	for _, e := range z.File {
		clean, _ := validPath(e.Name)
		if e.FileInfo().IsDir() {
			if err := target.MkdirAll(clean, 0700); err != nil {
				return err
			}
			continue
		}
		if err := target.MkdirAll(filepath.Dir(clean), 0700); err != nil {
			return err
		}
		in, err := staged.Open(clean)
		if err != nil {
			return err
		}
		u, err := f.Create(filepath.Join(path, clean), overwrite)
		if err != nil {
			in.Close()
			return err
		}
		_, copyErr := io.Copy(u, in)
		err = errors.Join(copyErr, in.Close())
		if err == nil {
			_, err = u.Commit()
		}
		err = errors.Join(err, u.Close())
		if err != nil {
			return err
		}
	}
	return nil
}
func (h *handler) transfer(w http.ResponseWriter, r *http.Request, f *FS, q fileQuery) {
	c := http.NewResponseController(w)
	if err := c.SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		fileError(w, err)
		return
	}
	switch {
	case r.URL.Path == "/files/folder" && r.Method == "POST":
		info, err := f.CreateFolder(q.path)
		if err != nil {
			fileError(w, err)
			return
		}
		jsonResponse(w, 201, entry(info))
	case r.URL.Path == "/files/archive" && r.Method == "GET":
		check, name, err := f.resolve(q.path, false)
		if err != nil {
			fileError(w, err)
			return
		}
		dir, err := check.OpenRoot(name)
		check.Close()
		if err != nil {
			fileError(w, err)
			return
		}
		dir.Close()
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="folder.zip"`)
		w.WriteHeader(200)
		if err := f.Archive(q.path, w); err != nil {
			log.Printf("Stream folder archive: %v", err)
			panic(http.ErrAbortHandler)
		}
	case r.URL.Path == "/files/archive" && r.Method == "PUT":
		if err := c.SetReadDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
			fileError(w, err)
			return
		}
		err := f.Extract(q.path, r.Body, q.overwrite && r.URL.Query().Get("confirmed") == "true")
		var conflict *archiveConflict
		if errors.As(err, &conflict) {
			jsonResponse(w, 409, map[string]any{"error": map[string]any{"code": "file_exists", "message": err.Error(), "conflicts": conflict.Paths}})
			return
		}
		if errors.Is(err, errArchiveLimit) {
			jsonResponse(w, 413, map[string]any{"error": map[string]string{"code": "archive_limit", "message": err.Error()}})
			return
		}
		if err != nil {
			fileError(w, err)
			return
		}
		w.WriteHeader(201)
	default:
		w.WriteHeader(405)
	}
}
