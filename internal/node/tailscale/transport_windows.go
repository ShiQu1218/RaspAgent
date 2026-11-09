//go:build windows

package tailscale

import (
	"context"
	"net"
	"net/http"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

const defaultPipe = `\\.\pipe\ProtectedPrefix\Administrators\Tailscale\tailscaled`

func defaultTransport(socket string) http.RoundTripper {
	if socket == "" {
		socket = defaultPipe
	}
	return &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			// tailscaled identifies the caller from its token; the default anonymous level gets 401.
			return winio.DialPipeAccessImpLevel(ctx, socket, windows.GENERIC_READ|windows.GENERIC_WRITE, winio.PipeImpLevelIdentification)
		},
	}
}
