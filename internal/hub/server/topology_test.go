package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/ShiQu1218/RaspAgent/internal/hub/grants"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
	"github.com/ShiQu1218/RaspAgent/internal/node/peers"
)

const owner = "owner@example.com"

func topologyHandler(t *testing.T) (http.Handler, *store.Store) {
	t.Helper()
	s := testStore(t)
	if err := s.RecordOwner(context.Background(), owner); err != nil {
		t.Fatal(err)
	}
	stmts := []string{
		`INSERT INTO agent_pairing VALUES(1,'one','http://one:1'),(2,'two','http://two:2')`,
		`INSERT INTO agents(id,definition) VALUES('pi1','{"id":"pi1","name":"Pi","host":"pi","start":"x","localModelEnv":{"API_KEY":"s3cret"}}')`,
		`INSERT INTO agents(id,definition) VALUES('pc2','{"id":"pc2","name":"Two","host":"pc","computerId":2,"start":"x","engineId":"e2"}')`,
		`INSERT INTO engines(id,definition) VALUES('e1','{"id":"e1","name":"M1","host":"pc","computerId":1,"type":"openai-api"}')`,
		`INSERT INTO engines(id,definition) VALUES('e2','{"id":"e2","name":"M2","host":"pc","computerId":2,"type":"openai-api"}')`,
		`INSERT INTO control_grants VALUES('pi1',1,'{"read":"allow","control":"allow","high-risk":"approve","engine-config":"deny","permission-admin":"deny"}')`,
	}
	for _, q := range stmts {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return handler(s), s
}

type topologyBody struct {
	Computers  []map[string]any          `json:"computers"`
	Assistants []map[string]any          `json:"assistants"`
	Models     []map[string]any          `json:"models"`
	Grants     []map[string]any          `json:"grants"`
	Layout     map[string]map[string]any `json:"layout"`
	Finding    map[string]any            `json:"finding"`
}

func getTopology(t *testing.T, h http.Handler) (topologyBody, string) {
	t.Helper()
	w := setupRequest(h, owner, "GET", "/api/v1/topology", "")
	if w.Code != 200 {
		t.Fatalf("GET: %d %s", w.Code, w.Body)
	}
	var body topologyBody
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body, w.Body.String()
}

func TestTopologyListsEveryComputerAndDefinition(t *testing.T) {
	h, _ := topologyHandler(t)
	body, raw := getTopology(t, h)
	if len(body.Computers) != 2 || body.Computers[0]["state"] != "unknown" || len(body.Assistants) != 2 || len(body.Models) != 2 || len(body.Grants) != 1 || body.Finding != nil {
		t.Fatalf("unexpected topology: %s", raw)
	}
	if body.Assistants[0]["engineId"] != "e2" || body.Assistants[0]["computerId"] != float64(2) {
		t.Fatalf("assistant link lost: %s", raw)
	}
	if strings.Contains(raw, "s3cret") {
		t.Fatalf("secret leaked: %s", raw)
	}
	if body.Layout == nil {
		t.Fatalf("layout must be an object: %s", raw)
	}
}

func TestTopologyFindingHighRiskWithoutApproval(t *testing.T) {
	h, s := topologyHandler(t)
	if _, err := s.DB.Exec(`INSERT INTO control_grants VALUES('pc2',2,'{"read":"allow","control":"allow","high-risk":"allow","engine-config":"deny","permission-admin":"deny"}'),('pc2',1,'{"read":"allow","control":"allow","high-risk":"allow","engine-config":"deny","permission-admin":"deny"}')`); err != nil {
		t.Fatal(err)
	}
	body, raw := getTopology(t, h)
	if body.Finding["kind"] != "high-risk-without-approval" || body.Finding["agentId"] != "pc2" || body.Finding["computerId"] != float64(1) {
		t.Fatalf("finding: %s", raw)
	}
}

func TestLayoutRoundTripAndValidation(t *testing.T) {
	h, _ := topologyHandler(t)
	put := func(body string) int {
		return setupRequest(h, owner, "PUT", "/api/v1/topology/layout", body).Code
	}
	if code := put(`{"positions":{"pi":{"x":1.5,"y":-2},"computer:1":{"x":10,"y":20}}}`); code != 204 {
		t.Fatalf("valid: %d", code)
	}
	if code := put(`{"positions":{"pi":{"x":3,"y":4}}}`); code != 204 {
		t.Fatalf("upsert: %d", code)
	}
	body, raw := getTopology(t, h)
	if body.Layout["pi"]["x"] != float64(3) || body.Layout["computer:1"]["y"] != float64(20) {
		t.Fatalf("round trip: %s", raw)
	}
	for name, bad := range map[string]string{
		"key":    `{"positions":{"bogus":{"x":1,"y":1}}}`,
		"string": `{"positions":{"pi":{"x":"NaN","y":1}}}`,
		"huge":   `{"positions":{"pi":{"x":1e999,"y":1}}}`,
		"unk":    `{"positions":{},"extra":1}`,
	} {
		if code := put(bad); code != 400 {
			t.Fatalf("%s: %d", name, code)
		}
	}
	var many strings.Builder
	many.WriteString(`{"positions":{`)
	for i := 0; i < 501; i++ {
		if i > 0 {
			many.WriteString(",")
		}
		many.WriteString(`"model:m` + strconv.Itoa(i) + `":{"x":0,"y":0}`)
	}
	many.WriteString("}}")
	w := setupRequest(h, owner, "PUT", "/api/v1/topology/layout", many.String())
	if w.Code != 400 || !strings.Contains(w.Body.String(), "invalid_layout") {
		t.Fatalf("501 keys: %d %s", w.Code, w.Body)
	}
}

func TestTopologyRefusesAITokens(t *testing.T) {
	h, s := topologyHandler(t)
	_, token, err := ops.NewPolicyDecider(s, nil).CreateClient(context.Background(), "client")
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range [][2]string{{"GET", "/api/v1/topology"}, {"PUT", "/api/v1/topology/layout"}} {
		r := httptest.NewRequest(call[0], "http://localhost"+call[1], strings.NewReader(`{"positions":{}}`))
		r.Header.Set("Tailscale-User-Login", owner)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 401 || !strings.Contains(w.Body.String(), "human_required") {
			t.Fatalf("%s: %d %s", call[0], w.Code, w.Body)
		}
	}
}

func TestAgentEngineOnOtherComputerRejected(t *testing.T) {
	h, _ := topologyHandler(t)
	put := func(host, engine string, computer int) *httptest.ResponseRecorder {
		body := `{"name":"Two","host":"` + host + `","start":"x","confirmed":true,"engineId":"` + engine + `"`
		if computer > 0 {
			body += `,"computerId":` + string(rune('0'+computer))
		}
		return setupRequest(h, owner, "PUT", "/api/v1/agents/pc2?computer=2", body+"}")
	}
	if w := put("pc", "e1", 2); w.Code != 400 || !strings.Contains(w.Body.String(), "model_on_other_computer") {
		t.Fatalf("other computer: %d %s", w.Code, w.Body)
	}
	if w := put("pc", "nope", 2); w.Code != 400 || !strings.Contains(w.Body.String(), "invalid_agent") {
		t.Fatalf("unknown: %d %s", w.Code, w.Body)
	}
	if w := put("pc", "e2", 2); w.Code != 200 {
		t.Fatalf("same computer: %d %s", w.Code, w.Body)
	}
}

func TestAgentWithDeletedEngineStillSaves(t *testing.T) {
	h, s := topologyHandler(t)
	if _, err := s.DB.Exec(`DELETE FROM engines WHERE id='e2'`); err != nil {
		t.Fatal(err)
	}
	body, raw := getTopology(t, h)
	if len(body.Models) != 1 || body.Assistants[0]["engineId"] != "e2" {
		t.Fatalf("dangling id must load: %s", raw)
	}
	// Assistants sort by id, so pc2 is first. The screen draws no link, but renaming or moving the card still saves with the stale id.
	w := setupRequest(h, owner, "PUT", "/api/v1/agents/pc2?computer=2", `{"name":"Renamed","host":"pc","computerId":2,"start":"x","confirmed":true,"engineId":"e2"}`)
	if w.Code != 200 {
		t.Fatalf("stale engineId: %d %s", w.Code, w.Body)
	}
}

type fakePeers struct {
	views     []peers.View
	setFn     func(context.Context, string, string, ops.Policy) (grants.RemoteGrant, error)
	deleteFn  func(context.Context, string, string) error
	clientsFn func(context.Context, string) []peers.RemoteClient
	releaseFn func(context.Context, peers.RemoteClient) error
	macsFn    func(context.Context, string) ([]string, error)
}

func (f fakePeers) MACs(ctx context.Context, dnsName string) ([]string, error) {
	if f.macsFn != nil {
		return f.macsFn(ctx, dnsName)
	}
	return nil, peers.ErrUnknownPeer
}

func (f fakePeers) Views(context.Context) ([]peers.View, error) {
	return f.views, nil
}

func (f fakePeers) SetGrant(ctx context.Context, peer, agentID string, p ops.Policy) (grants.RemoteGrant, error) {
	if f.setFn != nil {
		return f.setFn(ctx, peer, agentID, p)
	}
	return grants.RemoteGrant{}, peers.ErrUnknownPeer
}

func (f fakePeers) DeleteGrant(ctx context.Context, peer, agentID string) error {
	if f.deleteFn != nil {
		return f.deleteFn(ctx, peer, agentID)
	}
	return peers.ErrUnknownPeer
}

func (f fakePeers) Clients(ctx context.Context, agentID string) []peers.RemoteClient {
	if f.clientsFn != nil {
		return f.clientsFn(ctx, agentID)
	}
	return nil
}

func (f fakePeers) Release(ctx context.Context, rc peers.RemoteClient) error {
	if f.releaseFn != nil {
		return f.releaseFn(ctx, rc)
	}
	return nil
}

func TestPeersRoute(t *testing.T) {
	s := testStore(t)
	if err := s.RecordOwner(context.Background(), owner); err != nil {
		t.Fatal(err)
	}

	// nil Peers returns [].
	nilHandler := handler(s)
	w := setupRequest(nilHandler, owner, "GET", "/api/v1/peers", "")
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("nil Peers: %d %s", w.Code, w.Body)
	}

	// With a fake Peers returning one view, owner gets 200 and the array.
	h := New(Deps{
		Store:        s,
		HubURL:       "https://hub.example",
		IdentityMode: identity.ModeServeSocket,
		Peers: fakePeers{
			views: []peers.View{
				{
					Name:     "desk",
					DNSName:  "desk.tail1.ts.net",
					URL:      "https://desk.tail1.ts.net:8443",
					OS:       "windows",
					State:    "online",
					Topology: json.RawMessage(`{"computers":[],"assistants":[],"models":[],"grants":[],"layout":{}}`),
				},
			},
		},
	})
	w = setupRequest(h, owner, "GET", "/api/v1/peers", "")
	if w.Code != 200 {
		t.Fatalf("GET /api/v1/peers: %d %s", w.Code, w.Body)
	}
	var got []peers.View
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode peers: %v", err)
	}
	if len(got) != 1 || got[0].Name != "desk" || got[0].DNSName != "desk.tail1.ts.net" || got[0].State != "online" {
		t.Fatalf("unexpected peers response: %+v", got)
	}

	// A request with an Authorization header gets 401 human_required.
	req := httptest.NewRequest("GET", "http://localhost/api/v1/peers", nil)
	req.Header.Set("Tailscale-User-Login", owner)
	req.Header.Set("Authorization", "Bearer some-token")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 401 || !strings.Contains(rec.Body.String(), "human_required") {
		t.Fatalf("with Authorization header: %d %s", rec.Code, rec.Body)
	}
}

func TestLayoutAcceptsPeerKey(t *testing.T) {
	h, _ := topologyHandler(t)
	w := setupRequest(h, owner, "PUT", "/api/v1/topology/layout", `{"positions":{"peer:desk.tail1.ts.net":{"x":420,"y":0}}}`)
	if w.Code != 204 {
		t.Fatalf("PUT peer layout key: %d %s", w.Code, w.Body)
	}
	body, raw := getTopology(t, h)
	if body.Layout["peer:desk.tail1.ts.net"]["x"] != float64(420) {
		t.Fatalf("peer layout not saved: %s", raw)
	}
}

func TestTopologyNodePluginsAndMACs(t *testing.T) {
	s := testStore(t)
	if err := s.RecordOwner(context.Background(), owner); err != nil {
		t.Fatal(err)
	}

	// Default Deps (nil Plugins and nil MACs) still produces non-null arrays.
	defaultHandler := handler(s)
	w := setupRequest(defaultHandler, owner, "GET", "/api/v1/topology", "")
	if w.Code != 200 {
		t.Fatalf("GET default topology: %d %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), `"node":{"macs":[],"plugins":[]}`) && !strings.Contains(w.Body.String(), `"node":{"plugins":[],"macs":[]}`) {
		t.Fatalf("default topology missing non-null node fields: %s", w.Body)
	}

	h := New(Deps{
		Store:        s,
		HubURL:       "https://hub.example",
		IdentityMode: identity.ModeServeSocket,
		Plugins:      []string{"monitor", "wol"},
		MACs:         func() []string { return []string{"aa:bb:cc:dd:ee:ff"} },
	})
	w = setupRequest(h, owner, "GET", "/api/v1/topology", "")
	if w.Code != 200 {
		t.Fatalf("GET topology: %d %s", w.Code, w.Body)
	}
	var got struct {
		Node struct {
			Plugins []string `json:"plugins"`
			MACs    []string `json:"macs"`
		} `json:"node"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode topology: %v", err)
	}
	if len(got.Node.Plugins) != 2 || got.Node.Plugins[0] != "monitor" || got.Node.Plugins[1] != "wol" {
		t.Fatalf("node.plugins = %v, want [monitor wol]", got.Node.Plugins)
	}
	if len(got.Node.MACs) != 1 || got.Node.MACs[0] != "aa:bb:cc:dd:ee:ff" {
		t.Fatalf("node.macs = %v, want [aa:bb:cc:dd:ee:ff]", got.Node.MACs)
	}
}


