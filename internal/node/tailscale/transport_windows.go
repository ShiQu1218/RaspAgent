//go:build windows

package tailscale

import (
	"context"
	"net"
	"net/http"

	"github.com/Microsoft/go-winio"
)

const defaultPipe = `\\.\pipe\ProtectedPrefix\Administrators\Tailscale\tailscaled`

func defaultTransport(socket string) http.RoundTripper {
	if socket == "" {
		socket = defaultPipe
	}
	return &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return winio.DialPipeContext(ctx, socket)
		},
	}
}
