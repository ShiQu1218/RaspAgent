package power

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agentproto"
	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

type State string

const (
	Unpaired        State = "unpaired"
	Offline         State = "offline"
	Waking          State = "waking"
	WakeTimeout     State = "wake-timeout"
	OnlineNoSession State = "online-no-session"
	OnlineReady     State = "online-ready"
	ShuttingDown    State = "shutting-down"
	Incompatible    State = "incompatible"
)

var (
	ErrUnpaired     = errors.New("PC is not paired")
	ErrOffline      = errors.New("Agent is unreachable; forced shutdown is unavailable")
	ErrIncompatible = errors.New("Hub and Agent protocol versions differ")
	ErrTransition   = errors.New("PC power transition is in progress")
)

// transitionTimeout also ends a shutdown that Windows refused while the Agent keeps responding.
const transitionTimeout = 3 * time.Minute

type Agent interface {
	Health(context.Context) (agentproto.Health, error)
	Shutdown(context.Context) error
	Reboot(context.Context) error
}

type requestKey struct{}

// WithRequest carries the authenticated actor and explicit confirmation to the runner.
func WithRequest(ctx context.Context, request ops.Request) context.Context {
	return context.WithValue(ctx, requestKey{}, request)
}

type Manager struct {
	childrenMu  sync.Mutex
	children    map[int64]*Manager
	newChild    func(int64) *Manager
	opMu        sync.Mutex
	mu          sync.Mutex
	runner      *ops.Runner
	source      func(context.Context) (Agent, string, error)
	send        func(context.Context, string) error
	now         func() time.Time
	status      api.PcStatus
	failures    int
	rebooting   bool
	subscribers map[<-chan State]chan State
	stopped     bool
	cancel      context.CancelFunc
	done        chan struct{}
}

func newManager(runner *ops.Runner, source func(context.Context) (Agent, string, error), send func(context.Context, string) error, now func() time.Time) *Manager {
	return &Manager{runner: runner, source: source, send: send, now: now,
		status: api.PcStatus{State: api.Offline, Since: now()}, subscribers: make(map[<-chan State]chan State)}
}

func New(ctx context.Context, s *store.Store, runner *ops.Runner, lanInterface string) *Manager {
	return newComputer(ctx, s, runner, lanInterface, 1)
}

func newComputer(ctx context.Context, s *store.Store, runner *ops.Runner, lanInterface string, id int64) *Manager {
	ctx, cancel := context.WithCancel(ctx)
	m := newManager(runner, pairedAgent(s, id),
		func(ctx context.Context, mac string) error { return sendMagicPacket(ctx, lanInterface, mac) }, time.Now)
	m.children = make(map[int64]*Manager)
	m.newChild = func(id int64) *Manager { return newComputer(ctx, s, runner, lanInterface, id) }
	m.status.State = api.Unpaired
	var paired int
	if s != nil && s.DB.QueryRowContext(ctx, "SELECT 1 FROM agent_pairing WHERE id=?", id).Scan(&paired) == nil {
		m.status.State = api.Offline
	}
	m.cancel, m.done = cancel, make(chan struct{})
	go func() {
		defer close(m.done)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		m.run(ctx, ticker.C)
	}()
	return m
}

func (m *Manager) ForComputer(id int64) *Manager {
	if id == 1 {
		return m
	}
	m.childrenMu.Lock()
	defer m.childrenMu.Unlock()
	if m.children[id] == nil {
		m.children[id] = m.newChild(id)
	}
	return m.children[id]
}

func (m *Manager) Close() {
	m.childrenMu.Lock()
	defer m.childrenMu.Unlock()
	for _, child := range m.children {
		child.Close()
	}
	m.cancel()
	<-m.done
}

func (m *Manager) run(ctx context.Context, ticks <-chan time.Time) {
	defer func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.stopped = true
		for key, ch := range m.subscribers {
			close(ch)
			delete(m.subscribers, key)
		}
	}()
	if ctx.Err() != nil {
		return
	}
	m.poll(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks:
			m.poll(ctx)
		}
	}
}

func (m *Manager) Current() State { return State(m.Status().State) }

func (m *Manager) Status() api.PcStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

func (m *Manager) Subscribe() <-chan State {
	m.mu.Lock()
	defer m.mu.Unlock()
	ch := make(chan State, 1)
	if m.stopped {
		close(ch)
		return ch
	}
	ch <- State(m.status.State)
	m.subscribers[ch] = ch
	return ch
}

func (m *Manager) Unsubscribe(ch <-chan State) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if subscriber, ok := m.subscribers[ch]; ok {
		delete(m.subscribers, ch)
		close(subscriber)
	}
}

func (m *Manager) setState(state State, health *agentproto.Health) {
	m.mu.Lock()
	defer m.mu.Unlock()
	old := m.status
	if State(old.State) != state {
		m.status.State, m.status.Since = api.PcState(state), m.now()
	}
	if health != nil {
		version := health.AgentVersion
		m.status.AgentVersion = &version
	}
	m.status.UpdateTarget = nil
	if state == Incompatible && health != nil {
		target := api.PcStatusUpdateTarget("agent")
		if health.Protocol > agentproto.ProtocolVersion {
			target = "hub"
		}
		m.status.UpdateTarget = &target
	}
	if old.State == m.status.State && equalString(old.AgentVersion, m.status.AgentVersion) && equalString(old.UpdateTarget, m.status.UpdateTarget) {
		return
	}
	for _, ch := range m.subscribers {
		select {
		case <-ch:
		default:
		}
		ch <- state
	}
}

func equalString[T ~string](a, b *T) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func (m *Manager) poll(ctx context.Context) {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	a, _, err := m.source(ctx)
	if errors.Is(err, ErrUnpaired) {
		m.failures = 0
		m.setState(Unpaired, nil)
		return
	}
	if err != nil {
		log.Printf("Load power configuration: %v", err)
	} else if m.Current() == Unpaired {
		m.setState(Offline, nil)
	}
	if m.Current() == Waking && !m.now().Before(m.Status().Since.Add(3*time.Minute)) {
		m.setState(WakeTimeout, nil)
	}
	var health agentproto.Health
	if err == nil {
		health, err = a.Health(ctx)
	}
	if ctx.Err() != nil && errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	state := m.Current()
	if err != nil {
		m.failures++
		if state == Waking {
			if !m.now().Before(m.Status().Since.Add(3 * time.Minute)) {
				m.setState(WakeTimeout, nil)
			}
		} else if m.failures >= 3 && state != WakeTimeout {
			m.setState(Offline, nil)
		}
		return
	}
	hadFailure := m.failures > 0
	m.failures = 0
	if health.Protocol != agentproto.ProtocolVersion {
		m.setState(Incompatible, &health)
		return
	}
	if state == ShuttingDown && !(m.rebooting && hadFailure) && m.now().Before(m.Status().Since.Add(transitionTimeout)) {
		return
	}
	m.rebooting = false
	state = OnlineNoSession
	if health.HasUserSession {
		state = OnlineReady
	}
	m.setState(state, &health)
}

func (m *Manager) Wake(ctx context.Context) error { return m.command(ctx, "wake", ops.Control) }
func (m *Manager) Shutdown(ctx context.Context) error {
	return m.command(ctx, "shutdown", ops.HighRisk)
}
func (m *Manager) Reboot(ctx context.Context) error { return m.command(ctx, "reboot", ops.HighRisk) }

func (m *Manager) command(ctx context.Context, op string, class ops.Class) error {
	request, _ := ctx.Value(requestKey{}).(ops.Request)
	request.Op, request.Class, request.Target, request.Params = "pc_"+op, class, "pc", nil
	if m.runner == nil {
		return ops.ErrDenied
	}
	_, err := m.runner.Run(ctx, request, func(ctx context.Context) (any, error) {
		m.opMu.Lock()
		defer m.opMu.Unlock()
		a, mac, err := m.source(ctx)
		if err != nil {
			return nil, err
		}
		state := m.Current()
		if state == Incompatible {
			return nil, ErrIncompatible
		}
		if op == "wake" {
			switch state {
			case Waking, OnlineNoSession, OnlineReady:
				return nil, nil
			case ShuttingDown:
				return nil, ErrTransition
			}
			if err := m.send(ctx, mac); err != nil {
				return nil, err
			}
			m.failures = 0
			m.setState(Waking, nil)
			return nil, nil
		}
		if state == ShuttingDown {
			if (op == "reboot") != m.rebooting {
				return nil, ErrTransition
			}
			return nil, nil
		}
		if state != OnlineNoSession && state != OnlineReady {
			return nil, ErrOffline
		}
		health, err := a.Health(ctx)
		if err != nil {
			return nil, errors.Join(ErrOffline, err)
		}
		if health.Protocol != agentproto.ProtocolVersion {
			m.setState(Incompatible, &health)
			return nil, ErrIncompatible
		}
		if op == "shutdown" {
			err = a.Shutdown(ctx)
		} else {
			err = a.Reboot(ctx)
		}
		if err != nil {
			return nil, err
		}
		m.failures = 0
		m.rebooting = op == "reboot"
		m.setState(ShuttingDown, &health)
		return nil, nil
	})
	return err
}
