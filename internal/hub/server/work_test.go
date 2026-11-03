package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ShiQu1218/raspberry-agent/internal/hub/mcpserver"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/work"
)

func TestWorkRoutesMergePageAndDelete(t *testing.T) {
	h, s, id := permissionFixture(t)
	w := setupRequest(h, "owner@example.com", "GET", "/api/v1/work?limit=1", "")
	if w.Code != 200 {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	var page struct {
		Items      []work.Record
		NextBefore *string
	}
	json.Unmarshal(w.Body.Bytes(), &page)
	if len(page.Items) != 1 || page.Items[0].ID != id || page.Items[0].State != "waiting" {
		t.Fatalf("page = %s", w.Body)
	}
	r := work.Repository{DB: s.DB}
	if err := r.Create(context.Background(), work.Record{ID: "older", Kind: "model"}); err != nil {
		t.Fatal(err)
	}
	w = setupRequest(h, "owner@example.com", "GET", "/api/v1/work?limit=1", "")
	json.Unmarshal(w.Body.Bytes(), &page)
	if page.NextBefore == nil {
		t.Fatalf("missing cursor: %s", w.Body)
	}
	w = setupRequest(h, "owner@example.com", "GET", "/api/v1/work?limit=1&before="+*page.NextBefore, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"id":"older"`) {
		t.Fatalf("next: %d %s", w.Code, w.Body)
	}
	if err := r.End(context.Background(), "older"); err != nil {
		t.Fatal(err)
	}
	w = setupRequest(h, "owner@example.com", "DELETE", "/api/v1/work", "")
	if w.Code != 204 {
		t.Fatalf("delete ended: %d %s", w.Code, w.Body)
	}
	if _, err := r.Get(context.Background(), id); err != nil {
		t.Fatal("deleted live work", err)
	}
	if _, err := r.Get(context.Background(), "older"); err == nil {
		t.Fatal("kept ended work")
	}
	w = setupRequest(h, "owner@example.com", "DELETE", "/api/v1/work/"+id, "")
	if w.Code != 204 {
		t.Fatalf("delete live: %d %s", w.Code, w.Body)
	}
	w = setupRequest(h, "owner@example.com", "POST", "/api/v1/sessions/"+id+"/prompt", `{"text":"after delete"}`)
	if w.Code == 202 {
		t.Fatal("deleted session still accepts prompts")
	}
	w = setupRequest(h, "owner@example.com", "GET", "/api/v1/work/"+id+"/events", "")
	if w.Code != 404 {
		t.Fatalf("deleted events: %d %s", w.Code, w.Body)
	}
}
func TestHistoryRejectsNonHumanIdentities(t *testing.T) {
	h, _, _ := permissionFixture(t)
	for _, route := range []struct{ method, path string }{{"GET", "/work"}, {"GET", "/work/id/events"}, {"POST", "/work/id/end"}, {"DELETE", "/work/id"}, {"DELETE", "/work"}, {"GET", "/settings/history"}, {"PUT", "/settings/history"}} {
		req := httptest.NewRequest(route.method, "http://localhost/api/v1"+route.path, strings.NewReader(`{"retentionDays":90}`))
		req.Header.Set("Authorization", "Bearer external")
		req.Header.Set("Origin", "https://hub.example")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s %s = %d", route.method, route.path, w.Code)
		}
	}
	for name := range mcpserver.ToolClasses() {
		if strings.Contains(name, "work") || strings.Contains(name, "history") || strings.Contains(name, "session") {
			t.Fatalf("history tool exposed: %s", name)
		}
	}
}
func TestHistorySettingsAndValidation(t *testing.T) {
	h, _, _ := permissionFixture(t)
	for _, days := range []string{"30", "90", "365", "0"} {
		w := setupRequest(h, "owner@example.com", "PUT", "/api/v1/settings/history", `{"retentionDays":`+days+`}`)
		if w.Code != 200 {
			t.Fatalf("save: %d %s", w.Code, w.Body)
		}
		w = setupRequest(h, "owner@example.com", "GET", "/api/v1/settings/history", "")
		if !strings.Contains(w.Body.String(), `"retentionDays":`+days) {
			t.Fatal(w.Body)
		}
	}
	for _, body := range []string{`{}`, `null`, `{"retentionDays":1}`, `{"retentionDays":90,"extra":1}`, `{"retentionDays":90} {}`} {
		w := setupRequest(h, "owner@example.com", "PUT", "/api/v1/settings/history", body)
		if w.Code != 400 {
			t.Fatalf("invalid %s: %d", body, w.Code)
		}
	}
	for _, path := range []string{"/work?limit=0", "/work?limit=501", "/work?before=bad", "/work/id/events?after=-1", "/work/id/events?limit=no"} {
		w := setupRequest(h, "owner@example.com", "GET", "/api/v1"+path, "")
		if w.Code != 400 {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
}

func TestChatHistoryAndFailureIsolation(t *testing.T) {
	h, s, host := engineFixture(t)
	engine := createEngine(t, h)
	host.proxy = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\ndata: [DONE]\n\n")
	})
	body := `{"engineId":"` + engine.Id + `","messages":[{"role":"user","content":"Question"}]}`
	w := requireResponse(t, h, "POST", "/api/v1/chat", body, 200)
	if !strings.HasPrefix(w.Body.String(), "event: work\ndata: ") {
		t.Fatalf("first event = %s", w.Body)
	}
	var data struct{ ID string }
	line := strings.Split(w.Body.String(), "\n")[1]
	if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &data); err != nil || data.ID == "" {
		t.Fatalf("work event = %s", line)
	}
	repo := work.Repository{DB: s.DB}
	events, err := repo.Events(context.Background(), data.ID, 0, 50)
	if err != nil || len(events) != 3 || events[0].Kind != "prompt" || events[1].Kind != "text" || events[2].Kind != "done" {
		t.Fatalf("history = %+v, %v", events, err)
	}
	body = strings.Replace(body, `"engineId":`, `"workId":"`+data.ID+`","engineId":`, 1)
	requireResponse(t, h, "POST", "/api/v1/chat", body, 200)
	events, _ = repo.Events(context.Background(), data.ID, 0, 50)
	if len(events) != 6 {
		t.Fatalf("continuation events = %+v", events)
	}
	if _, err = s.DB.Exec(`CREATE TRIGGER fail_history BEFORE INSERT ON work_events BEGIN SELECT RAISE(FAIL,'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	w = requireResponse(t, h, "POST", "/api/v1/chat", body, 200)
	if !strings.Contains(w.Body.String(), "event: delta") || !strings.Contains(w.Body.String(), "event: done") {
		t.Fatalf("live chat stopped: %s", w.Body)
	}
	if err = repo.End(context.Background(), data.ID); err != nil {
		t.Fatal(err)
	}
	requireResponse(t, h, "POST", "/api/v1/chat", body, 409)
}

func TestHistoryRequiresRegisteredOwner(t *testing.T) {
	h, _, _ := permissionFixture(t)
	for _, login := range []string{"", "other@example.com"} {
		w := setupRequest(h, login, "GET", "/api/v1/work", "")
		if w.Code != 403 {
			t.Fatalf("login %q: %d", login, w.Code)
		}
	}
	h = handler(testStore(t))
	w := setupRequest(h, "owner@example.com", "GET", "/api/v1/work", "")
	if w.Code != 403 {
		t.Fatalf("unregistered: %d", w.Code)
	}
}

func TestWorkEventPagination(t *testing.T) {
	h, s, id := permissionFixture(t)
	repo := work.Repository{DB: s.DB}
	for _, kind := range []string{"prompt", "done"} {
		if err := repo.Append(context.Background(), id, kind, json.RawMessage(`{"text":"hello"}`)); err != nil {
			t.Fatal(err)
		}
	}
	w := requireResponse(t, h, "GET", "/api/v1/work/"+id+"/events?limit=1", "", 200)
	var page struct {
		Items     []work.Event
		NextAfter *int64
	}
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.NextAfter == nil || *page.NextAfter != 1 || page.Items[0].Kind != "permission" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("page = %s", w.Body)
	}
	w = requireResponse(t, h, "GET", "/api/v1/work/"+id+"/events?after=1&limit=2", "", 200)
	json.Unmarshal(w.Body.Bytes(), &page)
	if len(page.Items) != 2 || page.NextAfter != nil || page.Items[0].Seq != 2 {
		t.Fatalf("next = %s", w.Body)
	}
	w = requireResponse(t, h, "GET", "/api/v1/work/"+id+"/events?after=3", "", 200)
	if strings.TrimSpace(w.Body.String()) != `{"items":[],"nextAfter":null}` {
		t.Fatalf("empty page = %s", w.Body)
	}
}

func TestEndAndDeleteCancelLiveModelChat(t *testing.T) {
	for _, action := range []string{"end", "delete"} {
		t.Run(action, func(t *testing.T) {
			h, s, host := engineFixture(t)
			engine := createEngine(t, h)
			started := make(chan struct{})
			stopped := make(chan struct{})
			host.proxy = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(started); <-r.Context().Done(); close(stopped) })
			finished := make(chan struct{})
			go func() {
				setupRequest(h, "owner@example.com", "POST", "/api/v1/chat", `{"engineId":"`+engine.Id+`","messages":[{"role":"user","content":"wait"}]}`)
				close(finished)
			}()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("chat did not start")
			}
			repo := work.Repository{DB: s.DB}
			records, err := repo.List(context.Background(), "", 10)
			if err != nil || len(records) != 1 {
				t.Fatalf("records = %+v, %v", records, err)
			}
			id := records[0].ID
			w := requireResponse(t, h, "GET", "/api/v1/work", "", 200)
			if !strings.Contains(w.Body.String(), `"state":"working"`) {
				t.Fatalf("live model state = %s", w.Body)
			}
			if action == "end" {
				requireResponse(t, h, "POST", "/api/v1/work/"+id+"/end", "", 204)
			} else {
				requireResponse(t, h, "DELETE", "/api/v1/work/"+id, "", 204)
			}
			select {
			case <-stopped:
			case <-time.After(3 * time.Second):
				t.Fatal("chat was not canceled")
			}
			select {
			case <-finished:
			case <-time.After(3 * time.Second):
				t.Fatal("chat did not finish")
			}
			if action == "end" {
				record, err := repo.Get(context.Background(), id)
				if err != nil || record.EndedAt == nil {
					t.Fatalf("end = %+v, %v", record, err)
				}
				events, err := repo.Events(context.Background(), id, 0, 10)
				if err != nil || len(events) == 0 || events[0].Kind != "prompt" {
					t.Fatalf("history = %+v, %v", events, err)
				}
			} else {
				if _, err = repo.Get(context.Background(), id); err == nil {
					t.Fatal("deleted chat recreated its record")
				}
				events, err := repo.Events(context.Background(), id, 0, 10)
				if err != nil || len(events) != 0 {
					t.Fatalf("deleted events = %+v, %v", events, err)
				}

			}
		})
	}
}

func TestEndWorkKeepsHistoryAndClosesAssistant(t *testing.T) {
	h, store, id := permissionFixture(t)
	repo := work.Repository{DB: store.DB}
	ctx := context.Background()
	if err := repo.Create(ctx, work.Record{ID: "model-end", Kind: "model"}); err != nil {
		t.Fatal(err)
	}
	for _, task := range []string{id, "model-end"} {
		before, err := repo.Events(ctx, task, 0, 50)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			requireResponse(t, h, "POST", "/api/v1/work/"+task+"/end", "", 204)
		}
		record, err := repo.Get(ctx, task)
		if err != nil || record.EndedAt == nil {
			t.Fatalf("not ended: %+v, %v", record, err)
		}
		after, err := repo.Events(ctx, task, 0, 50)
		if err != nil || len(after) < len(before) || !reflect.DeepEqual(after[:len(before)], before) {
			t.Fatalf("history lost: %+v, %v", after, err)
		}
	}
	w := setupRequest(h, "owner@example.com", "POST", "/api/v1/sessions/"+id+"/prompt", `{"text":"after end"}`)
	if w.Code == 202 {
		t.Fatal("ended assistant still accepts prompts")
	}
	requireResponse(t, h, "POST", "/api/v1/work/missing/end", "", 404)
	for _, login := range []string{"", "other@example.com"} {
		w := setupRequest(h, login, "POST", "/api/v1/work/model-end/end", "")
		if w.Code != 403 {
			t.Fatalf("login %q: %d", login, w.Code)
		}
	}
}
