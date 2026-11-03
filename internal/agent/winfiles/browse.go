package winfiles

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

var errInvalidBrowsePath = errors.New("a local absolute folder path is required")

type browseFolder struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type browseResult struct {
	Path    string         `json:"path"`
	Parent  string         `json:"parent"`
	Folders []browseFolder `json:"folders"`
}

func browsePath(path string) (string, error) {
	if !filepath.IsAbs(path) || strings.HasPrefix(path, `\`) || strings.HasPrefix(strings.ReplaceAll(path, `\`, "/"), "//") || strings.Contains(path, "..") {
		return "", errInvalidBrowsePath
	}
	path = filepath.Clean(path)
	for current := path; ; current = filepath.Dir(current) {
		// Windows can mark a drive root hidden and system; it is still browsable.
		if current == filepath.Dir(current) {
			break
		}
		skip, err := skipBrowseFolder(current)
		if err != nil {
			return "", err
		}
		if skip {
			return "", errInvalidBrowsePath
		}
	}
	return path, nil
}

func browseError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errInvalidBrowsePath):
		jsonResponse(w, 400, map[string]any{"error": map[string]string{"code": "invalid_path", "message": err.Error()}})
	case errors.Is(err, os.ErrPermission):
		jsonResponse(w, 403, map[string]any{"error": map[string]string{"code": "access_denied", "message": "Folder access was denied"}})
	default:
		fileError(w, err)
	}
}

func (h *handler) browse(w http.ResponseWriter, r *http.Request) {
	if !(r.Method == "GET" && r.URL.Path == "/browse" || r.Method == "POST" && r.URL.Path == "/browse/folder") {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q["path"]) > 1 || len(q["name"]) > 1 {
		browseError(w, errInvalidBrowsePath)
		return
	}
	result := browseResult{Folders: []browseFolder{}}
	if q.Get("path") == "" && r.Method == "GET" {
		result.Folders, err = browseDrives()
	} else {
		result.Path, err = browsePath(q.Get("path"))
		if err == nil && r.Method == "POST" {
			name := q.Get("name")
			if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
				err = ErrInvalidName
			} else {
				_, err = validPath(name)
			}
			if err == nil {
				parent, openErr := os.OpenRoot(result.Path)
				err = openErr
				if err == nil {
					defer parent.Close()
					err = parent.Mkdir(name, 0700)
					if errors.Is(err, os.ErrExist) {
						err = ErrExists
					}
				}
				if err == nil {
					jsonResponse(w, 201, browseFolder{Name: name, Path: filepath.Join(result.Path, name)})
					return
				}
			}
		} else if err == nil {
			result.Parent = filepath.Dir(result.Path)
			if result.Parent == result.Path {
				result.Parent = ""
			}
			var entries []os.DirEntry
			entries, err = os.ReadDir(result.Path)
			if err == nil {
				for _, entry := range entries {
					path := filepath.Join(result.Path, entry.Name())
					skip, checkErr := skipBrowseFolder(path)
					if checkErr != nil || skip || !entry.IsDir() {
						continue
					}
					result.Folders = append(result.Folders, browseFolder{Name: entry.Name(), Path: path})
				}
			}
		}
	}
	if err != nil {
		browseError(w, err)
		return
	}
	sort.Slice(result.Folders, func(i, j int) bool {
		return strings.ToLower(result.Folders[i].Name) < strings.ToLower(result.Folders[j].Name)
	})
	jsonResponse(w, 200, result)
}
