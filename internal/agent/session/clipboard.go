package session

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/ShiQu1218/raspberry-agent/internal/api"
)

const clipboardLimit = 1 << 20

var clipboardMu sync.Mutex

func validClipboard(text string) bool {
	return len(text) <= clipboardLimit && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}
func clipboardHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != "GET" && r.Method != "PUT" {
		w.WriteHeader(405)
		return
	}
	text := ""
	if r.Method == "PUT" {
		r.Body = http.MaxBytesReader(w, r.Body, 6*clipboardLimit+64)
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		var body struct {
			Text *string `json:"text"`
		}
		if err := d.Decode(&body); err != nil || body.Text == nil {
			writeHostError(w, 400, "invalid_clipboard", errors.New("clipboard text is required"))
			return
		}
		if err := d.Decode(new(any)); err != io.EOF || !validClipboard(*body.Text) {
			writeHostError(w, 400, "invalid_clipboard", errors.New("clipboard text must be valid Unicode without NUL and at most 1 MiB"))
			return
		}
		text = *body.Text
	}
	clipboardMu.Lock()
	defer clipboardMu.Unlock()
	var err error
	if r.Method == "PUT" {
		err = writeClipboard(text)
	} else {
		text, err = readClipboard()
	}
	if err != nil {
		code, status := "clipboard_unavailable", 503
		if errors.Is(err, ErrNoUserSession) {
			code = "no_user_session"
		}
		writeHostError(w, status, code, errors.New(code))
		return
	}
	if r.Method == "PUT" {
		w.WriteHeader(204)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(api.ClipboardText{Text: text}); err != nil {
		return
	}
}
