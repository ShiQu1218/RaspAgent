package session

import (
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

func localURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("invalid local URL")
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || !ip.IsLoopback() || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Fragment != "" || u.RawQuery != "" {
		return nil, errors.New("engine URL must use a literal loopback address")
	}
	return u, nil
}
func localClient() *http.Client {
	return &http.Client{Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: time.Second}).DialContext, IdleConnTimeout: time.Minute}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func (h *Helper) Proxy(id string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e := h.find(id)
		if e == nil {
			http.Error(w, "engine is stopped", 503)
			return
		}
		e.mu.Lock()
		ready := e.status.State == "ready"
		raw := e.definition.APIBase
		e.mu.Unlock()
		if !ready || raw == "" {
			http.Error(w, "engine is not ready", 503)
			return
		}
		target, err := localURL(raw)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		// LM Studio model metadata lives beside the OpenAI-compatible base.
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/models" {
			target.Path = ""
			target.RawPath = ""
		}
		for _, part := range strings.Split(r.URL.Path, "/") {
			if part == ".." || part == "." || strings.Contains(part, "\\") {
				http.Error(w, "invalid proxy path", 400)
				return
			}
		}
		proxy := httputil.NewSingleHostReverseProxy(target)
		proxy.Transport = h.localHTTP.Transport
		director := proxy.Director
		proxy.Director = func(req *http.Request) {
			director(req)
			req.Host = target.Host
			req.Header.Del("Authorization")
			req.Header.Del("Cookie")
			req.Header.Del("Forwarded")
			req.Header.Del("X-Forwarded-For")
		}
		proxy.ServeHTTP(w, r)
	})
}
