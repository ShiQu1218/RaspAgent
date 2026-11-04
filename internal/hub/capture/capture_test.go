package capture

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func TestSplit(t *testing.T) {
	data := []byte{0, 255, 216, 1, 255, 217, 255, 216, 2, 255, 217}
	var frames [][]byte
	if err := split(&smallReader{data: data}, 10, func(b []byte) { frames = append(frames, b) }); err != io.EOF || len(frames) != 2 {
		t.Fatalf("frames=%v err=%v", frames, err)
	}
	if err := split(bytes.NewReader([]byte{255, 216, 1, 2, 3, 4}), 4, func([]byte) {}); err == nil || err == io.EOF {
		t.Fatal("oversize accepted")
	}
}

type smallReader struct{ data []byte }

func (r *smallReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	p[0] = r.data[0]
	r.data = r.data[1:]
	return 1, nil
}
func synthetic(t *testing.T) []byte {
	t.Helper()
	im := image.NewGray(image.Rect(0, 0, 192, 108))
	for i := range im.Pix {
		im.Pix[i] = color.Gray{Y: 255}.Y
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, im, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func TestDetection(t *testing.T) {
	var black bytes.Buffer
	if err := jpeg.Encode(&black, image.NewGray(image.Rect(0, 0, 192, 108)), nil); err != nil {
		t.Fatal(err)
	}
	ref, err := os.ReadFile("testdata/nosignal-gc553.png")
	if err != nil {
		t.Fatal(err)
	}
	im, _, err := image.Decode(bytes.NewReader(ref))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	jpeg.Encode(&b, im, nil)
	for _, tc := range []struct {
		data      []byte
		id, state string
	}{{b.Bytes(), "07ca:0553", "no_signal"}, {synthetic(t), "07ca:0553", "signal"}, {black.Bytes(), "07ca:0553", "signal"}, {synthetic(t), "other", "unverified"}} {
		state, _, _, err := detect(tc.data, tc.id)
		if err != nil || state != tc.state {
			t.Fatalf("%s: %s %v", tc.state, state, err)
		}
	}
}
func TestLifecycle(t *testing.T) {
	var starts, stops atomic.Int32
	var writer *io.PipeWriter
	s := New(Options{Lookup: func() (Device, error) { return Device{Path: "fake", USBID: "other"}, nil }, Start: func(string) (Process, error) {
		starts.Add(1)
		r, w := io.Pipe()
		writer = w
		go func() { w.Write(synthetic(t)) }()
		return Process{Reader: r, Stop: func() { stops.Add(1); w.Close() }, Wait: func() error { return nil }}, nil
	}, Idle: 20 * time.Millisecond, Timeout: time.Second})
	defer s.Close()
	if _, err := s.Frame(context.Background()); err == nil || starts.Load() != 0 {
		t.Fatal("disabled started")
	}
	s.SetEnabled(true)
	if _, err := s.Frame(context.Background()); err != nil {
		t.Fatal(err)
	}
	writer.Close()
	time.Sleep(10 * time.Millisecond)
	if _, err := s.Frame(context.Background()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond)
	if starts.Load() != 2 || stops.Load() != 2 {
		t.Fatalf("starts=%d stops=%d", starts.Load(), stops.Load())
	}
	if _, err := s.Frame(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.SetEnabled(false)
	if stops.Load() != 3 {
		t.Fatalf("disable stops=%d", stops.Load())
	}
}

func TestFrameAtStreamEnd(t *testing.T) {
	data := synthetic(t)
	s := New(Options{Lookup: func() (Device, error) { return Device{Path: "synthetic"}, nil }, Start: func(string) (Process, error) {
		return Process{Reader: io.NopCloser(bytes.NewReader(data)), Stop: func() {}, Wait: func() error { return nil }}, nil
	}})
	defer s.Close()
	s.SetEnabled(true)
	if frame, err := s.Frame(context.Background()); err != nil || !bytes.Equal(frame.JPEG, data) {
		t.Fatalf("last frame lost: %v", err)
	}
}
func TestDisableWakesPendingFrame(t *testing.T) {
	started := make(chan struct{})
	var stops, waits atomic.Int32
	s := New(Options{Lookup: func() (Device, error) { return Device{Path: "synthetic"}, nil }, Start: func(string) (Process, error) {
		r, w := io.Pipe()
		close(started)
		return Process{Reader: r, Stop: func() { stops.Add(1); w.Close() }, Wait: func() error { waits.Add(1); return nil }}, nil
	}, Timeout: time.Second})
	defer s.Close()
	s.SetEnabled(true)
	result := make(chan Result, 1)
	go func() { r, _ := s.Frame(context.Background()); result <- r }()
	<-started
	s.SetEnabled(false)
	select {
	case r := <-result:
		if r.State != "disabled" {
			t.Fatal(r.State)
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("disable did not wake reader")
	}
	if stops.Load() != 1 || waits.Load() != 1 {
		t.Fatalf("stops=%d waits=%d", stops.Load(), waits.Load())
	}
}
func TestStreamFailureStates(t *testing.T) {
	for _, startFails := range []bool{false, true} {
		t.Run(map[bool]string{false: "timeout", true: "start"}[startFails], func(t *testing.T) {
			var stops atomic.Int32
			s := New(Options{Lookup: func() (Device, error) { return Device{Path: "synthetic"}, nil }, Start: func(string) (Process, error) {
				if startFails {
					return Process{}, io.ErrUnexpectedEOF
				}
				r, w := io.Pipe()
				return Process{Reader: r, Stop: func() { stops.Add(1); w.Close() }, Wait: func() error { return nil }}, nil
			}, Timeout: 10 * time.Millisecond})
			defer s.Close()
			s.SetEnabled(true)
			if state := s.Status(context.Background()).State; state != "stream_failed" {
				t.Fatal(state)
			}
			s.Close()
			if !startFails && stops.Load() != 1 {
				t.Fatalf("leaked process: %d", stops.Load())
			}
		})
	}
}

func TestHungStreamRestarts(t *testing.T) {
	for name, firstFrame := range map[string]bool{"stale frame": true, "no frame": false} {
		t.Run(name, func(t *testing.T) {
			var starts atomic.Int32
			s := New(Options{Lookup: func() (Device, error) { return Device{Path: "synthetic"}, nil }, Start: func(string) (Process, error) {
				n := starts.Add(1)
				r, w := io.Pipe()
				if firstFrame || n > 1 {
					go func() { w.Write(synthetic(t)) }()
				}
				return Process{Reader: r, Stop: func() { w.Close() }, Wait: func() error { return nil }}, nil
			}, Idle: time.Minute, Timeout: 50 * time.Millisecond})
			defer s.Close()
			s.SetEnabled(true)
			if _, err := s.Frame(context.Background()); firstFrame != (err == nil) {
				t.Fatalf("first frame err=%v", err)
			}
			time.Sleep(80 * time.Millisecond)
			if _, err := s.Frame(context.Background()); err != nil || starts.Load() != 2 {
				t.Fatalf("starts=%d err=%v", starts.Load(), err)
			}
		})
	}
}
