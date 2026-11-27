package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
)

type Host interface {
	Start(context.Context, engines.Definition) error
	Stop(context.Context, string) error
	Status(context.Context, string) (Status, error)
	Logs(context.Context, string) ([]string, error)
	Proxy(string) http.Handler
	RunCommand(context.Context, string, time.Duration) (CommandResult, error)
}
type Client struct {
	base  string
	token string
	http  *http.Client
}

func NewClient(base, token string, transport http.RoundTripper) *Client {
	if transport == nil {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.Proxy = nil
		transport = t
	}
	return &Client{strings.TrimRight(base, "/"), token, &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func NewPipeClient() *Client { return NewClient("http://pipe", "", pipeTransport()) }
func (c *Client) call(ctx context.Context, method, path string, input, output any) error {
	// The helper answers bodiless routes without reading and closes its pipe, failing a request still writing.
	var body io.Reader = http.NoBody
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	ctx, cancel := context.WithTimeout(ctx, 125*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/engine-host"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, ErrNoUserSession) {
			return ErrNoUserSession
		}
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		var body struct {
			Error struct{ Code, Message string }
		}
		err := json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&body)
		if err == nil && body.Error.Code == "no_user_session" {
			return ErrNoUserSession
		}
		if err == nil && body.Error.Message != "" {
			return fmt.Errorf("engine host: %s", body.Error.Message)
		}
		return fmt.Errorf("engine host returned HTTP %d", res.StatusCode)
	}
	if output == nil {
		return nil
	}
	d := json.NewDecoder(io.LimitReader(res.Body, 32<<20))
	if err := d.Decode(output); err != nil {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return errors.New("invalid engine host response")
	}
	return nil
}
func (c *Client) Start(ctx context.Context, e engines.Definition) error {
	return c.call(ctx, "POST", "/start", e, nil)
}
func (c *Client) Stop(ctx context.Context, id string) error {
	return c.call(ctx, "POST", "/stop", map[string]string{"id": id}, nil)
}
func (c *Client) Status(ctx context.Context, id string) (Status, error) {
	var s Status
	err := c.call(ctx, "GET", "/status?id="+url.QueryEscape(id), nil, &s)
	return s, err
}
func (c *Client) Logs(ctx context.Context, id string) ([]string, error) {
	var lines []string
	err := c.call(ctx, "GET", "/logs?id="+url.QueryEscape(id), nil, &lines)
	return lines, err
}
func (c *Client) RunCommand(ctx context.Context, cmd string, timeout time.Duration) (CommandResult, error) {
	var result CommandResult
	err := c.call(ctx, "POST", "/command", commandRequest{cmd, timeout}, &result)
	return result, err
}
func (c *Client) AgentHandler() http.Handler {
	return c.Relay()
}
func (c *Client) Proxy(id string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target, err := url.Parse(c.base)
		if err != nil {
			http.Error(w, "invalid engine host URL", 502)
			return
		}
		proxy := httputil.NewSingleHostReverseProxy(target)
		proxy.Transport = c.http.Transport
		director := proxy.Director
		proxy.Director = func(req *http.Request) {
			director(req)
			req.URL.Path = "/engine-host/proxy/" + url.PathEscape(id) + r.URL.Path
			req.URL.RawPath = ""
			req.Header.Del("Authorization")
			if c.token != "" {
				req.Header.Set("Authorization", "Bearer "+c.token)
			}
		}
		proxy.ErrorHandler = hostProxyError
		proxy.ServeHTTP(w, r)
	})
}
func hostProxyError(w http.ResponseWriter, r *http.Request, err error) {
	log.Printf("Engine host proxy: %s %s: %v", r.Method, r.URL.Path, err)
	if errors.Is(err, ErrNoUserSession) {
		writeHostError(w, 503, "no_user_session", err)
	} else {
		writeHostError(w, 502, "engine_host_failed", errors.New("engine host is unavailable"))
	}
}
func (c *Client) Relay() http.Handler {
	target, _ := url.Parse(c.base)
	p := httputil.NewSingleHostReverseProxy(target)
	p.Transport = c.http.Transport
	p.ErrorHandler = hostProxyError
	director := p.Director
	p.Director = func(r *http.Request) {
		director(r)
		r.Header.Del("Authorization")
		if c.token != "" {
			r.Header.Set("Authorization", "Bearer "+c.token)
		}
	}
	return p
}

type commandRequest struct {
	Command string
	Timeout time.Duration
}

func writeHostError(w http.ResponseWriter, status int, code string, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": err.Error()}})
}
func Handler(h Host) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/clipboard", clipboardHandler)
	mux.HandleFunc("POST /lock", func(w http.ResponseWriter, r *http.Request) {
		if err := lockScreen(); err != nil {
			writeHostError(w, 500, "lock_failed", err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	if host, ok := h.(interface{ AgentHandler() http.Handler }); ok {
		mux.Handle("/engine-host/agents/", host.AgentHandler())
	}
	decode := func(w http.ResponseWriter, r *http.Request, v any) bool {
		r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		if err := d.Decode(v); err != nil {
			writeHostError(w, 400, "invalid_request", err)
			return false
		}
		if err := d.Decode(new(any)); err != io.EOF {
			writeHostError(w, 400, "invalid_request", errors.New("expected one JSON value"))
			return false
		}
		return true
	}
	respond := func(w http.ResponseWriter, v any, err error) {
		if err != nil {
			code := 400
			name := "engine_failed"
			if errors.Is(err, ErrNoUserSession) {
				code = 503
				name = "no_user_session"
			}
			writeHostError(w, code, name, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	if auth, ok := h.(interface {
		ClaudeAuth(context.Context, ClaudeAuthRequest) (ClaudeAuthStatus, error)
	}); ok {
		mux.HandleFunc("POST /engine-host/claude-auth", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			var input ClaudeAuthRequest
			if decode(w, r, &input) {
				result, err := auth.ClaudeAuth(r.Context(), input)
				respond(w, result, err)
			}
		})
	}
	mux.HandleFunc("POST /engine-host/start", func(w http.ResponseWriter, r *http.Request) {
		var e engines.Definition
		if decode(w, r, &e) {
			respond(w, nil, h.Start(r.Context(), e))
		}
	})
	mux.HandleFunc("POST /engine-host/stop", func(w http.ResponseWriter, r *http.Request) {
		var input struct{ ID string }
		if decode(w, r, &input) {
			respond(w, nil, h.Stop(r.Context(), input.ID))
		}
	})
	mux.HandleFunc("GET /engine-host/status", func(w http.ResponseWriter, r *http.Request) {
		s, err := h.Status(r.Context(), r.URL.Query().Get("id"))
		respond(w, s, err)
	})
	mux.HandleFunc("GET /engine-host/logs", func(w http.ResponseWriter, r *http.Request) {
		lines, err := h.Logs(r.Context(), r.URL.Query().Get("id"))
		respond(w, lines, err)
	})
	mux.HandleFunc("POST /engine-host/command", func(w http.ResponseWriter, r *http.Request) {
		var input commandRequest
		if decode(w, r, &input) {
			result, err := h.RunCommand(r.Context(), input.Command, input.Timeout)
			respond(w, result, err)
		}
	})
	mux.HandleFunc("/engine-host/proxy/{id}/{path...}", func(w http.ResponseWriter, r *http.Request) {
		if !ChatWriteDeadline(w, r) {
			return
		}
		r.URL.Path = "/" + r.PathValue("path")
		r.URL.RawPath = ""
		h.Proxy(r.PathValue("id")).ServeHTTP(w, r)
	})
	return mux
}

// ChatWriteDeadline exempts chat and ACP streams from server write timeouts.
func ChatWriteDeadline(w http.ResponseWriter, r *http.Request) bool {
	parts := strings.Split(r.URL.Path, "/")
	attachment := len(parts) == 5 && parts[1] == "engine-host" && parts[2] == "agents" && parts[3] != "" && parts[4] == "attachments" && r.Method == "POST"
	agentStream := len(parts) == 5 && parts[1] == "engine-host" && parts[2] == "agents" && parts[3] != "" && ((r.Method == "GET" && parts[4] == "events") || (r.Method == "POST" && parts[4] == "prompt"))
	if !attachment && !agentStream && (r.Method != "POST" || (r.URL.Path != "/engine-host/chat" && !(strings.HasPrefix(r.URL.Path, "/engine-host/proxy/") && strings.HasSuffix(r.URL.Path, "/chat/completions")))) {
		return true
	}
	if attachment {
		if err := http.NewResponseController(w).SetReadDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
			writeHostError(w, 500, "stream_failed", err)
			return false
		}
	}
	if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		writeHostError(w, 500, "stream_failed", err)
		return false
	}
	return true
}
