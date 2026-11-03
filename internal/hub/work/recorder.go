package work

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"sync"
	"time"
)

type Recorder struct {
	mu     sync.Mutex
	repo   Repository
	id     string
	text   strings.Builder
	timer  *time.Timer
	tools  map[string]map[string]json.RawMessage
	closed bool
}

func NewRecorder(repo Repository, id string) *Recorder {
	return &Recorder{repo: repo, id: id, tools: make(map[string]map[string]json.RawMessage)}
}
func Warn(err error) {
	if err != nil {
		log.Printf("Task history write failed: %v", err)
	}
}
func (r *Recorder) write(kind string, data json.RawMessage) {
	Warn(r.repo.Append(context.Background(), r.id, kind, data))
}
func (r *Recorder) flush() {
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	if r.text.Len() == 0 {
		return
	}
	raw, _ := json.Marshal(map[string]any{"content": map[string]string{"type": "text", "text": r.text.String()}})
	r.text.Reset()
	r.write("text", raw)
}
func (r *Recorder) Record(kind string, data json.RawMessage) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	switch kind {
	case "text":
		var v struct{ Content struct{ Text string } }
		if err := json.Unmarshal(data, &v); err != nil {
			Warn(err)
			return
		}
		r.text.WriteString(v.Content.Text)
		if r.timer == nil {
			var timer *time.Timer
			timer = time.AfterFunc(2*time.Second, func() {
				r.mu.Lock()
				defer r.mu.Unlock()
				if r.timer == timer {
					r.flush()
				}
			})
			r.timer = timer
		}
		return
	case "tool":
		var v map[string]json.RawMessage
		if err := json.Unmarshal(data, &v); err != nil {
			Warn(err)
			return
		}
		var id, status string
		json.Unmarshal(v["toolCallId"], &id)
		json.Unmarshal(v["status"], &status)
		if id == "" {
			return
		}
		if r.tools[id] == nil {
			r.tools[id] = make(map[string]json.RawMessage)
		}
		for k, value := range v {
			r.tools[id][k] = value
		}
		if status != "completed" && status != "failed" {
			return
		}
		data, _ = json.Marshal(r.tools[id])
		delete(r.tools, id)
	case "prompt", "permission", "permission_resolved", "done", "failed", "exited":
	default:
		return
	}
	r.flush()
	r.write(kind, data)
	if kind == "exited" {
		Warn(r.repo.End(context.Background(), r.id))
		r.closed = true
	}
}
func (r *Recorder) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.flush()
	r.closed = true
	Warn(r.repo.End(context.Background(), r.id))
}
