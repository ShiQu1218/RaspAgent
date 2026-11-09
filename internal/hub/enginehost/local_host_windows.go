//go:build windows

package enginehost

import "github.com/ShiQu1218/RaspAgent/internal/agent/session"

func NewLocalHost() Host {
	return session.NewPipeClient()
}
