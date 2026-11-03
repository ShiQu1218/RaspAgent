package session

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/ShiQu1218/raspberry-agent/internal/hub/engines"
)

// Agent runs stream far more than a command's output and take far longer, but nothing is retained.
var (
	ChatOutputLimit = 256 << 20
	chatTimeout     = 30 * time.Minute
)

type ChatRequest struct {
	Engine         engines.Definition
	Prompt         string
	ConversationID string
}

// Only UUIDs are accepted because resume identifiers enter the configured shell command.
func ValidConversationID(id string) bool {
	if id == "" {
		return true
	}
	if len(id) != 36 {
		return false
	}
	for i, c := range id {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

func (h *Helper) Chat() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
		var input ChatRequest
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil {
			writeHostError(w, 400, "invalid_chat", errors.New("invalid chat request"))
			return
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			writeHostError(w, 400, "invalid_chat", errors.New("expected one JSON value"))
			return
		}
		if err := engines.Validate(input.Engine); err != nil || input.Engine.Type != "cli" || input.Prompt == "" || strings.ContainsRune(input.Prompt, 0) || !ValidConversationID(input.ConversationID) {
			writeHostError(w, 400, "invalid_chat", errors.New("invalid CLI chat request"))
			return
		}
		h.mu.Lock()
		closed := h.closed
		h.mu.Unlock()
		if closed {
			writeHostError(w, 503, "host_closed", errors.New("helper is closed"))
			return
		}
		controller := http.NewResponseController(w)
		if err := controller.SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
			writeHostError(w, 500, "stream_failed", err)
			return
		}
		command := input.Engine.Start
		if input.ConversationID != "" {
			command += " --resume " + input.ConversationID
		}
		cmd := h.command(command, input.Engine.WorkingDir)
		cmd.Stdin = strings.NewReader(input.Prompt)
		cmd.WaitDelay = time.Second
		capture := &outputCapture{limit: ChatOutputLimit}
		cmd.Stderr = &captureWriter{capture: capture, stderr: true}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			writeHostError(w, 502, "cli_failed", err)
			return
		}
		kill, err := startProcess(cmd)
		if err != nil {
			_ = stdout.Close()
			writeHostError(w, 502, "cli_failed", err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), chatTimeout)
		defer cancel()
		defer func() {
			if err := kill(); err != nil {
				log.Printf("Clean up CLI process: %v", err)
			}
		}()
		stopped := make(chan struct{})
		defer close(stopped)
		go func() {
			select {
			case <-ctx.Done():
				if err := kill(); err != nil {
					log.Printf("Cancel CLI process: %v", err)
				}
			case <-stopped:
			}
		}()
		w.Header().Set("Content-Type", "application/x-ndjson")
		scanner := bufio.NewScanner(&chatReader{reader: stdout, capture: capture})
		scanner.Buffer(make([]byte, 4096), 1<<20)
		var streamErr error
		for scanner.Scan() {
			if _, streamErr = fmt.Fprintln(w, scanner.Text()); streamErr != nil {
				break
			}
			if streamErr = controller.Flush(); streamErr != nil {
				break
			}
		}
		if streamErr == nil {
			streamErr = scanner.Err()
		}
		if streamErr != nil {
			if err := kill(); err != nil {
				log.Printf("End CLI after stream failure: %v", err)
			}
		}
		waitErr := cmd.Wait()
		if ctx.Err() != nil {
			streamErr = ctx.Err()
		}
		if capture.truncated {
			streamErr = errors.New("CLI output exceeds the chat limit")
		}
		if waitErr != nil {
			streamErr = errors.Join(streamErr, fmt.Errorf("CLI failed: %w: %s", waitErr, strings.TrimSpace(capture.stderr.String())))
		}
		message := ""
		if streamErr != nil {
			message = streamErr.Error()
		}
		if err := json.NewEncoder(w).Encode(map[string]string{"type": "raspagent_exit", "error": message}); err != nil {
			return
		}
		_ = controller.Flush()
	})
}

type chatReader struct {
	reader  io.Reader
	capture *outputCapture
}

func (r *chatReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	r.capture.mu.Lock()
	defer r.capture.mu.Unlock()
	if remaining := r.capture.remaining(); n > remaining {
		n = remaining
		r.capture.truncated = true
		err = errors.New("CLI output exceeds the chat limit")
	}
	r.capture.streamed += n
	return n, err
}
