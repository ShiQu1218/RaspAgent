package winfiles

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ShiQu1218/raspberry-agent/internal/api"
)

type handler struct {
	mu     sync.RWMutex
	config string
	shares []api.Share
	files  map[string]*FS
	err    error
}

func NewHandler(configPath string) http.Handler {
	h := &handler{config: configPath, shares: []api.Share{}, files: map[string]*FS{}}
	file, err := os.Open(configPath)
	if errors.Is(err, os.ErrNotExist) {
		return h
	}
	if err != nil {
		h.err = err
		return h
	}
	defer file.Close()
	shares, err := decodeShares(io.LimitReader(file, 65537))
	if err == nil {
		h.files, err = prepareShares(shares)
	}
	if err == nil {
		h.shares = shares
	}
	h.err = err
	return h
}

func decodeShares(r io.Reader) ([]api.Share, error) {
	var shares []api.Share
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(&shares); err != nil {
		return nil, err
	}
	if shares == nil {
		return nil, ErrInvalidName
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return nil, ErrInvalidName
	}
	return shares, nil
}

func prepareShares(shares []api.Share) (map[string]*FS, error) {
	result := map[string]*FS{}
	for _, s := range shares {
		if !utf8.ValidString(s.Name) || utf8.RuneCountInString(s.Name) < 1 || utf8.RuneCountInString(s.Name) > 64 || !filepath.IsAbs(s.Path) || result[s.Name] != nil {
			return nil, ErrInvalidName
		}
		for _, c := range s.Name {
			if c < 32 {
				return nil, ErrInvalidName
			}
		}
		f := New([]string{s.Path})
		if f.err != nil {
			return nil, f.err
		}
		result[s.Name] = f
	}
	return result, nil
}

func (h *handler) save(shares []api.Share) error {
	data, err := json.Marshal(shares)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(h.config), ".shares-*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err := os.Remove(f.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("Remove shares temporary file: %v", err)
		}
	}()
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), h.config)
}

func jsonResponse(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("Write file response: %v", err)
	}
}

func fileError(w http.ResponseWriter, err error) {
	status, code, message := 500, "files_unavailable", "File operation failed"
	switch {
	case errors.Is(err, ErrOutsideRoot):
		status, code, message = 400, "outside_root", ErrOutsideRoot.Error()
	case errors.Is(err, ErrInvalidName):
		status, code, message = 400, "invalid_name", ErrInvalidName.Error()
	case errors.Is(err, ErrExists):
		status, code, message = 409, "file_exists", ErrExists.Error()
	case errors.Is(err, os.ErrNotExist):
		status, code, message = 404, "not_found", "Shared file or folder was not found"
	case errors.Is(err, os.ErrPermission):
		status, code, message = 403, "file_denied", "File access was denied"
	default:
		log.Printf("File operation: %v", err)
	}
	jsonResponse(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/browse" || r.URL.Path == "/browse/folder" {
		h.browse(w, r)
		return
	}
	if r.URL.Path == "/shares" && r.Method == http.MethodPut {
		r.Body = http.MaxBytesReader(w, r.Body, 65536)
		shares, err := decodeShares(r.Body)
		if err != nil {
			fileError(w, ErrInvalidName)
			return
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		files, err := prepareShares(shares)
		if err != nil {
			fileError(w, err)
			return
		}
		if err := h.save(shares); err != nil {
			fileError(w, err)
			return
		}
		h.shares, h.files, h.err = shares, files, nil
		jsonResponse(w, 200, shares)
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.err != nil {
		log.Printf("Load shared folders: %v", h.err)
		jsonResponse(w, 503, map[string]any{"error": map[string]string{"code": "shares_unavailable", "message": "Shared folder configuration is unavailable"}})
		return
	}
	if r.URL.Path == "/shares" && r.Method == http.MethodGet {
		jsonResponse(w, 200, h.shares)
		return
	}
	if r.URL.Path != "/files" && r.URL.Path != "/files/content" && r.URL.Path != "/files/folder" && r.URL.Path != "/files/archive" {
		http.NotFound(w, r)
		return
	}
	q, err := urlQuery(r)
	if err != nil {
		fileError(w, err)
		return
	}
	f := h.files[q.share]
	if f == nil {
		fileError(w, os.ErrNotExist)
		return
	}
	if r.URL.Path == "/files/folder" || r.URL.Path == "/files/archive" {
		h.transfer(w, r, f, q)
		return
	}
	if r.URL.Path == "/files" && r.Method == http.MethodGet {
		entries, err := f.List(q.path)
		if err != nil {
			fileError(w, err)
			return
		}
		jsonResponse(w, 200, entries)
		return
	}
	if r.URL.Path != "/files/content" {
		w.WriteHeader(405)
		return
	}
	c := http.NewResponseController(w)
	if err := c.SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		fileError(w, err)
		return
	}
	switch r.Method {
	case http.MethodGet:
		file, err := f.Open(q.path)
		if err != nil {
			fileError(w, err)
			return
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil {
			fileError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
		if _, err := io.Copy(w, file); err != nil {
			log.Printf("Stream download: %v", err)
			panic(http.ErrAbortHandler)
		}
	case http.MethodPut:
		// The service read timeout must not limit the duration of a streamed upload.
		if err := c.SetReadDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
			fileError(w, err)
			return
		}
		u, err := f.Create(q.path, q.overwrite)
		if err != nil {
			fileError(w, err)
			return
		}
		defer func() {
			if err := u.Close(); err != nil {
				log.Printf("Clean upload: %v", err)
			}
		}()
		n, err := io.Copy(u, r.Body)
		if err == nil && r.ContentLength >= 0 && n != r.ContentLength {
			err = io.ErrUnexpectedEOF
		}
		if err == nil {
			err = r.Context().Err()
		}
		if err != nil {
			jsonResponse(w, 400, map[string]any{"error": map[string]string{"code": "upload_incomplete", "message": "Upload was interrupted; no file was published"}})
			return
		}
		info, err := u.Commit()
		if err != nil {
			fileError(w, err)
			return
		}
		jsonResponse(w, 201, info)
	case http.MethodDelete:
		if err := f.Delete(q.path); err != nil {
			fileError(w, err)
			return
		}
		w.WriteHeader(204)
	default:
		w.WriteHeader(405)
	}
}

type fileQuery struct {
	share, path string
	overwrite   bool
}

func urlQuery(r *http.Request) (fileQuery, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return fileQuery{}, ErrInvalidName
	}
	result := fileQuery{share: q.Get("share"), path: q.Get("path")}
	for _, key := range []string{"share", "path", "overwrite", "confirmed"} {
		if len(q[key]) > 1 {
			return result, ErrInvalidName
		}
	}
	if result.share == "" || (r.URL.Path == "/files/content" || r.URL.Path == "/files/folder") && (result.path == "" || result.path == ".") {
		return result, ErrInvalidName
	}
	for _, key := range []string{"overwrite", "confirmed"} {
		if q.Has(key) && q.Get(key) != "true" && q.Get(key) != "false" {
			return result, ErrInvalidName
		}
	}
	result.overwrite = q.Get("overwrite") == "true"
	return result, nil
}
