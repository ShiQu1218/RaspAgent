// Package modelproxy provides a revocable, single-engine model endpoint per session.
package modelproxy

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"
)

type Proxy struct {
	URL      string
	Token    string
	mu       sync.Mutex
	closed   bool
	server   *http.Server
	cancel   context.CancelFunc
	upstream http.Handler
	basePath string
}

func New(engineID, basePath string, upstream http.Handler) (*Proxy, error) {
	if engineID == "" || upstream == nil {
		return nil, errors.New("model engine is required")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &Proxy{URL: "http://" + listener.Addr().String(), Token: rand.Text(), upstream: upstream, basePath: strings.TrimRight(basePath, "/"), cancel: cancel}
	p.server = &http.Server{Handler: p, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute, BaseContext: func(net.Listener) context.Context { return ctx }}
	go func() {
		if err := p.server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			cancel()
		}
	}()
	return p, nil
}
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if token == "" {
		token = r.Header.Get("x-api-key")
	}
	if closed || subtle.ConstantTimeCompare([]byte(token), []byte(p.Token)) != 1 {
		http.Error(w, "invalid session token", 401)
		return
	}
	if (r.Method != "GET" && r.Method != "POST") || !strings.HasPrefix(r.URL.Path, "/v1/") || path.Clean(r.URL.Path) != r.URL.Path || strings.ContainsAny(r.URL.Path, "\\\x00") || r.URL.RawQuery != "" {
		http.Error(w, "model path required", 403)
		return
	}
	req := r.Clone(r.Context())
	req.Header = r.Header.Clone()
	req.Header.Del("Authorization")
	req.Header.Del("x-api-key")
	req.Header.Del("Cookie")
	req.Header.Del("Proxy-Authorization")
	if strings.HasSuffix(p.basePath, "/v1") {
		req.URL.Path = strings.TrimPrefix(req.URL.Path, "/v1")
	}
	req.URL.RawPath = ""
	p.upstream.ServeHTTP(w, req)
}
func (p *Proxy) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	p.cancel()
	return p.server.Close()
}
