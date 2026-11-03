package power

import (
	"context"
	"github.com/ShiQu1218/raspberry-agent/internal/agentproto"
	"testing"
)

func TestHubAndAgentCanUpdateSeparately(t *testing.T) {
	for _, tc := range []struct {
		protocol int
		target   string
	}{{0, "agent"}, {agentproto.ProtocolVersion + 1, "hub"}} {
		m, a, _, _, _ := fixture(t)
		a.err, a.health.Protocol = nil, tc.protocol
		m.poll(context.Background())
		status := m.Status()
		if status.State != "incompatible" || status.UpdateTarget == nil || string(*status.UpdateTarget) != tc.target {
			t.Fatalf("mismatch: %+v", status)
		}
		a.health.Protocol = agentproto.ProtocolVersion
		m.poll(context.Background())
		if m.Status().UpdateTarget != nil {
			t.Fatal("compatible protocols still request update")
		}
	}
}
