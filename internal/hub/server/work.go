package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/sessions"
	"github.com/ShiQu1218/RaspAgent/internal/hub/work"
)

type historyAPI struct {
	repo   work.Repository
	mu     sync.Mutex
	models map[string]context.CancelFunc
}

func historyPath(path string) bool {
	return path == "/api/v1/work" || strings.HasPrefix(path, "/api/v1/work/") || path == "/api/v1/settings/history"
}
func historyHuman(w http.ResponseWriter, r *http.Request) bool {
	if _, ok := identity.HumanFrom(r.Context()); !ok || len(r.Header.Values("Authorization")) != 0 {
		identity.Error(w, 403, "human_required", "Only the human owner can access task history")
		return false
	}
	return true
}
func historyLimit(w http.ResponseWriter, r *http.Request) (int, bool) {
	n := 50
	var err error
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err = strconv.Atoi(raw)
	}
	if err != nil || n < 1 || n > 500 {
		identity.Error(w, 400, "invalid_limit", "limit must be between 1 and 500")
		return 0, false
	}
	return n, true
}
func historyError(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		identity.Error(w, 404, "work_not_found", "Task not found")
	} else {
		serverError(w, err)
	}
}
func registerWork(mux *http.ServeMux, deps Deps, manager *sessions.Manager, runner *ops.Runner) *historyAPI {
	h := &historyAPI{repo: work.Repository{DB: deps.Store.DB, Computer: computerID(deps)}, models: make(map[string]context.CancelFunc)}
	mux.HandleFunc("GET /api/v1/work", func(w http.ResponseWriter, r *http.Request) {
		if !historyHuman(w, r) {
			return
		}
		limit, ok := historyLimit(w, r)
		if !ok {
			return
		}
		before := r.URL.Query().Get("before")
		if before != "" {
			if _, _, err := work.ParseCursor(before); err != nil {
				identity.Error(w, 400, "invalid_cursor", "Invalid before cursor")
				return
			}
		}
		records, err := h.repo.List(r.Context(), before, limit+1)
		if err != nil {
			historyError(w, err)
			return
		}
		var next *string
		if len(records) > limit {
			records = records[:limit]
			v := work.Cursor(records[limit-1])
			next = &v
		}
		live := map[string]string{}
		for _, s := range manager.List() {
			live[s.Id] = string(s.State)
		}
		h.mu.Lock()
		for i := range records {
			v := &records[i]
			if v.EndedAt == nil {
				if state, ok := live[v.ID]; ok {
					v.State = state
				}
				if _, ok := h.models[v.ID]; ok {
					v.State = "working"
				}
			}
		}
		h.mu.Unlock()
		w.Header().Set("Cache-Control", "no-store")
		pairingJSON(w, 200, struct {
			Items      []work.Record `json:"items"`
			NextBefore *string       `json:"nextBefore"`
		}{records, next})
	})
	mux.HandleFunc("GET /api/v1/work/{id}/events", func(w http.ResponseWriter, r *http.Request) {
		if !historyHuman(w, r) {
			return
		}
		limit, ok := historyLimit(w, r)
		if !ok {
			return
		}
		after := int64(0)
		var err error
		if raw := r.URL.Query().Get("after"); raw != "" {
			after, err = strconv.ParseInt(raw, 10, 64)
		}
		if err != nil || after < 0 {
			identity.Error(w, 400, "invalid_sequence", "after must be a nonnegative integer")
			return
		}
		id := r.PathValue("id")
		if _, err = h.repo.Get(r.Context(), id); err != nil {
			historyError(w, err)
			return
		}
		events, err := h.repo.Events(r.Context(), id, after, limit+1)
		if err != nil {
			historyError(w, err)
			return
		}
		var next *int64
		if len(events) > limit {
			events = events[:limit]
			v := events[limit-1].Seq
			next = &v
		}
		w.Header().Set("Cache-Control", "no-store")
		pairingJSON(w, 200, struct {
			Items     []work.Event `json:"items"`
			NextAfter *int64       `json:"nextAfter"`
		}{events, next})
	})
	run := func(w http.ResponseWriter, r *http.Request, op string, class ops.Class, fn func(context.Context) (any, error)) bool {
		login, _ := identity.HumanFrom(r.Context())
		_, err := runner.Run(r.Context(), ops.Request{Actor: ops.Actor{Kind: "human", ID: login}, Op: op, Class: class, Target: "hub"}, fn)
		if err != nil {
			historyError(w, err)
			return false
		}
		return true
	}
	mux.HandleFunc("POST /api/v1/work/{id}/end", func(w http.ResponseWriter, r *http.Request) {
		if !historyHuman(w, r) {
			return
		}
		id := r.PathValue("id")
		record, err := h.repo.Get(r.Context(), id)
		if err != nil {
			historyError(w, err)
			return
		}
		if record.EndedAt != nil {
			w.WriteHeader(204)
			return
		}
		if run(w, r, "work_end", ops.Control, func(ctx context.Context) (any, error) {
			if s, err := manager.Get(id); err == nil {
				if err = s.Close(); err != nil {
					return nil, err
				}
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			if cancel := h.models[id]; cancel != nil {
				cancel()
			}
			return nil, h.repo.End(ctx, id)
		}) {
			w.WriteHeader(204)
		}
	})
	mux.HandleFunc("DELETE /api/v1/work/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !historyHuman(w, r) {
			return
		}
		id := r.PathValue("id")
		if _, err := h.repo.Get(r.Context(), id); err != nil {
			historyError(w, err)
			return
		}
		if run(w, r, "work_delete", ops.Control, func(ctx context.Context) (any, error) {
			if s, err := manager.Get(id); err == nil {
				if err = s.Close(); err != nil {
					return nil, err
				}
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			if cancel := h.models[id]; cancel != nil {
				cancel()
			}
			return nil, h.repo.Delete(ctx, id)
		}) {
			w.WriteHeader(204)
		}
	})
	mux.HandleFunc("DELETE /api/v1/work", func(w http.ResponseWriter, r *http.Request) {
		if !historyHuman(w, r) {
			return
		}
		if run(w, r, "work_delete_ended", ops.Control, func(ctx context.Context) (any, error) { return nil, h.repo.DeleteEnded(ctx) }) {
			w.WriteHeader(204)
		}
	})
	mux.HandleFunc("GET /api/v1/settings/history", func(w http.ResponseWriter, r *http.Request) {
		if !historyHuman(w, r) {
			return
		}
		v, err := h.repo.Settings(r.Context())
		if err != nil {
			historyError(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		pairingJSON(w, 200, v)
	})
	mux.HandleFunc("PUT /api/v1/settings/history", func(w http.ResponseWriter, r *http.Request) {
		if !historyHuman(w, r) {
			return
		}
		var body struct {
			RetentionDays *int `json:"retentionDays"`
		}
		if !decodeCustomization(w, r, &body) {
			return
		}
		if body.RetentionDays == nil || (*body.RetentionDays != 0 && *body.RetentionDays != 30 && *body.RetentionDays != 90 && *body.RetentionDays != 365) {
			identity.Error(w, 400, "invalid_retention", "retentionDays must be 0, 30, 90 or 365")
			return
		}
		settings := work.Settings{RetentionDays: *body.RetentionDays}
		if run(w, r, "history_settings_write", ops.PermissionAdmin, func(ctx context.Context) (any, error) { return nil, h.repo.SaveSettings(ctx, settings) }) {
			pairingJSON(w, 200, settings)
		}
	})
	return h
}
