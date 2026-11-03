//go:build !windows

package session

import (
	"context"
	"net"
	"net/http"
)

func pipeTransport() http.RoundTripper {
	return &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { return nil, ErrNoUserSession }}
}
func RunHelper(context.Context) error     { return ErrNoUserSession }
func Supervise(ctx context.Context) error { <-ctx.Done(); return nil }
