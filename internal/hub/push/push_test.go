package push

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	_ "modernc.org/sqlite"
)

func testPushDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "push.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	_, err = db.Exec(`
		CREATE TABLE push_config (id INTEGER PRIMARY KEY CHECK (id = 1), vapid_public TEXT NOT NULL, vapid_private TEXT NOT NULL, enabled INTEGER NOT NULL DEFAULT 0);
		CREATE TABLE push_subscriptions (endpoint TEXT PRIMARY KEY, p256dh TEXT NOT NULL, auth TEXT NOT NULL, created_at INTEGER NOT NULL);
	`)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func testSubKeys(t *testing.T) (string, string) {
	t.Helper()
	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	return b64url(priv.PublicKey().Bytes()), b64url(auth)
}

func TestEncryptAndSignVAPID(t *testing.T) {
	pub, priv, err := GenerateVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}
	p256dh, auth := testSubKeys(t)
	body, err := EncryptPayload(p256dh, auth, []byte(`{"title":"RaspAgent","body":"1 approval pending"}`))
	if err != nil {
		t.Fatalf("EncryptPayload: %v", err)
	}
	if len(body) < 16+4+1+65+16 {
		t.Fatalf("encrypted body too short: %d", len(body))
	}
	hdr, err := SignVAPIDHeader("https://fcm.googleapis.com/fcm/send/abc", "mailto:owner@raspagent.local", pub, priv, New(nil, nil).now())
	if err != nil {
		t.Fatalf("SignVAPIDHeader: %v", err)
	}
	if !strings.HasPrefix(hdr, "vapid t=") || !strings.Contains(hdr, ", k="+pub) {
		t.Fatalf("unexpected VAPID header: %s", hdr)
	}
}

func TestServiceSubscribeNotifyAndPruneGone(t *testing.T) {
	var delivered atomic.Int32
	var status atomic.Int32
	status.Store(http.StatusCreated)
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Encoding") != "aes128gcm" || !strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") {
			t.Errorf("missing web push headers: %v", r.Header)
		}
		delivered.Add(1)
		w.WriteHeader(int(status.Load()))
	}))
	defer ts.Close()

	svc := New(testPushDB(t), ts.Client())
	svc.allowLocal = true
	p256dh, auth := testSubKeys(t)

	cfg, err := svc.Subscribe(context.Background(), Subscription{Endpoint: ts.URL + "/sub/1", P256dh: p256dh, Auth: auth})
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Enabled || cfg.SubscribedCount != 1 || cfg.PublicKey == "" {
		t.Fatalf("unexpected config: %+v", cfg)
	}

	if err := svc.Notify(context.Background(), Message{Title: "RaspAgent", Body: "1 approval pending", URL: "#/approvals"}); err != nil {
		t.Fatal(err)
	}
	if delivered.Load() != 1 {
		t.Fatalf("delivered=%d", delivered.Load())
	}

	// 410 Gone must automatically prune the stale subscription.
	status.Store(http.StatusGone)
	if err := svc.Notify(context.Background(), Message{Title: "RaspAgent", Body: "ping"}); err != nil {
		t.Fatal(err)
	}
	cfg, err = svc.Config(context.Background())
	if err != nil || cfg.SubscribedCount != 0 {
		t.Fatalf("expected 410 subscription to be pruned, got %+v err=%v", cfg, err)
	}
}

func TestServiceRejectsLoopbackEndpoint(t *testing.T) {
	svc := New(testPushDB(t), nil)
	p256dh, auth := testSubKeys(t)
	if _, err := svc.Subscribe(context.Background(), Subscription{Endpoint: "https://127.0.0.1/push", P256dh: p256dh, Auth: auth}); err == nil {
		t.Fatal("expected loopback push endpoint to be rejected")
	}
}
