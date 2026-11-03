package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ShiQu1218/raspberry-agent/internal/api"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/identity"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/ops"
)

func registerClipboard(mux *http.ServeMux, credentials func(context.Context) (string, string, error), runner *ops.Runner) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	client := &http.Client{Timeout: 10 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	mux.HandleFunc("/api/v1/clipboard", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		login, ok := identity.HumanFrom(r.Context())
		if !ok || len(r.Header.Values("Authorization")) > 0 {
			identity.Error(w, 401, "human_required", "Human identity is required")
			return
		}
		if r.Method != "GET" && r.Method != "PUT" {
			w.WriteHeader(405)
			return
		}
		var body io.Reader
		if r.Method == "PUT" {
			r.Body = http.MaxBytesReader(w, r.Body, 6*(1<<20)+64)
			text, err := decodeClipboard(r.Body)
			if err != nil {
				identity.Error(w, 400, "invalid_clipboard", "Clipboard text must be valid Unicode without NUL and at most 1 MiB")
				return
			}
			data, err := json.Marshal(api.ClipboardText{Text: text})
			if err != nil {
				serverError(w, err)
				return
			}
			body = bytes.NewReader(data)
		}
		status := 503
		code := "clipboard_unavailable"
		var output []byte
		op := "clipboard_read"
		if r.Method == "PUT" {
			op = "clipboard_write"
		}
		_, err := runner.Run(r.Context(), ops.Request{Actor: ops.Actor{Kind: "human", ID: login}, Op: op, Class: ops.PermissionAdmin, Target: "pc"}, func(ctx context.Context) (any, error) {
			base, token, err := credentials(ctx)
			if err != nil {
				return nil, errors.New("clipboard unavailable")
			}
			u, err := url.Parse(base)
			if err != nil || u.Scheme != "http" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" {
				return nil, errors.New("invalid Agent URL")
			}
			u.Path = "/clipboard"
			req, err := http.NewRequestWithContext(ctx, r.Method, u.String(), body)
			if err != nil {
				return nil, errors.New("clipboard unavailable")
			}
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			res, err := client.Do(req)
			if err != nil {
				return nil, errors.New("clipboard unavailable")
			}
			defer res.Body.Close()
			if res.StatusCode != 200 && res.StatusCode != 204 {
				var e struct{ Error struct{ Code string } }
				if json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&e) == nil && e.Error.Code == "no_user_session" {
					code = "no_user_session"
				}
				return nil, errors.New("clipboard unavailable")
			}
			if r.Method == "GET" {
				if res.StatusCode != 200 {
					return nil, errors.New("invalid clipboard response")
				}
				text, err := decodeClipboard(io.LimitReader(res.Body, 6*(1<<20)+65))
				if err != nil {
					return nil, errors.New("invalid clipboard response")
				}
				output, err = json.Marshal(api.ClipboardText{Text: text})
				if err != nil {
					return nil, err
				}
				status = 200
			} else {
				if res.StatusCode != 204 {
					return nil, errors.New("invalid clipboard response")
				}
				status = 204
			}
			return nil, nil
		})
		if err != nil {
			if errors.Is(err, ops.ErrAuditUnavailable) {
				code = "audit_unavailable"
			}
			identity.Error(w, 503, code, "PC clipboard is unavailable")
			return
		}
		if status == 200 {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(status)
		if len(output) > 0 {
			if _, err := w.Write(output); err != nil {
				return
			}
		}
	})
}
func decodeClipboard(r io.Reader) (string, error) {
	var body struct {
		Text *string `json:"text"`
	}
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(&body); err != nil {
		return "", err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return "", errors.New("expected one clipboard object")
	}
	if body.Text == nil || len(*body.Text) > 1<<20 || !utf8.ValidString(*body.Text) || strings.ContainsRune(*body.Text, 0) {
		return "", errors.New("invalid clipboard text")
	}
	return *body.Text, nil
}
