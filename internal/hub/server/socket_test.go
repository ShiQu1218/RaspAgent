package server

import (
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestSocketPublicationPreservesExistingFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hub.sock")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	listener, err := listenUnix(path)
	if err == nil {
		listener.Close()
		t.Fatal("replaced existing socket path")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
		t.Fatalf("existing file = %q, %v", data, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("staging directories leaked: %v, %v", entries, err)
	}
	if err := ListenUnix(filepath.Join(dir, "missing", "hub.sock"), http.NotFoundHandler()); err == nil {
		t.Fatal("missing socket parent accepted")
	}
}

type closingListener struct {
	net.Listener
	err   error
	calls int
}

func (l *closingListener) Close() error { l.calls++; return l.err }

func TestPublishedSocketCloseRemovesOnlyPublishedPath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "published")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("listener close failed")
	listener := &closingListener{err: failure}
	published := &publishedSocket{Listener: listener, path: path}
	if err := published.Close(); !errors.Is(err, failure) || listener.calls != 1 {
		t.Fatalf("close = %v, calls %d", err, listener.calls)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("published path survived: %v", err)
	}
	listener.err = nil
	if err := published.Close(); err != nil {
		t.Fatalf("already removed path = %v", err)
	}
}
