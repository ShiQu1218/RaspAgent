package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/node/peers"
)

func TestPeerWakePlugin(t *testing.T) {
	s := testStore(t)
	if err := s.RecordOwner(context.Background(), owner); err != nil {
		t.Fatal(err)
	}

	t.Run("404 when plugin is off", func(t *testing.T) {
		h := New(Deps{
			Store:        s,
			HubURL:       "https://hub.example",
			IdentityMode: identity.ModeServeSocket,
		})
		w := setupRequest(h, owner, http.MethodPost, "/api/v1/peers/desk.tail1.ts.net/wake", "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("POST wake with plugin off = %d %s, want 404", w.Code, w.Body)
		}
	})

	type sentPacket struct {
		iface string
		mac   string
	}
	var (
		sent    []sentPacket
		sendErr error
	)
	peerMACs := map[string][]string{
		"desk.tail1.ts.net":  {"aa:bb:cc:dd:ee:01", "aa:bb:cc:dd:ee:02"},
		"nomac.tail1.ts.net": {},
	}

	h := New(Deps{
		Store:         s,
		HubURL:        "https://hub.example",
		IdentityMode:  identity.ModeServeSocket,
		WakeInterface: "eth0",
		SendMagicPacket: func(_ context.Context, iface, mac string) error {
			sent = append(sent, sentPacket{iface: iface, mac: mac})
			return sendErr
		},
		Peers: fakePeers{
			macsFn: func(_ context.Context, dnsName string) ([]string, error) {
				macs, ok := peerMACs[dnsName]
				if !ok {
					return nil, peers.ErrUnknownPeer
				}
				return macs, nil
			},
		},
	})

	t.Run("unknown peer 404 with zero sends", func(t *testing.T) {
		sent = nil
		w := setupRequest(h, owner, http.MethodPost, "/api/v1/peers/stranger.tail1.ts.net/wake", "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("unknown peer = %d %s, want 404", w.Code, w.Body)
		}
		if len(sent) != 0 {
			t.Fatalf("sent = %v, want 0 packets", sent)
		}
	})

	t.Run("no cached MACs returns 409 no_mac", func(t *testing.T) {
		sent = nil
		w := setupRequest(h, owner, http.MethodPost, "/api/v1/peers/nomac.tail1.ts.net/wake", "")
		if w.Code != http.StatusConflict {
			t.Fatalf("no MACs = %d %s, want 409", w.Code, w.Body)
		}
		var errBody struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &errBody); err != nil {
			t.Fatalf("decode error: %v", err)
		}
		if errBody.Error.Code != "no_mac" {
			t.Errorf("code = %q, want no_mac", errBody.Error.Code)
		}
		const wantMsg = "That computer has not reported a network card yet. Turn it on once with RaspAgent running."
		if errBody.Error.Message != wantMsg {
			t.Errorf("message = %q, want %q", errBody.Error.Message, wantMsg)
		}
		if len(sent) != 0 {
			t.Fatalf("sent = %v, want 0 packets", sent)
		}
	})

	t.Run("two MACs sends two packets on configured interface and returns 202", func(t *testing.T) {
		sent = nil
		sendErr = nil
		w := setupRequest(h, owner, http.MethodPost, "/api/v1/peers/desk.tail1.ts.net/wake", "")
		if w.Code != http.StatusAccepted {
			t.Fatalf("wake = %d %s, want 202", w.Code, w.Body)
		}
		if len(sent) != 2 {
			t.Fatalf("len(sent) = %d, want 2: %+v", len(sent), sent)
		}
		if sent[0] != (sentPacket{iface: "eth0", mac: "aa:bb:cc:dd:ee:01"}) || sent[1] != (sentPacket{iface: "eth0", mac: "aa:bb:cc:dd:ee:02"}) {
			t.Fatalf("sent = %+v", sent)
		}
	})

	t.Run("send failure returns 502 wake_failed", func(t *testing.T) {
		sent = nil
		sendErr = errors.New("network unreachable")
		w := setupRequest(h, owner, http.MethodPost, "/api/v1/peers/desk.tail1.ts.net/wake", "")
		if w.Code != http.StatusBadGateway {
			t.Fatalf("wake failure = %d %s, want 502", w.Code, w.Body)
		}
		if !strings.Contains(w.Body.String(), `"code":"wake_failed"`) || !strings.Contains(w.Body.String(), "Could not send the wake packet on eth0.") {
			t.Fatalf("unexpected error body: %s", w.Body)
		}
	})
}
