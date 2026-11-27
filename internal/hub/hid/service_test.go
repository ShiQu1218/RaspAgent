package hid

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"
)

type fakePort struct {
	mu       sync.Mutex
	written  [][]byte
	replyFn  func(cmd byte, data []byte) ([]byte, error)
	readBuf  bytes.Buffer
	closed   bool
	writeErr error
}

func (p *fakePort) Flush() error { return nil }
func (p *fakePort) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	return nil
}

func (p *fakePort) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.writeErr != nil {
		return 0, p.writeErr
	}
	cp := append([]byte(nil), b...)
	p.written = append(p.written, cp)
	if len(b) >= 6 && b[0] == frameHead0 && b[1] == frameHead1 && p.replyFn != nil {
		cmd := b[3]
		dataLen := int(b[4])
		var data []byte
		if 5+dataLen <= len(b) {
			data = b[5 : 5+dataLen]
		}
		reply, err := p.replyFn(cmd, data)
		if err == nil && len(reply) > 0 {
			p.readBuf.Write(reply)
		}
	}
	return len(b), nil
}

func (p *fakePort) Read(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.readBuf.Len() == 0 {
		return 0, io.EOF
	}
	return p.readBuf.Read(b)
}

func okReply(usbConnected, capsLock bool) func(byte, []byte) ([]byte, error) {
	return func(cmd byte, _ []byte) ([]byte, error) {
		if cmd == cmdGetInfo {
			var usb, led byte
			if usbConnected {
				usb = 1
			}
			if capsLock {
				led = 0x02
			}
			return buildFrame(cmdGetInfo|0x80, []byte{0x31, usb, led, 0, 0, 0, 0, 0}), nil
		}
		return buildFrame(cmd|0x80, []byte{0x00}), nil
	}
}

func TestServiceDisabledNeverOpensPort(t *testing.T) {
	opened := false
	svc := New(Options{
		Lookup: func() ([]Device, error) {
			opened = true
			return []Device{{Path: "/dev/ttyUSB0", USBID: "1a86:7523"}}, nil
		},
		Open:  func(string) (Port, error) { opened = true; return &fakePort{}, nil },
		Sleep: func(time.Duration) {},
	})
	if got := svc.Status(context.Background()); got.State != "disabled" {
		t.Fatalf("got state %q, want disabled", got.State)
	}
	if err := svc.Key(context.Background(), []KeyStep{{Key: "Enter"}}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("got err %v, want ErrDisabled", err)
	}
	if opened {
		t.Fatal("disabled service must never touch hardware")
	}
}

func TestServiceStatusStates(t *testing.T) {
	t.Run("no_device", func(t *testing.T) {
		svc := New(Options{
			Lookup: func() ([]Device, error) { return nil, ErrNoDevice },
			Sleep:  func(time.Duration) {},
		})
		svc.SetEnabled(true)
		if got := svc.Status(context.Background()); got.State != "no_device" {
			t.Fatalf("got %+v", got)
		}
	})

	t.Run("no_response", func(t *testing.T) {
		svc := New(Options{
			Lookup: func() ([]Device, error) { return []Device{{Path: "/dev/ttyUSB0", USBID: "1a86:7523"}}, nil },
			Open:   func(string) (Port, error) { return &fakePort{}, nil },
			Sleep:  func(time.Duration) {},
		})
		svc.SetEnabled(true)
		if got := svc.Status(context.Background()); got.State != "no_response" {
			t.Fatalf("got %+v", got)
		}
	})

	t.Run("disconnected", func(t *testing.T) {
		svc := New(Options{
			Lookup: func() ([]Device, error) { return []Device{{Path: "/dev/ttyUSB0", USBID: "1a86:7523"}}, nil },
			Open:   func(string) (Port, error) { return &fakePort{replyFn: okReply(false, false)}, nil },
			Sleep:  func(time.Duration) {},
		})
		svc.SetEnabled(true)
		if got := svc.Status(context.Background()); got.State != "disconnected" {
			t.Fatalf("got %+v", got)
		}
	})

	t.Run("ready_with_caps", func(t *testing.T) {
		svc := New(Options{
			Lookup: func() ([]Device, error) { return []Device{{Path: "/dev/ttyUSB0", USBID: "1a86:7523"}}, nil },
			Open:   func(string) (Port, error) { return &fakePort{replyFn: okReply(true, true)}, nil },
			Sleep:  func(time.Duration) {},
		})
		svc.SetEnabled(true)
		got := svc.Status(context.Background())
		if got.State != "ready" || got.CapsLock == nil || !*got.CapsLock {
			t.Fatalf("got %+v", got)
		}
	})
}

func TestServiceDiscoveryAllowlistAndConflict(t *testing.T) {
	t.Run("skips_unknown_vid_pid", func(t *testing.T) {
		var opened []string
		svc := New(Options{
			Lookup: func() ([]Device, error) {
				return []Device{
					{Path: "/dev/ttyUSB0", USBID: "0403:6001"},
					{Path: "/dev/ttyUSB1", USBID: "1a86:7523"},
				}, nil
			},
			Open: func(path string) (Port, error) {
				opened = append(opened, path)
				return &fakePort{replyFn: okReply(true, false)}, nil
			},
			Sleep: func(time.Duration) {},
		})
		svc.SetEnabled(true)
		if got := svc.Status(context.Background()); got.State != "ready" {
			t.Fatalf("got %+v", got)
		}
		if len(opened) != 1 || opened[0] != "/dev/ttyUSB1" {
			t.Fatalf("opened %v, want only /dev/ttyUSB1", opened)
		}
	})

	t.Run("multiple_ch9329_devices_error", func(t *testing.T) {
		svc := New(Options{
			Lookup: func() ([]Device, error) {
				return []Device{
					{Path: "/dev/ttyUSB0", USBID: "1a86:7523"},
					{Path: "/dev/ttyUSB1", USBID: "10c4:ea60"},
				}, nil
			},
			Open:  func(string) (Port, error) { return &fakePort{replyFn: okReply(true, false)}, nil },
			Sleep: func(time.Duration) {},
		})
		svc.SetEnabled(true)
		if got := svc.Status(context.Background()); got.State != "no_response" {
			t.Fatalf("expected conflict to refuse selection (no_response), got %+v", got)
		}
	})
}

func TestServiceMouseClickSendsMoveDownUp(t *testing.T) {
	port := &fakePort{replyFn: okReply(true, false)}
	svc := New(Options{
		Lookup: func() ([]Device, error) { return []Device{{Path: "/dev/ttyUSB0", USBID: "1a86:7523"}}, nil },
		Open:   func(string) (Port, error) { return port, nil },
		Sleep:  func(time.Duration) {},
	})
	svc.SetEnabled(true)
	_ = svc.Status(context.Background())
	port.mu.Lock()
	port.written = nil
	port.mu.Unlock()
	if err := svc.Mouse(context.Background(), MouseAction{Action: "click", Button: "left", X: 0.5, Y: 0.5}); err != nil {
		t.Fatalf("mouse click failed: %v", err)
	}
	var absFrames, relFrames [][]byte
	for _, f := range port.written {
		if f[3] == cmdSendAbsM {
			absFrames = append(absFrames, f)
		}
		if f[3] == cmdSendRelM {
			relFrames = append(relFrames, f)
		}
	}
	// Expect absolute move (btn=0), then relative button down (btn=1) and up (btn=0).
	if len(absFrames) != 1 || absFrames[0][6] != 0 || len(relFrames) != 2 || relFrames[0][6] != mouseLeft || relFrames[1][6] != 0 {
		t.Fatalf("unexpected mouse frames: abs=%x rel=%x", absFrames, relFrames)
	}
}

func TestServiceKeyStepsValidation(t *testing.T) {
	port := &fakePort{replyFn: okReply(true, false)}
	svc := New(Options{
		Lookup: func() ([]Device, error) { return []Device{{Path: "/dev/ttyUSB0", USBID: "1a86:7523"}}, nil },
		Open:   func(string) (Port, error) { return port, nil },
		Sleep:  func(time.Duration) {},
	})
	svc.SetEnabled(true)
	if err := svc.Key(context.Background(), nil); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for empty steps, got %v", err)
	}
	tooMany := make([]KeyStep, maxKeySteps+1)
	for i := range tooMany {
		tooMany[i] = KeyStep{Key: "Down"}
	}
	if err := svc.Key(context.Background(), tooMany); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for >32 steps, got %v", err)
	}
}

func TestServiceTypeTextCompensatesCapsLock(t *testing.T) {
	port := &fakePort{replyFn: okReply(true, true)}
	svc := New(Options{
		Lookup: func() ([]Device, error) { return []Device{{Path: "/dev/ttyUSB0", USBID: "1a86:7523"}}, nil },
		Open:   func(string) (Port, error) { return port, nil },
		Sleep:  func(time.Duration) {},
	})
	svc.SetEnabled(true)
	if err := svc.TypeText(context.Background(), "aA"); err != nil {
		t.Fatalf("TypeText failed: %v", err)
	}
	var presses [][]byte
	for _, f := range port.written {
		if f[3] == cmdSendKB && f[7] != 0 {
			presses = append(presses, f)
		}
	}
	// With Caps Lock on: 'a' needs Shift (0x02), 'A' needs no Shift (0x00).
	if len(presses) != 2 || presses[0][5] != modShift || presses[1][5] != 0 {
		t.Fatalf("unexpected key presses with CapsLock=true: %x", presses)
	}
}

func TestServiceReleasePreemptsTypeText(t *testing.T) {
	port := &fakePort{replyFn: okReply(true, false)}
	started := make(chan struct{})
	svc := New(Options{
		Lookup: func() ([]Device, error) { return []Device{{Path: "/dev/ttyUSB0", USBID: "1a86:7523"}}, nil },
		Open:   func(string) (Port, error) { return port, nil },
		Sleep: func(d time.Duration) {
			select {
			case started <- struct{}{}:
			default:
			}
			time.Sleep(10 * time.Millisecond)
		},
	})
	svc.SetEnabled(true)
	done := make(chan error, 1)
	go func() {
		done <- svc.TypeText(context.Background(), "abcdefghijklmnopqrstuvwxyz")
	}()
	<-started
	if err := svc.ReleaseAll(context.Background()); err != nil {
		t.Fatalf("ReleaseAll failed: %v", err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected TypeText to be canceled by ReleaseAll")
		}
	case <-time.After(time.Second):
		t.Fatal("TypeText was not preempted promptly by ReleaseAll")
	}
}

func TestServiceIOErrorClosesAndReopens(t *testing.T) {
	first := &fakePort{replyFn: okReply(true, false)}
	second := &fakePort{replyFn: okReply(true, false)}
	opens := 0
	svc := New(Options{
		Lookup: func() ([]Device, error) { return []Device{{Path: "/dev/ttyUSB0", USBID: "1a86:7523"}}, nil },
		Open: func(string) (Port, error) {
			opens++
			if opens == 1 {
				return first, nil
			}
			return second, nil
		},
		Sleep: func(time.Duration) {},
	})
	svc.SetEnabled(true)
	if got := svc.Status(context.Background()); got.State != "ready" {
		t.Fatalf("first status: %+v", got)
	}
	first.mu.Lock()
	first.replyFn = func(cmd byte, _ []byte) ([]byte, error) {
		if cmd == cmdGetInfo {
			return okReply(true, false)(cmd, nil)
		}
		return nil, errors.New("usb unplugged")
	}
	first.mu.Unlock()
	if err := svc.Key(context.Background(), []KeyStep{{Key: "Enter"}}); err == nil {
		t.Fatal("expected error after unplug")
	}
	if !first.closed {
		t.Fatal("expected first port to be closed on I/O error")
	}
	if err := svc.Key(context.Background(), []KeyStep{{Key: "Enter"}}); err != nil {
		t.Fatalf("expected reopen on next op to succeed, got %v", err)
	}
	if opens != 2 {
		t.Fatalf("expected 2 opens, got %d", opens)
	}
	// Reopening a fresh port must send a full key+mouse release first (I3).
	var sawKBZero, sawMouseZero bool
	for _, f := range second.written {
		if f[3] == cmdSendKB && len(f) >= 13 && f[5] == 0 && f[7] == 0 {
			sawKBZero = true
		}
		if f[3] == cmdSendRelM && len(f) >= 10 && f[6] == 0 {
			sawMouseZero = true
		}
	}
	if !sawKBZero || !sawMouseZero {
		t.Fatalf("expected release frames on port reopen, got %x", second.written)
	}
	svc.SetEnabled(false)
	if !second.closed {
		t.Fatal("expected port closed on disable")
	}
}

func TestServiceReleasePreemptsSecondTypeText(t *testing.T) {
	port := &fakePort{replyFn: okReply(true, false)}
	tick := make(chan struct{}, 64)
	svc := New(Options{
		Lookup: func() ([]Device, error) { return []Device{{Path: "/dev/ttyUSB0", USBID: "1a86:7523"}}, nil },
		Open:   func(string) (Port, error) { return port, nil },
		Sleep: func(time.Duration) {
			select {
			case tick <- struct{}{}:
			default:
			}
			time.Sleep(8 * time.Millisecond)
		},
	})
	svc.SetEnabled(true)
	doneA := make(chan error, 1)
	doneB := make(chan error, 1)
	go func() { doneA <- svc.TypeText(context.Background(), "aaaaaaaaaaaaaaaaaaaaaaaaaa") }()
	<-tick
	go func() { doneB <- svc.TypeText(context.Background(), "bbbbbbbbbbbbbbbbbbbbbbbbbb") }()
	if err := <-doneA; err == nil {
		t.Fatal("expected first TypeText to be canceled by second")
	}
	<-tick
	if err := svc.ReleaseAll(context.Background()); err != nil {
		t.Fatalf("ReleaseAll failed: %v", err)
	}
	select {
	case err := <-doneB:
		if err == nil {
			t.Fatal("expected second TypeText to be canceled by ReleaseAll")
		}
	case <-time.After(time.Second):
		t.Fatal("second TypeText was not preempted by ReleaseAll")
	}
}
