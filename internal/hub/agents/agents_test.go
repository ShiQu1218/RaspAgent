package agents_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"errors"
	"github.com/ShiQu1218/RaspAgent/internal/hub/agents"
	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

func repository(t *testing.T) agents.Repository {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'02:00:00:00:00:01','http://100.64.0.1:8765')`); err != nil {
		t.Fatal(err)
	}
	return agents.Repository{DB: s.DB}
}
func draft() agents.Definition {
	return agents.Definition{ID: "source", Name: "Agent", Host: "pc", ComputerID: 1, Start: "agent acp", LocalModelEnv: map[string]string{"MODEL": "{model}", "API_KEY": "secret"}}
}

func TestAgentCommandChangeNeedsConfirmation(t *testing.T) {
	r := repository(t)
	ctx := context.Background()
	d := draft()
	if err := r.Save(ctx, d, true, true); err != nil {
		t.Fatal(err)
	}
	d.Start = "other acp"
	if err := r.Save(ctx, d, false, false); !errors.Is(err, ops.ErrConfirmRequired) {
		t.Fatalf("got %v", err)
	}
	got, err := r.Get(ctx, d.ID)
	if err != nil || got.Start != "agent acp" {
		t.Fatalf("changed: %+v %v", got, err)
	}
	if err := r.Save(ctx, d, false, true); err != nil {
		t.Fatal(err)
	}
}
func TestAgentLocalModelEnvChangeNeedsConfirmation(t *testing.T) {
	r := repository(t)
	ctx := context.Background()
	d := draft()
	if err := r.Save(ctx, d, true, true); err != nil {
		t.Fatal(err)
	}
	d.LocalModelEnv["MODEL"] = "other"
	if err := r.Save(ctx, d, false, false); !errors.Is(err, ops.ErrConfirmRequired) {
		t.Fatalf("got %v", err)
	}
	got, err := r.Get(ctx, d.ID)
	if err != nil || got.LocalModelEnv["MODEL"] != "{model}" {
		t.Fatalf("changed: %+v %v", got, err)
	}
	d = draft()
	d.LocalModelEnv["API_KEY"] = "[set]"
	d.Name = "Renamed"
	if err := r.Save(ctx, d, false, false); err != nil {
		t.Fatal(err)
	}
	got, err = r.Get(ctx, d.ID)
	if err != nil || got.LocalModelEnv["API_KEY"] != "secret" {
		t.Fatalf("lost secret: %+v %v", got, err)
	}
	if agents.Redacted(got).LocalModelEnv["API_KEY"] != "[set]" {
		t.Fatal("secret was not masked")
	}
}
func TestTemplatesPinVersions(t *testing.T) {
	ds := agents.Templates()
	if len(ds) != 3 {
		t.Fatalf("templates: %d", len(ds))
	}
	for _, d := range ds {
		if d.Host == "pc" {
			d.ComputerID = 1
		}
		if err := agents.Validate(d); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(d.Start, "npx") && !strings.Contains(d.Start, "@0.100.0") {
			t.Fatalf("unpinned: %s", d.Start)
		}
		if strings.Contains(d.Start, "@latest") || strings.Contains(d.Start, " -y ") {
			t.Fatalf("latest: %s", d.Start)
		}
	}
}
func TestDuplicateCreatesEditableCopy(t *testing.T) {
	r := repository(t)
	ctx := context.Background()
	d := draft()
	if err := r.Save(ctx, d, true, true); err != nil {
		t.Fatal(err)
	}
	copy, err := r.Duplicate(ctx, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if copy.ID == d.ID || copy.Name != d.Name+" (copy)" {
		t.Fatalf("copy: %+v", copy)
	}
	copy.Start = "edited"
	if err := r.Save(ctx, copy, false, true); err != nil {
		t.Fatal(err)
	}
	got, err := r.Get(ctx, d.ID)
	if err != nil || got.Start != d.Start {
		t.Fatalf("source changed: %+v %v", got, err)
	}
}
func TestPlaceholdersAreExpanded(t *testing.T) {
	d := draft()
	d.LocalModelEnv = map[string]string{"URL": "{apiBase}", "MODEL": "{model}", "CONTEXT": "{context}"}
	env, err := d.ExpandEnv("http://127.0.0.1:1234/v1", "a'{model}", 64000)
	if err != nil || env["URL"] != "http://127.0.0.1:1234/v1" || env["MODEL"] != "a'{model}" || env["CONTEXT"] != "64000" {
		t.Fatalf("env: %v %v", env, err)
	}
	d.LocalModelEnv["BAD"] = "{unknown}"
	r := repository(t)
	if err := r.Save(context.Background(), d, true, true); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("got %v", err)
	}
}
func TestImportValidatesEverythingFirst(t *testing.T) {
	r := repository(t)
	ctx := context.Background()
	d := draft()
	bad := draft()
	bad.Host = "invalid"
	e := engines.Definition{Name: "Engine", Host: "pc", Type: "openai-api", HealthURL: "http://127.0.0.1:1234/health", APIBase: "http://127.0.0.1:1234/v1", Start: "echo ok"}
	_, err := r.Import(ctx, agents.Bundle{Agents: []agents.Definition{d, bad}, Engines: []engines.Definition{e}})
	if err == nil {
		t.Fatal("accepted invalid agent")
	}
	got, err := r.List(ctx)
	if err != nil || len(got) != 0 {
		t.Fatalf("partial import: %v %v", got, err)
	}
	es, err := (engines.Repository{DB: r.DB}).List(ctx)
	if err != nil || len(es) != 0 {
		t.Fatalf("partial engine import: %v %v", es, err)
	}
}
func TestExportImportRoundTrip(t *testing.T) {
	r := repository(t)
	ctx := context.Background()
	d := draft()
	if err := r.Save(ctx, d, true, true); err != nil {
		t.Fatal(err)
	}
	e := engines.Definition{ID: "engine", Name: "Engine", Host: "pc", ComputerID: 1, Type: "openai-api", Start: "serve", APIBase: "http://127.0.0.1:1234/v1", HealthURL: "http://127.0.0.1:1234/v1/models", LoadCommand: "lms load {model} --context-length {context} -y", ContextLength: 1234}
	if err := (engines.Repository{DB: r.DB}).Save(ctx, e, true); err != nil {
		t.Fatal(err)
	}
	b, err := r.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "secret") {
		t.Fatalf("export leaks: %s", raw)
	}
	other := repository(t)
	result, err := other.Import(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	if result.Agents != 1 || result.Engines != 1 || len(result.ValuesToReenter) != 1 || !strings.Contains(result.ValuesToReenter[0], "API_KEY") {
		t.Fatalf("result: %+v", result)
	}
	got, err := other.List(ctx)
	if err != nil || len(got) != 1 || got[0].LocalModelEnv["MODEL"] != "{model}" || got[0].LocalModelEnv["API_KEY"] != "" {
		t.Fatalf("round trip: %v %v", got, err)
	}
	es, err := (engines.Repository{DB: other.DB}).List(ctx)
	if err != nil || len(es) != 1 || es[0].LoadCommand != e.LoadCommand || es[0].ContextLength != 1234 {
		t.Fatalf("engine: %v %v", es, err)
	}
}

func TestImportRejectsInvalidSecretPlaceholder(t *testing.T) {
	r := repository(t)
	d := draft()
	d.LocalModelEnv["API_KEY"] = "{unknown}"
	if _, err := r.Import(context.Background(), agents.Bundle{Agents: []agents.Definition{d}}); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("got %v", err)
	}
}

func TestImportRollsBackDatabaseFailure(t *testing.T) {
	r := repository(t)
	if _, err := r.DB.Exec("CREATE TRIGGER reject_engine BEFORE INSERT ON engines BEGIN SELECT RAISE(FAIL, 'disk full'); END"); err != nil {
		t.Fatal(err)
	}
	_, err := r.Import(context.Background(), agents.Bundle{Agents: []agents.Definition{draft()}, Engines: []engines.Definition{{Name: "Engine", Host: "pc", Type: "openai-api", HealthURL: "http://127.0.0.1:1234/health", APIBase: "http://127.0.0.1:1234/v1", Start: "echo ok"}}})
	if err == nil {
		t.Fatal("missing database error")
	}
	ds, err := r.List(context.Background())
	if err != nil || len(ds) != 0 {
		t.Fatalf("partial write: %v %v", ds, err)
	}
}

func TestAgentValidationBoundaries(t *testing.T) {
	for _, change := range []func(*agents.Definition){
		func(d *agents.Definition) { d.Name = "" }, func(d *agents.Definition) { d.Host = "other" }, func(d *agents.Definition) { d.Start = "bad\x00command" }, func(d *agents.Definition) { d.WorkingDir = "relative" },
		func(d *agents.Definition) { d.AttachmentFolder = "../outside" }, func(d *agents.Definition) { d.AttachmentFolder = `C:\outside` }, func(d *agents.Definition) { d.AttachmentFolder = "/outside" },
		func(d *agents.Definition) { d.ReasoningParameter = "bad parameter" }, func(d *agents.Definition) { d.LocalModelEnv["INVALID=KEY"] = "value" }, func(d *agents.Definition) { d.LocalModelEnv["KEY"] = "bad\x00value" },
	} {
		d := draft()
		change(&d)
		if err := agents.Validate(d); !errors.Is(err, agents.ErrInvalidDefinition) {
			t.Fatalf("accepted: %+v, %v", d, err)
		}
	}
	d := draft()
	d.WorkingDir = "/work"
	d.AttachmentFolder = "attachments/photos"
	d.ReasoningParameter = "reasoning_effort"
	if err := agents.Validate(d); err != nil {
		t.Fatal(err)
	}
}

func TestSecretLookingCommandIsRedactedAndListed(t *testing.T) {
	r := repository(t)
	ctx := context.Background()
	d := agents.Definition{ID: "a", Name: "Agent", Host: "pc", ComputerID: 1, Start: "agent --api-key real-secret"}
	if err := r.Save(ctx, d, true, true); err != nil {
		t.Fatal(err)
	}
	bundle, err := r.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Agents[0].Start != agents.CommandRedacted {
		t.Fatalf("command leaked: %q", bundle.Agents[0].Start)
	}
	result, err := r.Import(ctx, bundle)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.ValuesToReenter) != 1 || !strings.Contains(result.ValuesToReenter[0], "Agent") {
		t.Fatalf("%+v", result.ValuesToReenter)
	}
}

// Claude Code adds /v1/messages itself, so a base ending in /v1 reaches /v1/v1/messages.
func TestExpandEnvOffersAddressWithoutVersionPath(t *testing.T) {
	for _, d := range agents.Templates() {
		if d.Host == "pc" {
			d.ComputerID = 1
		}
		if d.LocalModelEnv["ANTHROPIC_BASE_URL"] == "" {
			continue
		}
		env, err := d.ExpandEnv("http://127.0.0.1:1234/v1", "m", 64000)
		if err != nil {
			t.Fatal(err)
		}
		if env["ANTHROPIC_BASE_URL"] != "http://127.0.0.1:1234" {
			t.Fatalf("%s: %q", d.Name, env["ANTHROPIC_BASE_URL"])
		}
		return
	}
	t.Fatal("no template sets ANTHROPIC_BASE_URL")
}

func TestNodeImportMovesPiAndRepinsComputer(t *testing.T) {
	r := repository(t)
	r.Computer = 1
	r.Node = true
	ctx := context.Background()

	bundle := agents.Bundle{
		Agents: []agents.Definition{
			{Name: "PiAssist", Host: "pi", Start: "codex acp"},
			{Name: "PCAssist", Host: "pc", ComputerID: 3, Start: "claude acp"},
		},
		Engines: []engines.Definition{
			{
				Name:      "PiLlama",
				Host:      "pi",
				Type:      "openai-api",
				Start:     "llama-server",
				HealthURL: "http://127.0.0.1:8080/health",
				APIBase:   "http://127.0.0.1:8080/v1",
			},
		},
	}

	res, err := r.Import(ctx, bundle)
	if err != nil {
		t.Fatalf("Import failed: %v", err)
	}
	if res.Agents != 2 || res.Engines != 1 {
		t.Fatalf("Import counts = %+v, want 2 agents and 1 engine", res)
	}
	wantReenter := []string{
		"PiAssist: moved from the Raspberry Pi; check its command",
		"PiLlama: moved from the Raspberry Pi; check its command",
	}
	if len(res.ValuesToReenter) != 2 || res.ValuesToReenter[0] != wantReenter[0] || res.ValuesToReenter[1] != wantReenter[1] {
		t.Fatalf("ValuesToReenter = %v, want %v", res.ValuesToReenter, wantReenter)
	}

	gotAgents, err := r.List(ctx)
	if err != nil || len(gotAgents) != 2 {
		t.Fatalf("List agents = %+v, err=%v", gotAgents, err)
	}
	for _, a := range gotAgents {
		if a.Host != "pc" || a.ComputerID != 1 {
			t.Errorf("agent %q: host=%q computerId=%d, want pc and 1", a.Name, a.Host, a.ComputerID)
		}
	}

	gotEngines, err := (engines.Repository{DB: r.DB}).List(ctx)
	if err != nil || len(gotEngines) != 1 {
		t.Fatalf("List engines = %+v, err=%v", gotEngines, err)
	}
	if gotEngines[0].Host != "pc" || gotEngines[0].ComputerID != 1 {
		t.Errorf("engine %q: host=%q computerId=%d, want pc and 1", gotEngines[0].Name, gotEngines[0].Host, gotEngines[0].ComputerID)
	}
}

