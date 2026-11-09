//go:build !windows

package tailscale

import (
	"context"
	"net"
	"net/http"
)

const defaultSocket = "/var/run/tailscale/tailscaled.sock"

func defaultTransport(socket string) http.RoundTripper {
	if socket == "" {
		socket = defaultSocket
	}
	var d net.Dialer
	return &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return d.DialContext(ctx, "unix", socket)
		},
	}
}
