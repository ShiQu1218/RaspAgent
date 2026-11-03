package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

type bufferCloser struct{ bytes.Buffer }

func (*bufferCloser) Close() error { return nil }

func TestMetadataCopiesConfigAndFormatsRPCError(t *testing.T) {
	s := &Session{metadata: Metadata{AgentName: "Fake", AgentVersion: "1", Images: true}, config: json.RawMessage(`[{"id":"mode"}]`)}
	m := s.Metadata()
	if m.AgentName != "Fake" || !m.Images || string(m.ConfigOptions) != string(s.config) {
		t.Fatalf("metadata = %+v", m)
	}
	m.ConfigOptions[0] = '!'
	if !json.Valid(s.Metadata().ConfigOptions) {
		t.Fatal("metadata exposes mutable config")
	}
	if got := (&rpcError{Code: -32602, Message: "invalid"}).Error(); got != "ACP error -32602: invalid" {
		t.Fatal(got)
	}
}

func TestReadRejectsMalformedProtocol(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{`{"jsonrpc":"1.0"}`, "version"},
		{`{"jsonrpc":"2.0","method":"session/update","params":1}`, "invalid ACP update"},
		{`{"jsonrpc":"2.0","method":"session/update","params":{"update":1}}`, "cannot unmarshal"},
		{strings.Repeat("x", EventBufferBytes+1), "read ACP"},
	} {
		killed := 0
		s := &Session{kill: func() error { killed++; return nil }}
		if err := s.read(strings.NewReader(tc.input)); err == nil || !strings.Contains(err.Error(), tc.want) || killed != 1 {
			t.Fatalf("protocol length %d: %v, kills %d", len(tc.input), err, killed)
		}
	}
}

func TestPermissionIDsAndMalformedRequests(t *testing.T) {
	for _, tc := range []struct {
		raw, want string
		valid     bool
	}{{`"p"`, "p", true}, {`42`, "42", true}, {`""`, "", false}, {`null`, "", false}, {`1.5`, "", false}} {
		got, err := permissionID(json.RawMessage(tc.raw))
		if (err == nil) != tc.valid || got != tc.want {
			t.Fatalf("ID %s = %q, %v", tc.raw, got, err)
		}
	}
	for _, params := range []string{`{`, `{"sessionId":"wrong","toolCall":{},"options":[{"optionId":"allow"}]}`, `{"sessionId":"a","toolCall":{},"options":[]}`, `{"sessionId":"a","toolCall":{},"options":[{"optionId":""}]}`, `{"sessionId":"a","toolCall":{},"options":[{"optionId":"allow"},{"optionId":"allow"}]}`} {
		wire := &bufferCloser{}
		s := &Session{id: "a", stdin: wire, permissions: make(map[string]*permission), changed: make(chan struct{})}
		if err := s.receivePermission(message{ID: json.RawMessage(`"p"`), Params: json.RawMessage(params)}); err != nil {
			t.Fatal(err)
		}
		var reply message
		if err := json.Unmarshal(bytes.TrimSpace(wire.Bytes()), &reply); err != nil || reply.Error == nil || reply.Error.Code != -32602 || len(s.permissions) != 0 {
			t.Fatalf("permission response = %s, %v", wire.Bytes(), err)
		}
	}
}

func TestImagesAndConfigValidation(t *testing.T) {
	s := &Session{}
	if err := s.PromptWithImages(context.Background(), "go", make([]Image, 129)); err == nil {
		t.Fatal("too many images accepted")
	}
	for _, image := range []Image{{Data: "eA==", MimeType: "image/png"}, {Data: "eA==", MimeType: "text/plain"}} {
		if err := s.PromptWithImages(context.Background(), "go", []Image{image}); err == nil {
			t.Fatal("unsupported image accepted")
		}
	}
	s.metadata.Images = true
	if err := s.PromptWithImages(context.Background(), "go", []Image{{Data: "!", MimeType: "image/png"}}); err == nil {
		t.Fatal("bad image encoding accepted")
	}
	if err := s.SetConfig(context.Background(), "mode", "safe"); err == nil {
		t.Fatal("missing config accepted")
	}
	s.config = json.RawMessage(`[{"id":"mode","options":[{"options":[{"value":"safe"}]}]}]`)
	if err := s.SetConfig(context.Background(), "mode", "unsafe"); err == nil {
		t.Fatal("unknown option value accepted")
	}
	s.closing = true
	if err := s.SetConfig(context.Background(), "mode", "safe"); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("grouped config = %v", err)
	}
	s.permissions = map[string]*permission{"p": {options: map[string]bool{"deny": true}}}
	if err := s.AnswerPermission("p", "deny"); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("closed permission = %v", err)
	}
	s.closing = false
	s.err = errors.New("failed")
	if s.Busy() {
		t.Fatal("failed session is busy")
	}
	s.err = nil
	s.prompting = true
	if !s.Busy() {
		t.Fatal("prompting session is not busy")
	}
	if err := s.Prompt(context.Background(), "next"); err == nil {
		t.Fatal("concurrent prompt accepted")
	}
	s.prompting = false
	s.permissions["p"].answered = true
	if s.Busy() {
		t.Fatal("answered permission is busy")
	}
}

var _ io.WriteCloser = (*bufferCloser)(nil)
