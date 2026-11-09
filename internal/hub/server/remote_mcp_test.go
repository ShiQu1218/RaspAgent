package server

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ShiQu1218/RaspAgent/internal/hub/grants"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

const (
	nodeOrigin = "https://c.tail1.ts.net:8443"
	loopOrigin = "http://127.0.0.1:8444"
	addrB      = "100.64.0.2:40000"
	addrD      = "100.64.0.4:40000"
	peerB      = "b.tail1.ts.net"
	peerD      = "d.tail1.ts.net"
)

func remoteMCPFixture(t *testing.T) (http.Handler, *store.Store, *ops.PolicyDecider) {
	t.Helper()
	s := testStore(t)
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'02:00:00:00:00:01','http://127.0.0.1:8765'); INSERT INTO agents(id,definition) VALUES('claude','{"id":"claude","host":"pc","computerId":1}')`); err != nil {
		t.Fatal(err)
	}
	approvals := ops.NewApprovals(s)
	policy := ops.NewPolicyDecider(s, approvals)
	nodes := map[string]string{
		addrB: peerB,
		addrD: peerD,
	}
	h := New(Deps{
		Store:        s,
		Policy:       policy,
		Approvals:    approvals,
		HubURL:       loopOrigin,
		Origin:       nodeOrigin,
		Owner:        owner,
		IdentityMode: identity.ModeTailnet,
		WhoIs: func(_ context.Context, addr string) (string, error) {
			if _, ok := nodes[addr]; ok {
				return owner, nil
			}
			return "", errors.New("unknown peer")
		},
		WhoIsNode: func(_ context.Context, addr string) (string, error) {
			if n, ok := nodes[addr]; ok {
				return n, nil
			}
			return "", errors.New("unknown peer")
		},
	})
	return h, s, policy
}

func tlsRequest(h http.Handler, remoteAddr, method, path, body, bearer string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, nodeOrigin+path, strings.NewReader(body))
	r.RemoteAddr = remoteAddr
	r.TLS = &tls.ConnectionState{}
	r.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
		r.Header.Set("Accept", "application/json, text/event-stream")
	} else if method != http.MethodGet && method != http.MethodHead {
		r.Header.Set("Origin", nodeOrigin)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

const mcpInitializeBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`

func TestRemoteClientNeedsGrant(t *testing.T) {
	h, s, _ := remoteMCPFixture(t)

	// No grant -> 404.
	w := tlsRequest(h, addrB, "POST", "/api/v1/remote-clients", `{"agentId":"claude"}`, "")
	if w.Code != 404 || !strings.Contains(w.Body.String(), "not_found") {
		t.Fatalf("without grant: %d %s", w.Code, w.Body)
	}

	// Add grant for (peerB, "claude").
	if err := (grants.Repository{DB: s.DB}).SetRemote(context.Background(), peerB, "claude", ops.DefaultPolicy()); err != nil {
		t.Fatal(err)
	}

	// With grant -> 201 with 43-char token and url ending /mcp?computer=1.
	w = tlsRequest(h, addrB, "POST", "/api/v1/remote-clients", `{"agentId":"claude"}`, "")
	if w.Code != 201 {
		t.Fatalf("with grant: %d %s", w.Code, w.Body)
	}
	var created struct {
		ID    string `json:"id"`
		Token string `json:"token"`
		URL   string `json:"url"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || len(created.Token) != 43 || created.URL != nodeOrigin+"/mcp?computer=1" {
		t.Fatalf("created = %+v", created)
	}
}

func TestRemoteTokenBoundToPeer(t *testing.T) {
	h, s, _ := remoteMCPFixture(t)
	if err := (grants.Repository{DB: s.DB}).SetRemote(context.Background(), peerB, "claude", ops.DefaultPolicy()); err != nil {
		t.Fatal(err)
	}
	w := tlsRequest(h, addrB, "POST", "/api/v1/remote-clients", `{"agentId":"claude"}`, "")
	if w.Code != 201 {
		t.Fatalf("create remote client: %d %s", w.Code, w.Body)
	}
	var created struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	// Token from B used over TLS from B -> MCP initialize succeeds.
	w = tlsRequest(h, addrB, "POST", "/mcp?computer=1", mcpInitializeBody, created.Token)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"serverInfo"`) {
		t.Fatalf("MCP initialize from B: %d %s", w.Code, w.Body)
	}

	// Token from B used over TLS from D -> 403.
	w = tlsRequest(h, addrD, "POST", "/mcp?computer=1", mcpInitializeBody, created.Token)
	if w.Code != 403 {
		t.Fatalf("MCP initialize from D: %d %s", w.Code, w.Body)
	}

	// Token from B used on loopback (r.TLS == nil) -> 401/403.
	loopReq := httptest.NewRequest("POST", loopOrigin+"/mcp?computer=1", strings.NewReader(mcpInitializeBody))
	loopReq.Header.Set("Content-Type", "application/json")
	loopReq.Header.Set("Authorization", "Bearer "+created.Token)
	loopRec := httptest.NewRecorder()
	h.ServeHTTP(loopRec, loopReq)
	if loopRec.Code != 401 && loopRec.Code != 403 {
		t.Fatalf("MCP initialize on loopback with remote token: %d %s", loopRec.Code, loopRec.Body)
	}

	// TLS /mcp refuses any Origin header -> 403.
	originReq := httptest.NewRequest("POST", nodeOrigin+"/mcp?computer=1", strings.NewReader(mcpInitializeBody))
	originReq.RemoteAddr = addrB
	originReq.TLS = &tls.ConnectionState{}
	originReq.Header.Set("Content-Type", "application/json")
	originReq.Header.Set("Origin", nodeOrigin)
	originReq.Header.Set("Authorization", "Bearer "+created.Token)
	originRec := httptest.NewRecorder()
	h.ServeHTTP(originRec, originReq)
	if originRec.Code != 403 {
		t.Fatalf("MCP over TLS with Origin header: %d %s", originRec.Code, originRec.Body)
	}
}

func TestLocalTokenRefusedOverTLS(t *testing.T) {
	h, _, policy := remoteMCPFixture(t)
	_, localToken, err := policy.CreateBoundClient(context.Background(), "Task on computer 1", "claude", 1, ops.DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}

	// Local bound token over TLS -> 403.
	w := tlsRequest(h, addrB, "POST", "/mcp?computer=1", mcpInitializeBody, localToken)
	if w.Code != 403 {
		t.Fatalf("local token over TLS: %d %s", w.Code, w.Body)
	}
}

func TestDeleteRemoteGrantRevokesClient(t *testing.T) {
	h, s, _ := remoteMCPFixture(t)
	repo := grants.Repository{DB: s.DB}
	if err := repo.SetRemote(context.Background(), peerB, "claude", ops.DefaultPolicy()); err != nil {
		t.Fatal(err)
	}
	w := tlsRequest(h, addrB, "POST", "/api/v1/remote-clients", `{"agentId":"claude"}`, "")
	if w.Code != 201 {
		t.Fatalf("create remote client: %d %s", w.Code, w.Body)
	}
	var created struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	if err := repo.DeleteRemote(context.Background(), peerB, "claude"); err != nil {
		t.Fatal(err)
	}

	w = tlsRequest(h, addrB, "POST", "/mcp?computer=1", mcpInitializeBody, created.Token)
	if w.Code != 401 && w.Code != 403 {
		t.Fatalf("after DeleteRemote: %d %s", w.Code, w.Body)
	}
}

func TestRevokeOnlyOwnPeerClient(t *testing.T) {
	h, s, _ := remoteMCPFixture(t)
	if err := (grants.Repository{DB: s.DB}).SetRemote(context.Background(), peerB, "claude", ops.DefaultPolicy()); err != nil {
		t.Fatal(err)
	}
	w := tlsRequest(h, addrB, "POST", "/api/v1/remote-clients", `{"agentId":"claude"}`, "")
	if w.Code != 201 {
		t.Fatalf("create remote client: %d %s", w.Code, w.Body)
	}
	var created struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	// D cannot DELETE B's client -> 404.
	w = tlsRequest(h, addrD, "DELETE", "/api/v1/remote-clients/"+created.ID, "", "")
	if w.Code != 404 {
		t.Fatalf("D delete B's client: %d %s", w.Code, w.Body)
	}

	// B can still use its client and then DELETE it -> 204.
	w = tlsRequest(h, addrB, "POST", "/mcp?computer=1", mcpInitializeBody, created.Token)
	if w.Code != 200 {
		t.Fatalf("B client still valid: %d %s", w.Code, w.Body)
	}
	w = tlsRequest(h, addrB, "DELETE", "/api/v1/remote-clients/"+created.ID, "", "")
	if w.Code != 204 {
		t.Fatalf("B delete own client: %d %s", w.Code, w.Body)
	}
}
