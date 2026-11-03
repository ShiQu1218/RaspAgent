package chat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ShiQu1218/raspberry-agent/internal/api"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/enginehost"
)

type Emit func(string, any) error

// Events are JSON strings for delta/conversation, an object for error, and null for done.
func Events(w http.ResponseWriter) (Emit, error) {
	controller := http.NewResponseController(w)
	if err := controller.SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return nil, err
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	return func(event string, value any) error {
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data); err != nil {
			return err
		}
		return controller.Flush()
	}, nil
}

func OpenAI(ctx context.Context, h enginehost.Host, id string, input api.ChatRequest, emit Emit) error {
	payload := map[string]any{"messages": input.Messages, "stream": true}
	if input.Model != nil {
		payload["model"] = *input.Model
	}
	if input.Reasoning != nil && *input.Reasoning != "" {
		payload["reasoning_effort"] = *input.Reasoning
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	res, err := Proxy(ctx, h.Proxy(id), "POST", "/chat/completions", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return upstreamError(res)
	}
	scanner := bufio.NewScanner(res.Body)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	var data strings.Builder
	dispatch := func() (bool, error) {
		raw := strings.TrimSuffix(data.String(), "\n")
		data.Reset()
		if raw == "" {
			return false, nil
		}
		if raw == "[DONE]" {
			return true, nil
		}
		var event struct {
			Error   json.RawMessage `json:"error"`
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(raw), &event); err != nil {
			return false, errors.New("invalid upstream SSE data")
		}
		if len(event.Error) != 0 && string(event.Error) != "null" {
			return false, fmt.Errorf("upstream error: %s", event.Error)
		}
		for _, choice := range event.Choices {
			if choice.Delta.Content != "" {
				if err := emit("delta", choice.Delta.Content); err != nil {
					return false, err
				}
			}
		}
		return false, nil
	}
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			done, err := dispatch()
			if err != nil {
				return err
			}
			if done {
				return nil
			}
		} else if strings.HasPrefix(line, "data:") {
			if data.Len()+len(line) > 1<<20 {
				return errors.New("upstream SSE event is too large")
			}
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
			data.WriteByte('\n')
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return errors.New("upstream stream ended before completion")
}

func Models(ctx context.Context, h enginehost.Host, id string) ([]string, error) {
	res, err := Proxy(ctx, h.Proxy(id), "GET", "/models", nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, upstreamError(res)
	}
	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	decoder := json.NewDecoder(io.LimitReader(res.Body, (1<<20)+1))
	if err := decoder.Decode(&body); err != nil {
		return nil, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, errors.New("invalid model list")
	}
	if body.Data == nil {
		return nil, errors.New("missing model list")
	}
	models := make([]string, 0, len(body.Data))
	for _, m := range body.Data {
		if m.ID == "" {
			return nil, errors.New("invalid model ID")
		}
		models = append(models, m.ID)
	}
	return models, nil
}

func upstreamError(res *http.Response) error {
	body, err := io.ReadAll(io.LimitReader(res.Body, 65536))
	if err != nil {
		return err
	}
	return fmt.Errorf("upstream HTTP %d: %s", res.StatusCode, strings.TrimSpace(string(body)))
}

// Adapt the existing Host HTTP handler without opening a Hub TCP listener.
func Proxy(ctx context.Context, handler http.Handler, method, path string, body io.Reader) (*http.Response, error) {
	ctx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(ctx, method, "http://engine"+path, body)
	if err != nil {
		cancel()
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	reader, writer := io.Pipe()
	response := make(chan *http.Response, 1)
	w := &proxyWriter{header: make(http.Header), writer: writer, response: response}
	go func() {
		defer func() {
			if v := recover(); v != nil {
				if v != http.ErrAbortHandler {
					panic(v)
				}
				_ = writer.CloseWithError(errors.New("upstream stream interrupted"))
			}
			w.WriteHeader(200)
			_ = writer.Close()
		}()
		handler.ServeHTTP(w, req)
	}()
	select {
	case res := <-response:
		res.Body = &proxyBody{PipeReader: reader, cancel: cancel}
		return res, nil
	case <-ctx.Done():
		cancel()
		_ = reader.Close()
		return nil, ctx.Err()
	}
}

type proxyBody struct {
	*io.PipeReader
	cancel context.CancelFunc
}

func (b *proxyBody) Close() error { b.cancel(); return b.PipeReader.Close() }

type proxyWriter struct {
	header   http.Header
	writer   *io.PipeWriter
	response chan *http.Response
	wrote    bool
}

func (w *proxyWriter) Header() http.Header { return w.header }
func (w *proxyWriter) WriteHeader(status int) {
	if w.wrote {
		return
	}
	w.wrote = true
	w.response <- &http.Response{StatusCode: status, Header: w.header.Clone()}
}
func (w *proxyWriter) Write(p []byte) (int, error) { w.WriteHeader(200); return w.writer.Write(p) }
func (w *proxyWriter) Flush()                      { w.WriteHeader(200) }
