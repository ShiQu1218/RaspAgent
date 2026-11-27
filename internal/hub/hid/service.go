package hid

import (
	"context"
	"errors"
	"sync"
	"time"
)

type Options struct {
	Lookup func() ([]Device, error)
	Open   func(string) (Port, error)
	Sleep  func(time.Duration)
}

type Result struct {
	State    string `json:"state"`
	CapsLock *bool  `json:"capsLock,omitempty"`
}

type Service struct {
	options    Options
	mu         sync.Mutex
	enabled    bool
	closed     bool
	textGen    uint64
	cancelText context.CancelFunc

	ioMu sync.Mutex
	port Port
}

func New(o Options) *Service {
	if o.Lookup == nil {
		o.Lookup = lookup
	}
	if o.Open == nil {
		o.Open = openPort
	}
	if o.Sleep == nil {
		o.Sleep = time.Sleep
	}
	return &Service{options: o}
}

func (s *Service) isEnabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.enabled && !s.closed
}

func (s *Service) cancelInFlightText() {
	s.mu.Lock()
	cancel := s.cancelText
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *Service) SetEnabled(enabled bool) {
	s.mu.Lock()
	s.enabled = enabled && !s.closed
	want := s.enabled
	cancel := s.cancelText
	s.mu.Unlock()
	if !want {
		if cancel != nil {
			cancel()
		}
		s.ioMu.Lock()
		defer s.ioMu.Unlock()
		if s.port != nil {
			_ = s.sendReleaseLocked()
			s.closePortLocked()
		}
	}
}

func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	s.enabled = false
	cancel := s.cancelText
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	if s.port != nil {
		_ = s.sendReleaseLocked()
		s.closePortLocked()
	}
}

func (s *Service) closePortLocked() {
	if s.port != nil {
		_ = s.port.Close()
		s.port = nil
	}
}

func (s *Service) exchangeOn(p Port, cmd byte, data []byte) ([]byte, error) {
	_ = p.Flush()
	frame := buildFrame(cmd, data)
	if _, err := p.Write(frame); err != nil {
		return nil, ErrNoResponse
	}
	return readResponse(p, cmd)
}

func (s *Service) exchangeLocked(cmd byte, data []byte) ([]byte, error) {
	if s.port == nil {
		return nil, ErrNoDevice
	}
	reply, err := s.exchangeOn(s.port, cmd, data)
	if err != nil {
		s.closePortLocked()
		return nil, err
	}
	return reply, nil
}

func (s *Service) ensurePortLocked() (Info, error) {
	if s.port != nil {
		raw, err := s.exchangeLocked(cmdGetInfo, nil)
		if err == nil {
			if info, parseErr := parseInfo(raw); parseErr == nil {
				return info, nil
			}
			s.closePortLocked()
		}
	}
	devices, err := s.options.Lookup()
	if err != nil {
		return Info{}, ErrNoDevice
	}
	var allowed []Device
	for _, d := range devices {
		if isAllowedUSBID(d.USBID) {
			allowed = append(allowed, d)
		}
	}
	if len(allowed) == 0 {
		return Info{}, ErrNoDevice
	}
	var matchedPort Port
	var matchedInfo Info
	matches := 0
	for _, d := range allowed {
		p, err := s.options.Open(d.Path)
		if err != nil {
			continue
		}
		raw, err := s.exchangeOn(p, cmdGetInfo, nil)
		if err != nil {
			_ = p.Close()
			continue
		}
		info, err := parseInfo(raw)
		if err != nil {
			_ = p.Close()
			continue
		}
		matches++
		if matches == 1 {
			matchedPort = p
			matchedInfo = info
		} else {
			_ = p.Close()
		}
	}
	if matches == 0 {
		return Info{}, ErrNoResponse
	}
	if matches > 1 {
		_ = matchedPort.Close()
		return Info{}, ErrNoResponse
	}
	s.port = matchedPort
	if matchedInfo.USBConnected {
		_ = s.sendReleaseLocked()
	}
	return matchedInfo, nil
}

func (s *Service) requireReadyLocked() (Info, error) {
	info, err := s.ensurePortLocked()
	if err != nil {
		return Info{}, err
	}
	if !info.USBConnected {
		return info, ErrDisconnected
	}
	return info, nil
}

func (s *Service) sendReleaseLocked() error {
	var zeroKB [8]byte
	zeroRel := encodeRelMouse(0, 0, 0, 0)
	_, err1 := s.exchangeLocked(cmdSendKB, zeroKB[:])
	if s.port == nil {
		return err1
	}
	_, err2 := s.exchangeLocked(cmdSendRelM, zeroRel[:])
	return errors.Join(err1, err2)
}

func (s *Service) Status(ctx context.Context) Result {
	if !s.isEnabled() {
		return Result{State: "disabled"}
	}
	if ctx.Err() != nil {
		return Result{State: "no_response"}
	}
	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	if !s.isEnabled() {
		return Result{State: "disabled"}
	}
	info, err := s.ensurePortLocked()
	if err != nil {
		if errors.Is(err, ErrNoDevice) {
			return Result{State: "no_device"}
		}
		return Result{State: "no_response"}
	}
	if !info.USBConnected {
		return Result{State: "disconnected"}
	}
	caps := info.CapsLock
	return Result{State: "ready", CapsLock: &caps}
}

func (s *Service) Mouse(ctx context.Context, act MouseAction) error {
	if !s.isEnabled() {
		return ErrDisabled
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if act.X < 0 || act.X > 1 || act.Y < 0 || act.Y > 1 {
		return ErrInvalidInput
	}
	switch act.Action {
	case "move", "click", "double_click", "scroll", "click_here", "double_click_here":
	default:
		return ErrInvalidInput
	}
	btn, err := mouseButtonMask(act.Button)
	if err != nil {
		return err
	}
	if act.Action == "scroll" && (act.Wheel < -12 || act.Wheel > 12 || act.Wheel == 0) {
		return ErrInvalidInput
	}

	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	if !s.isEnabled() {
		return ErrDisabled
	}
	if _, err := s.requireReadyLocked(); err != nil {
		return err
	}
	moveAbs := func() error {
		payload := encodeAbsMouse(0, act.X, act.Y, 0)
		_, err := s.exchangeLocked(cmdSendAbsM, payload[:])
		return err
	}
	// Use relative mouse reports (CMD 0x05) for button clicks and wheel after absolute positioning (CMD 0x04),
	// because Windows mouhid / CH9329 firmware 0x38 reliably delivers buttons and wheel on the relative collection.
	sendRel := func(b byte, wheel int) error {
		payload := encodeRelMouse(b, 0, 0, wheel)
		_, err := s.exchangeLocked(cmdSendRelM, payload[:])
		return err
	}
	switch act.Action {
	case "move":
		return moveAbs()
	case "scroll":
		if err := moveAbs(); err != nil {
			return err
		}
		s.options.Sleep(20 * time.Millisecond)
		return sendRel(0, act.Wheel)
	case "click_here":
		if err := sendRel(btn, 0); err != nil {
			return err
		}
		s.options.Sleep(50 * time.Millisecond)
		return sendRel(0, 0)
	case "double_click_here":
		for i := 0; i < 2; i++ {
			if err := sendRel(btn, 0); err != nil {
				return err
			}
			s.options.Sleep(50 * time.Millisecond)
			if err := sendRel(0, 0); err != nil {
				return err
			}
			if i == 0 {
				s.options.Sleep(60 * time.Millisecond)
			}
		}
		return nil
	case "click":
		if err := moveAbs(); err != nil {
			return err
		}
		s.options.Sleep(25 * time.Millisecond)
		if err := sendRel(btn, 0); err != nil {
			return err
		}
		s.options.Sleep(50 * time.Millisecond)
		return sendRel(0, 0)
	case "double_click":
		if err := moveAbs(); err != nil {
			return err
		}
		for i := 0; i < 2; i++ {
			s.options.Sleep(25 * time.Millisecond)
			if err := sendRel(btn, 0); err != nil {
				return err
			}
			s.options.Sleep(50 * time.Millisecond)
			if err := sendRel(0, 0); err != nil {
				return err
			}
			if i == 0 {
				s.options.Sleep(60 * time.Millisecond)
			}
		}
		return nil
	}
	return ErrInvalidInput
}

func (s *Service) Key(ctx context.Context, steps []KeyStep) error {
	if !s.isEnabled() {
		return ErrDisabled
	}
	if len(steps) == 0 || len(steps) > maxKeySteps {
		return ErrInvalidInput
	}
	reports := make([][8]byte, len(steps))
	for i, step := range steps {
		report, err := encodeKeyReport(step.Key, step.Modifiers)
		if err != nil {
			return err
		}
		reports[i] = report
	}

	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	if !s.isEnabled() {
		return ErrDisabled
	}
	if _, err := s.requireReadyLocked(); err != nil {
		return err
	}
	var zero [8]byte
	for i, report := range reports {
		if ctx.Err() != nil {
			_ = s.sendReleaseLocked()
			return ctx.Err()
		}
		if _, err := s.exchangeLocked(cmdSendKB, report[:]); err != nil {
			return err
		}
		s.options.Sleep(25 * time.Millisecond)
		if _, err := s.exchangeLocked(cmdSendKB, zero[:]); err != nil {
			return err
		}
		if i+1 < len(reports) {
			s.options.Sleep(25 * time.Millisecond)
		}
	}
	return nil
}

func (s *Service) TypeText(ctx context.Context, text string) error {
	if !s.isEnabled() {
		return ErrDisabled
	}
	runes := []rune(text)
	if len(runes) == 0 || len(runes) > maxTextLen {
		return ErrInvalidInput
	}
	for _, r := range runes {
		if _, err := encodeCharReport(r, false); err != nil {
			return ErrInvalidInput
		}
	}

	textCtx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	s.textGen++
	gen := s.textGen
	if s.cancelText != nil {
		s.cancelText()
	}
	s.cancelText = cancel
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		if s.textGen == gen {
			s.cancelText = nil
		}
		s.mu.Unlock()
	}()

	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	if !s.isEnabled() {
		return ErrDisabled
	}
	info, err := s.requireReadyLocked()
	if err != nil {
		return err
	}
	var zero [8]byte
	for i, r := range runes {
		if textCtx.Err() != nil {
			_ = s.sendReleaseLocked()
			return textCtx.Err()
		}
		report, err := encodeCharReport(r, info.CapsLock)
		if err != nil {
			return err
		}
		if _, err := s.exchangeLocked(cmdSendKB, report[:]); err != nil {
			return err
		}
		s.options.Sleep(20 * time.Millisecond)
		if _, err := s.exchangeLocked(cmdSendKB, zero[:]); err != nil {
			return err
		}
		if i+1 < len(runes) {
			s.options.Sleep(20 * time.Millisecond)
		}
	}
	return nil
}

func (s *Service) ReleaseAll(ctx context.Context) error {
	if !s.isEnabled() {
		return ErrDisabled
	}
	s.cancelInFlightText()
	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	if !s.isEnabled() {
		return ErrDisabled
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if _, err := s.requireReadyLocked(); err != nil {
		return err
	}
	return s.sendReleaseLocked()
}
