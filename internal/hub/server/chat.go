package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/chat"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/models"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/sessions"
	"github.com/ShiQu1218/RaspAgent/internal/hub/work"
)

func registerChat(mux *http.ServeMux, a *engineAPI, history *historyAPI, modelsManager *models.Manager) {
	mux.HandleFunc("POST /api/v1/chat", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		var input api.ChatRequest
		if err := decoder.Decode(&input); err != nil {
			invalidChat(w)
			return
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			invalidChat(w)
			return
		}
		if input.EngineId == "" || len(input.EngineId) > 256 || strings.ContainsAny(input.EngineId, "/\\\x00") || len(input.Messages) == 0 {
			invalidChat(w)
			return
		}
		for _, m := range input.Messages {
			if m.Role != api.User && m.Role != api.Assistant && m.Role != api.System || strings.ContainsRune(m.Content, 0) {
				invalidChat(w)
				return
			}
		}
		d, err := a.repo.Get(r.Context(), input.EngineId)
		if err != nil {
			engineError(w, err)
			return
		}
		a.mu.Lock()
		h, err := a.host(r.Context(), d.Host)
		a.mu.Unlock()
		if err != nil {
			engineError(w, err)
			return
		}

		modelID := ""
		if input.Model != nil {
			modelID = *input.Model
		}
		id := rand.Text()
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		history.mu.Lock()
		if input.WorkId != nil {
			id = *input.WorkId
			record, getErr := history.repo.Get(r.Context(), id)
			_, busy := history.models[id]
			if getErr != nil {
				history.mu.Unlock()
				historyError(w, getErr)
				return
			}
			if record.Kind != "model" || record.AgentID != d.ID || record.ModelID != modelID || record.EndedAt != nil || busy {
				history.mu.Unlock()
				identity.Error(w, 409, "work_conflict", "Task is ended, busy or belongs to another model")
				return
			}
		}
		history.models[id] = cancel
		history.mu.Unlock()
		var prompt string
		for i := len(input.Messages) - 1; i >= 0; i-- {
			if input.Messages[i].Role == api.User {
				prompt = input.Messages[i].Content
				break
			}
		}
		defer func() { history.mu.Lock(); delete(history.models, id); history.mu.Unlock() }()
		var emit chat.Emit
		if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
			engineError(w, err)
			return
		}
		_, err = a.run(r.WithContext(ctx), "chat", ops.Control, d.Host, map[string]any{"engineId": d.ID}, false, func(ctx context.Context) (any, error) {
			if d.Host == "pc" && a.deps.Power != nil {
				state := a.deps.Power.Status().State
				if state != api.OnlineReady && state != api.OnlineNoSession {
					return nil, sessions.ErrPCOffline
				}
			}
			_, release, err := modelsManager.Acquire(ctx, models.Ref{Source: "local", EngineID: d.ID, ID: modelID})
			if err != nil {
				return nil, err
			}
			defer release()
			if input.WorkId == nil {
				work.Warn(history.repo.Create(context.Background(), work.Record{ID: id, Kind: "model", AgentID: d.ID, AgentName: d.Name, ModelID: modelID, CreatedAt: time.Now().UTC()}))
			}
			recorder := work.NewRecorder(history.repo, id)
			raw, _ := json.Marshal(struct {
				Text        string   `json:"text"`
				Attachments []string `json:"attachments"`
			}{prompt, []string{}})
			recorder.Record("prompt", raw)
			emit, err = chat.Events(w)
			if err != nil {
				return nil, err
			}
			if err = emit("work", map[string]string{"id": id}); err != nil {
				return nil, err
			}
			var text strings.Builder
			err = chat.OpenAI(ctx, h, d.ID, input, func(kind string, value any) error {
				if kind == "delta" {
					if chunk, ok := value.(string); ok {
						text.WriteString(chunk)
					}
				}
				return emit(kind, value)
			})
			if text.Len() > 0 {
				raw, _ := json.Marshal(map[string]any{"content": map[string]string{"type": "text", "text": text.String()}})
				recorder.Record("text", raw)
			}
			if err != nil {
				raw, _ := json.Marshal(map[string]string{"error": err.Error()})
				recorder.Record("failed", raw)
			} else {
				recorder.Record("done", json.RawMessage(`null`))
			}
			return nil, err
		})
		if emit == nil {
			if err != nil {
				if errors.Is(err, sessions.ErrPCOffline) || errors.Is(err, models.ErrConflict) {
					sessionError(w, err)
				} else {
					engineError(w, err)
				}
			}
			return
		}
		if err != nil {
			_ = emit("error", map[string]string{"message": err.Error()})
			return
		}
		_ = emit("done", nil)
	})
	mux.HandleFunc("GET /api/v1/engines/{id}/models", func(w http.ResponseWriter, r *http.Request) {
		d, err := a.repo.Get(r.Context(), r.PathValue("id"))
		if err != nil {
			engineError(w, err)
			return
		}
		if d.Type != "openai-api" {
			engineError(w, errors.New("model listing requires an openai-api engine"))
			return
		}
		value, err := a.run(r, "engine_models", ops.Read, d.Host, map[string]any{"engineId": d.ID}, false, func(ctx context.Context) (any, error) {
			ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			a.mu.Lock()
			h, err := a.host(ctx, d.Host)
			a.mu.Unlock()
			if err != nil {
				return nil, err
			}
			return chat.Models(ctx, h, d.ID)
		})
		if err != nil {
			engineError(w, err)
			return
		}
		pairingJSON(w, 200, value)
	})
}

func invalidChat(w http.ResponseWriter) {
	identity.Error(w, http.StatusBadRequest, "invalid_chat", "A valid engine and chat messages are required")
}
