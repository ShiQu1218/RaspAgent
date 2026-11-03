package chat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/ShiQu1218/raspberry-agent/internal/agent/session"
	"github.com/ShiQu1218/raspberry-agent/internal/api"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/enginehost"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/engines"
)

// ClaudeCodeStart is an editable engine start template. Prompts go through stdin;
// --resume <conversationId> is appended for later turns. No permission flags are changed.
// Local claude --help was unavailable; flags follow https://code.claude.com/docs/en/cli-reference.
const ClaudeCodeStart = "claude -p --output-format stream-json --verbose --include-partial-messages"

func CLI(ctx context.Context, h enginehost.Host, d engines.Definition, input api.ChatRequest, emit Emit) error {
	streamer, ok := h.(interface{ Chat() http.Handler })
	if !ok {
		return errors.New("engine host does not support CLI chat")
	}
	conversation := ""
	if input.ConversationId != nil {
		conversation = *input.ConversationId
	}
	if !session.ValidConversationID(conversation) {
		return errors.New("invalid conversation ID")
	}
	prompt := input.Messages[len(input.Messages)-1].Content
	data, err := json.Marshal(session.ChatRequest{Engine: d, Prompt: prompt, ConversationID: conversation})
	if err != nil {
		return err
	}
	res, err := Proxy(ctx, streamer.Chat(), "POST", "/engine-host/chat", bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return upstreamError(res)
	}
	scanner := bufio.NewScanner(res.Body)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	completed := false
	lastID := conversation
	for scanner.Scan() {
		var event struct {
			Type      string   `json:"type"`
			SessionID string   `json:"session_id"`
			IsError   bool     `json:"is_error"`
			Result    string   `json:"result"`
			Errors    []string `json:"errors"`
			Error     string   `json:"error"`
			// A string on system lines and an object on stream events.
			Event json.RawMessage `json:"event"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			return errors.New("invalid CLI stream; configure the engine start command for stream-json output")
		}
		if event.SessionID != "" {
			if !session.ValidConversationID(event.SessionID) {
				return errors.New("invalid CLI conversation ID")
			}
			if event.SessionID != lastID {
				if err := emit("conversation", event.SessionID); err != nil {
					return err
				}
				lastID = event.SessionID
			}
		}
		switch event.Type {
		case "stream_event":
			var inner struct {
				Type  string `json:"type"`
				Delta struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"delta"`
			}
			if err := json.Unmarshal(event.Event, &inner); err != nil {
				return errors.New("invalid CLI stream; configure the engine start command for stream-json output")
			}
			if inner.Type == "content_block_delta" && inner.Delta.Type == "text_delta" {
				if err := emit("delta", inner.Delta.Text); err != nil {
					return err
				}
			}
		case "result":
			if event.IsError {
				return fmt.Errorf("CLI failure: %s %v", event.Result, event.Errors)
			}
			completed = true
		case "raspagent_exit":
			if event.Error != "" {
				return errors.New(event.Error)
			}
			if !completed || lastID == "" {
				return errors.New("CLI exited without a conversation result")
			}
			return nil
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return errors.New("CLI stream ended before process exit")
}
