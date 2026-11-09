package agentproto

import "testing"

func TestValidateAgentURL(t *testing.T) {
	for _, raw := range []string{"http://100.64.0.1:8765", "http://100.127.255.254:8765/", "http://127.0.0.1:8765", "http://127.0.0.1:54321"} {
		if err := ValidateURL(raw); err != nil {
			t.Errorf("%s: %v", raw, err)
		}
	}
	for _, raw := range []string{"http://192.0.2.1:8765", "http://127.0.0.2:8765", "http://127.0.0.1", "http://127.0.0.1:0", "http://127.0.0.1:65536", "http://100.128.0.1:8765", "http://example.test:8765", "http://100.64.0.1:80", "http://user@100.64.0.1:8765", "http://100.64.0.1:8765/path", "http://100.64.0.1:8765?", "http://100.64.0.1:8765/#", "http://100.64.0.1:8765/#fragment", "https://100.64.0.1:8765", "https://127.0.0.1:8765"} {
		if err := ValidateURL(raw); err == nil {
			t.Errorf("unsafe URL accepted: %s", raw)
		}
	}
}
