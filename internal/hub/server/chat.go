package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ShiQu1218/raspberry-agent/internal/agent/session"
	"github.com/ShiQu1218/raspberry-agent/internal/api"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/chat"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/identity"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/ops"
)

func registerChat(mux *http.ServeMux, a *engineAPI) {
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
		if d.Type == "cli" && (input.Messages[len(input.Messages)-1].Role != api.User || input.Messages[len(input.Messages)-1].Content == "" || input.ConversationId != nil && !session.ValidConversationID(*input.ConversationId)) {
			invalidChat(w)
			return
		}
		a.mu.Lock()
		h, err := a.host(r.Context(), d.Host)
		a.mu.Unlock()
		if err != nil {
			engineError(w, err)
			return
		}
		var emit chat.Emit
		_, err = a.run(r, "chat", ops.Control, d.Host, map[string]any{"engineId": d.ID}, false, func(ctx context.Context) (any, error) {
			var err error
			emit, err = chat.Events(w)
			if err != nil {
				return nil, err
			}
			if d.Type == "cli" {
				return nil, chat.CLI(ctx, h, d, input, emit)
			}
			return nil, chat.OpenAI(ctx, h, d.ID, input, emit)
		})
		if emit == nil {
			if err != nil {
				engineError(w, err)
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
