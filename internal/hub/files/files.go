package files

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
)

var errOffline = errors.New("PC file service is unavailable")
var errAgentResponse = errors.New("Agent rejected file operation")
var errSettings = errors.New("shared folder storage is unavailable")

func New(credentials func(context.Context) (string, string, error), runner *ops.Runner, db *sql.DB, computer ...int64) http.Handler {
	id := int64(1)
	if len(computer) > 0 {
		id = computer[0]
	}
	transport := &http.Transport{DialContext: (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext, ResponseHeaderTimeout: 15 * time.Second, IdleConnTimeout: 60 * time.Second, MaxResponseHeaderBytes: 65536}
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var sharesMu sync.Mutex
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api/v1")
		browsing := path == "/browse" || path == "/browse/folder"
		if _, human := identity.HumanFrom(r.Context()); browsing && !human {
			identity.Error(w, 403, "human_required", "Only the human owner can browse folders")
			return
		}
		if path == "/settings/uploads" {
			uploadSettings(w, r, db, runner, id)
			return
		}
		class, op := ops.Read, "files_list"
		params := map[string]any{}
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			identity.Error(w, 400, "invalid_query", "Invalid file parameters")
			return
		}
		for _, key := range []string{"share", "path", "name", "overwrite", "confirmed"} {
			if len(q[key]) > 1 || (key == "overwrite" || key == "confirmed") && q.Has(key) && q.Get(key) != "true" && q.Get(key) != "false" {
				identity.Error(w, 400, "invalid_query", "Invalid file parameters")
				return
			}
		}
		switch {
		case path == "/browse" && r.Method == http.MethodGet:
			class, op = ops.PermissionAdmin, "browse_folders"
		case path == "/browse/folder" && r.Method == http.MethodPost:
			class, op = ops.PermissionAdmin, "browse_create_folder"
			params["name"] = q.Get("name")
		case path == "/shares" && r.Method == http.MethodGet:
			op = "shares_list"
		case path == "/shares" && r.Method == http.MethodPut:
			class, op = ops.PermissionAdmin, "shares_replace"
			r.Body = http.MaxBytesReader(w, r.Body, 65536)
			data, err := io.ReadAll(r.Body)
			if err != nil {
				identity.Error(w, 400, "invalid_shares", "Shared folder settings exceed the limit")
				return
			}
			d := json.NewDecoder(bytes.NewReader(data))
			d.DisallowUnknownFields()
			var shares []api.Share
			if err := d.Decode(&shares); err != nil || shares == nil {
				identity.Error(w, 400, "invalid_shares", "A shared folder array is required")
				return
			}
			if err := d.Decode(new(any)); err != io.EOF {
				identity.Error(w, 400, "invalid_shares", "A single shared folder array is required")
				return
			}
			params["shares"] = shares
			r.Body = io.NopCloser(bytes.NewReader(data))
			r.ContentLength = int64(len(data))
		case path == "/files" && r.Method == http.MethodGet:
		case path == "/files/folder" && r.Method == http.MethodPost:
			class, op = ops.Control, "files_create_folder"
		case path == "/files/archive" && r.Method == http.MethodGet:
			op = "files_archive_read"
		case path == "/files/archive" && r.Method == http.MethodPut:
			class, op = ops.Control, "files_archive_extract"
			if q.Get("overwrite") == "true" {
				class, op = ops.HighRisk, "files_archive_overwrite"
			}
		case path == "/files/content" && r.Method == http.MethodGet:
			op = "files_read"
		case path == "/files/content" && r.Method == http.MethodPut:
			class, op = ops.Control, "files_upload"
			if q.Get("overwrite") == "true" {
				class, op = ops.HighRisk, "files_overwrite"
			}
		case path == "/files/content" && r.Method == http.MethodDelete:
			class, op = ops.HighRisk, "files_delete"
		default:
			identity.Error(w, 405, "method_not_allowed", "Unsupported file operation")
			return
		}
		if !browsing && path != "/shares" && (q.Get("share") == "" || (path == "/files/content" || path == "/files/folder") && q.Get("path") == "") {
			identity.Error(w, 400, "invalid_query", "Share and file path are required")
			return
		}
		if path == "/files/content" || path == "/files/archive" {
			c := http.NewResponseController(w)
			if err := c.SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
				identity.Error(w, 500, "stream_unavailable", "File streaming is unavailable")
				return
			}
			if r.Method == http.MethodPut {
				if err := c.SetReadDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
					identity.Error(w, 500, "stream_unavailable", "File streaming is unavailable")
					return
				}
			}
		}
		login, _ := identity.HumanFrom(r.Context())
		params["share"], params["path"] = q.Get("share"), q.Get("path")
		var response *http.Response
		_, err = runner.Run(r.Context(), ops.Request{Actor: ops.Actor{Kind: "human", ID: login}, Op: op, Class: class, Target: "pc", Confirmed: q.Get("confirmed") == "true", Params: params}, func(ctx context.Context) (any, error) {
			if op == "shares_list" {
				if db == nil {
					return nil, errSettings
				}
				var data string
				err := db.QueryRowContext(ctx, "SELECT settings FROM file_shares WHERE id=?", id).Scan(&data)
				if errors.Is(err, sql.ErrNoRows) {
					data = "[]"
				} else if err != nil {
					return nil, errSettings
				}
				response = &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(data))}
				return nil, nil
			}
			if op == "shares_replace" {
				sharesMu.Lock()
				defer sharesMu.Unlock()
			}
			base, token, err := credentials(ctx)
			if err != nil {
				return nil, errOffline
			}
			u, err := url.Parse(base)
			if err != nil || u.Host == "" || u.User != nil || u.Scheme != "http" || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" {
				return nil, errOffline
			}
			u.Path, u.RawQuery = path, r.URL.RawQuery
			upstream, err := http.NewRequestWithContext(ctx, r.Method, u.String(), r.Body)
			if err != nil {
				return nil, errOffline
			}
			upstream.ContentLength = r.ContentLength
			upstream.Header.Set("Authorization", "Bearer "+token)
			upstream.Header.Set("Content-Type", r.Header.Get("Content-Type"))
			response, err = client.Do(upstream)
			if err != nil {
				return nil, errOffline
			}
			if response.StatusCode < 200 || response.StatusCode >= 300 {
				return nil, errAgentResponse
			}
			if op == "shares_replace" {
				if db == nil {
					return nil, errSettings
				}
				data, err := json.Marshal(params["shares"])
				if err != nil {
					return nil, errSettings
				}
				saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cancel()
				if _, err := db.ExecContext(saveCtx, "INSERT INTO file_shares(id,settings) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET settings=excluded.settings", id, string(data)); err != nil {
					log.Printf("Save shared folders: %v", err)
					return nil, errSettings
				}
			}
			return nil, nil
		})
		if response != nil {
			defer response.Body.Close()
		}
		if err != nil && (!errors.Is(err, errAgentResponse) || errors.Is(err, ops.ErrAuditUnavailable)) {
			switch {
			case errors.Is(err, ops.ErrAuditUnavailable):
				identity.Error(w, 503, "audit_unavailable", "Audit storage is unavailable")
			case errors.Is(err, ops.ErrConfirmRequired):
				identity.Error(w, 409, "confirmation_required", "Explicit confirmation is required")
			case errors.Is(err, ops.ErrDenied):
				identity.Error(w, 403, "denied", "File operation was denied")
			case errors.Is(err, errSettings):
				identity.Error(w, 503, "shares_unavailable", errSettings.Error())
			default:
				identity.Error(w, 503, "pc_offline", errOffline.Error())
			}
			return
		}
		if response.StatusCode >= 300 && response.StatusCode < 400 {
			identity.Error(w, 502, "invalid_agent_response", "Agent redirects are not allowed")
			return
		}
		for _, key := range []string{"Content-Type", "Content-Length", "Content-Disposition"} {
			if v := response.Header.Get(key); v != "" {
				w.Header().Set(key, v)
			}
		}
		if (op == "files_read" || op == "files_archive_read") && response.StatusCode == http.StatusOK {
			// The URL ends in /content or /archive, so browsers would save every download under that name.
			name := strings.TrimRight(q.Get("path"), `/\`)
			name = name[strings.LastIndexAny(name, `/\`)+1:]
			if op == "files_archive_read" {
				if name == "" || name == "." {
					name = q.Get("share")
				}
				name += ".zip"
			}
			w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		}
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(response.StatusCode)
		if _, err := io.Copy(w, response.Body); err != nil {
			log.Printf("Stream PC files: %v", err)
			panic(http.ErrAbortHandler)
		}
	})
}
