package server

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

func ListenUnix(path string, h http.Handler) error {
	l, err := listenUnix(path)
	if err != nil {
		return err
	}
	defer l.Close()
	s := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second}
	return s.Serve(l)
}

type publishedSocket struct {
	net.Listener
	path string
}

func (l *publishedSocket) Close() error {
	err := l.Listener.Close()
	removeErr := os.Remove(l.path)
	if errors.Is(removeErr, os.ErrNotExist) {
		removeErr = nil
	}
	return errors.Join(err, removeErr)
}

func listenUnix(path string) (net.Listener, error) {
	// Publish only after chmod; a private staging directory closes the creation race.
	dir, err := os.MkdirTemp(filepath.Dir(path), ".hub-socket-")
	if err != nil {
		return nil, fmt.Errorf("create socket staging directory: %w", err)
	}
	defer os.RemoveAll(dir)
	staged := filepath.Join(dir, "socket")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: staged, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("listen on Unix socket: %w", err)
	}
	if err := os.Chmod(staged, 0600); err != nil {
		l.Close()
		return nil, fmt.Errorf("restrict Unix socket: %w", err)
	}
	// A hard link publishes atomically without replacing an existing socket or file.
	if err := os.Link(staged, path); err != nil {
		l.Close()
		return nil, fmt.Errorf("publish Unix socket: %w", err)
	}
	return &publishedSocket{Listener: l, path: path}, nil
}
