package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/power"
	"github.com/ShiQu1218/RaspAgent/internal/hub/work"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestComputerRoutingKeepsCredentialsSettingsAndWorkSeparate(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.RecordOwner(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	for id := int64(1); id <= 2; id++ {
		if _, err := s.DB.Exec("INSERT INTO agent_pairing VALUES(?,?,?)", id, fmt.Sprintf("02:00:00:00:00:0%d", id), fmt.Sprintf("http://100.64.0.%d:8765", id)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(s.AgentTokenPath(id), fmt.Appendf(nil, `{"token":"secret-%d"}`, id), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB.Exec("INSERT INTO file_shares VALUES(?,?)", id, fmt.Sprintf(`[{"name":"pc%d","path":"C:/Shared"}]`, id)); err != nil {
			t.Fatal(err)
		}
		repo := work.Repository{DB: s.DB, Computer: id}
		if err := repo.Create(ctx, work.Record{ID: fmt.Sprintf("task-%d", id), Kind: "assistant", CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		base, token, err := pairedCredentials(ctx, Deps{Store: s, computer: id})
		if err != nil || base != fmt.Sprintf("http://100.64.0.%d:8765", id) || token != fmt.Sprintf("secret-%d", id) {
			t.Fatalf("credentials %d: %s %s %v", id, base, token, err)
		}
	}
	h := handler(s)
	w := setupRequest(h, "owner", "GET", "/api/v1/computers", "")
	var computers []api.Computer
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &computers) != nil || len(computers) != 2 || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	for id := 1; id <= 2; id++ {
		query := fmt.Sprintf("?computer=%d", id)
		for _, path := range []string{"/shares", "/work"} {
			w = setupRequest(h, "owner", "GET", "/api/v1"+path+query, "")
			want, other := fmt.Sprintf("pc%d", id), fmt.Sprintf("pc%d", 3-id)
			if path == "/work" {
				want, other = fmt.Sprintf("task-%d", id), fmt.Sprintf("task-%d", 3-id)
			}
			if w.Code != 200 || !strings.Contains(w.Body.String(), want) || strings.Contains(w.Body.String(), other) {
				t.Fatalf("%s: %d %s", path, w.Code, w.Body)
			}
		}
		body := fmt.Sprintf(`{"defaultLocation":{"share":"pc%d","folder":"folder%d"}}`, id, id)
		w = setupRequest(h, "owner", "PUT", "/api/v1/settings/uploads"+query, body)
		if w.Code != 200 {
			t.Fatalf("save: %d %s", w.Code, w.Body)
		}
	}
	for id := 1; id <= 2; id++ {
		w = setupRequest(h, "owner", "GET", fmt.Sprintf("/api/v1/settings/uploads?computer=%d", id), "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), fmt.Sprintf("folder%d", id)) {
			t.Fatalf("uploads: %d %s", w.Code, w.Body)
		}
	}
	w = setupRequest(h, "owner", "POST", "/api/v1/work/task-1/end?computer=2", "")
	if w.Code != 404 {
		t.Fatalf("cross-computer task: %d %s", w.Code, w.Body)
	}
	for _, tc := range []struct {
		query  string
		status int
	}{{"0", 400}, {"-1", 400}, {"invalid", 400}, {"2;computer=1", 400}, {"2&computer=1", 400}, {"999", 404}} {
		w = setupRequest(h, "owner", "POST", "/api/v1/power/wake?computer="+tc.query, "")
		if w.Code != tc.status {
			t.Fatalf("computer %s: %d %s", tc.query, w.Code, w.Body)
		}
	}
	if w = setupRequest(h, "intruder", "GET", "/api/v1/computers?computer=2", ""); w.Code != 403 {
		t.Fatalf("non-owner: %d", w.Code)
	}
	var params string
	if err := s.DB.QueryRow("SELECT params FROM audit_log WHERE operation='upload_settings_write' ORDER BY id DESC LIMIT 1").Scan(&params); err != nil || !strings.Contains(params, `"computerId":2`) {
		t.Fatalf("audit: %s %v", params, err)
	}
}

func TestMCPSelectsComputerWithoutChangingDefault(t *testing.T) {
	s := testStore(t)
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'first','http://100.64.0.1:8765'),(2,'second','http://100.64.0.2:8765'); INSERT INTO file_shares VALUES(1,'[{"name":"first"}]'),(2,'[{"name":"second"}]')`); err != nil {
		t.Fatal(err)
	}
	approvals := ops.NewApprovals(s)
	policy := ops.NewPolicyDecider(s, approvals)
	_, token, err := policy.CreateClient(context.Background(), "client")
	if err != nil {
		t.Fatal(err)
	}
	h := New(Deps{Store: s, Policy: policy, Approvals: approvals, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket})
	for _, tc := range []struct{ suffix, want, other string }{{"", "first", "second"}, {"?computer=2", "second", "first"}} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: "https://hub.example/mcp" + tc.suffix, HTTPClient: &http.Client{Transport: mcpTransport{token, h}}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "files_list", Arguments: map[string]any{}})
		client.Close()
		raw, _ := json.Marshal(result)
		if err != nil || result.IsError || !strings.Contains(string(raw), tc.want) || strings.Contains(string(raw), tc.other) {
			t.Fatalf("MCP: %s %v", raw, err)
		}
	}
}

func TestPowerManagersKeepComputerStateIndependent(t *testing.T) {
	s := testStore(t)
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(2,'02:00:00:00:00:02','http://100.64.0.2:8765')`); err != nil {
		t.Fatal(err)
	}
	manager := power.New(context.Background(), s, ops.NewRunner(s, ops.HumanDecider{}), "unused")
	defer manager.Close()
	child := manager.ForComputer(2)
	if child == manager || child != manager.ForComputer(2) || manager.ForComputer(1) != manager {
		t.Fatal("power managers were not isolated and reused")
	}
	ctx := power.WithRequest(context.Background(), ops.Request{Actor: ops.Actor{Kind: "human", ID: "owner"}, Confirmed: true})
	if err := child.Shutdown(ctx); err == nil || strings.Contains(err.Error(), "not paired") {
		t.Fatalf("second PC fell back to first: %v", err)
	}
}

func TestSelectingAnotherComputerCannotRetargetLiveSession(t *testing.T) {
	h, s, id := permissionFixture(t)
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(2,'02:00:00:00:00:02','http://100.64.0.2:8765')`); err != nil {
		t.Fatal(err)
	}
	w := setupRequest(h, "owner@example.com", "GET", "/api/v1/sessions?computer=2", "")
	if w.Code != 200 || strings.Contains(w.Body.String(), id) {
		t.Fatalf("second PC saw first session: %d %s", w.Code, w.Body)
	}
	w = setupRequest(h, "owner@example.com", "DELETE", "/api/v1/sessions/"+id+"?computer=2", "")
	if w.Code != 404 {
		t.Fatalf("second PC closed first session: %d %s", w.Code, w.Body)
	}
	w = setupRequest(h, "owner@example.com", "GET", "/api/v1/sessions", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), id) || !strings.Contains(w.Body.String(), `"waiting"`) {
		t.Fatalf("original session changed: %d %s", w.Code, w.Body)
	}
}
