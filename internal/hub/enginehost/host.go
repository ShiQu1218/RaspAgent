package enginehost

import (
	"context"
	"net/http"
	"time"

	"github.com/ShiQu1218/raspberry-agent/internal/agent/session"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/engines"
)

type Status = session.Status
type CommandResult = session.CommandResult

var ErrNoUserSession = session.ErrNoUserSession

type Host interface {
	Start(ctx context.Context, e engines.Definition) error
	Stop(ctx context.Context, id string) error
	Status(ctx context.Context, id string) (Status, error)
	Logs(ctx context.Context, id string) ([]string, error)
	Proxy(id string) http.Handler
	RunCommand(ctx context.Context, cmd string, timeout time.Duration) (CommandResult, error)
}
