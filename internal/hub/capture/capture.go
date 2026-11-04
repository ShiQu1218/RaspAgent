package capture

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Device struct{ Path, USBID string }
type Process struct {
	Reader io.ReadCloser
	Stop   func()
	Wait   func() error
}
type Options struct {
	Lookup        func() (Device, error)
	Start         func(string) (Process, error)
	Idle, Timeout time.Duration
}
type Result struct {
	State  string `json:"state"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
	JPEG   []byte `json:"-"`
}
type Service struct {
	mu              sync.Mutex
	options         Options
	enabled, closed bool
	run             *running
	changed         chan struct{}
	timer           *time.Timer
	lastCall        time.Time
}
type running struct {
	process Process
	done    chan struct{}
	mu      sync.Mutex
	frame   Result
	at      time.Time
	changed chan struct{}
	once    sync.Once
}

func New(o Options) *Service {
	if o.Lookup == nil {
		o.Lookup = lookup
	}
	if o.Start == nil {
		o.Start = start
	}
	if o.Idle == 0 {
		o.Idle = 15 * time.Second
	}
	if o.Timeout == 0 {
		o.Timeout = 5 * time.Second
	}
	return &Service{options: o, changed: make(chan struct{})}
}
func (s *Service) notify() { close(s.changed); s.changed = make(chan struct{}) }
func (s *Service) stop() {
	if s.timer != nil {
		s.timer.Stop()
	}
	if s.run != nil {
		r := s.run
		s.run = nil
		r.once.Do(r.process.Stop)
		r.process.Reader.Close()
		<-r.done
	}
	s.notify()
}
func (s *Service) SetEnabled(enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.enabled = enabled && !s.closed
	if !s.enabled {
		s.stop()
	}
}
func (s *Service) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.enabled = false
	s.stop()
}
func (s *Service) Frame(ctx context.Context) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, s.options.Timeout)
	defer cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.enabled {
		return Result{State: "disabled"}, errors.New("capture_disabled")
	}
	if s.run != nil {
		s.run.mu.Lock()
		at := s.run.at
		s.run.mu.Unlock()
		select {
		case <-s.run.done:
			s.stop()
		default:
			// A hung stream must never present an old picture as the current screen.
			if !at.IsZero() && time.Since(at) > s.options.Timeout {
				log.Print("Capture stream: no new frame, restarting")
				s.stop()
			}
		}
	}
	if s.run == nil {
		device, err := s.options.Lookup()
		if err != nil {
			return Result{State: "no_device"}, errors.New("no_device")
		}
		p, err := s.options.Start(device.Path)
		if err != nil {
			log.Printf("Capture start: %.160s", err.Error())
			return Result{State: "stream_failed"}, errors.New("stream_failed")
		}
		r := &running{process: p, done: make(chan struct{}), changed: make(chan struct{}, 1)}
		s.run = r
		go func() {
			err := split(p.Reader, 8<<20, func(b []byte) {
				state, w, h, err := detect(b, device.USBID)
				if err != nil {
					return
				}
				r.mu.Lock()
				r.frame = Result{State: state, Width: w, Height: h, JPEG: b}
				r.at = time.Now()
				r.mu.Unlock()
				select {
				case r.changed <- struct{}{}:
				default:
				}
			})
			p.Reader.Close()
			r.once.Do(p.Stop)
			waitErr := p.Wait()
			if err != nil && err != io.EOF {
				log.Printf("Capture stream: %.160s", err.Error())
			}
			if waitErr != nil {
				log.Printf("Capture process: %.160s", waitErr.Error())
			}
			close(r.done)
		}()
	}
	if s.timer != nil {
		s.timer.Stop()
	}
	s.lastCall = time.Now()
	s.timer = time.AfterFunc(s.options.Idle, s.expire)
	for {
		if !s.enabled {
			return Result{State: "disabled"}, errors.New("capture_disabled")
		}
		if s.run == nil {
			return Result{State: "stream_failed"}, errors.New("stream_failed")
		}
		s.run.mu.Lock()
		frame := s.run.frame
		s.run.mu.Unlock()
		if len(frame.JPEG) > 0 {
			return frame, nil
		}
		select {
		case <-s.run.done:
			log.Print("Capture stream ended before a valid frame arrived")
			return Result{State: "stream_failed"}, errors.New("stream_failed")
		default:
		}
		changed, done, stopped := s.run.changed, s.run.done, s.changed
		s.mu.Unlock()
		select {
		case <-stopped:
		case <-changed:
		case <-done:
		case <-ctx.Done():
		}
		s.mu.Lock()
		if !s.enabled {
			return Result{State: "disabled"}, errors.New("capture_disabled")
		}
		if ctx.Err() != nil {
			log.Print("Capture stream: frame wait canceled or timed out")
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				s.stop()
			}
			return Result{State: "stream_failed"}, errors.New("stream_failed")
		}
		if s.run == nil {
			return Result{State: "stream_failed"}, errors.New("stream_failed")
		}
	}
}
func (s *Service) expire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	remaining := s.options.Idle - time.Since(s.lastCall)
	if remaining > 0 {
		s.timer = time.AfterFunc(remaining, s.expire)
		return
	}
	s.stop()
}
func (s *Service) Status(ctx context.Context) Result { r, _ := s.Frame(ctx); r.JPEG = nil; return r }
func split(reader io.Reader, max int, frame func([]byte)) error {
	r := bufio.NewReader(reader)
	var b []byte
	var previous byte
	for {
		v, err := r.ReadByte()
		if err != nil {
			return err
		}
		if b == nil {
			if previous == 255 && v == 216 {
				b = []byte{255, 216}
			}
		} else {
			b = append(b, v)
			if len(b) > max {
				return errors.New("JPEG frame exceeds size limit")
			}
			if previous == 255 && v == 217 {
				frame(b)
				b = nil
			}
		}
		previous = v
	}
}

// shortcut: template covers GC553 only, add templates when other cards are reported
//
//go:embed testdata/nosignal-gc553.png
var reference []byte
var template = func() []byte {
	im, _, err := image.Decode(bytes.NewReader(reference))
	if err != nil {
		panic(err)
	}
	return grid(im)
}()

func grid(im image.Image) []byte {
	b := im.Bounds()
	v := make([]byte, 64*36)
	for y := 0; y < 36; y++ {
		for x := 0; x < 64; x++ {
			v[y*64+x] = color.GrayModel.Convert(im.At(b.Min.X+(2*x+1)*b.Dx()/128, b.Min.Y+(2*y+1)*b.Dy()/72)).(color.Gray).Y
		}
	}
	return v
}
func detect(data []byte, id string) (string, int, int, error) {
	config, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width > 1920 || config.Height > 1080 {
		return "", 0, 0, errors.New("invalid frame dimensions")
	}
	im, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return "", 0, 0, err
	}
	state := "unverified"
	if id == "07ca:0553" {
		sum := 0
		for i, v := range grid(im) {
			d := int(v) - int(template[i])
			if d < 0 {
				d = -d
			}
			sum += d
		}
		state = "signal"
		if float64(sum)/float64(len(template)) < 1 {
			state = "no_signal"
		}
	}
	return state, config.Width, config.Height, nil
}
func lookup() (Device, error) {
	paths, err := filepath.Glob("/dev/v4l/by-id/usb-*-video-index0")
	if err != nil || len(paths) == 0 {
		return Device{}, errors.New("no capture device")
	}
	real, err := filepath.EvalSymlinks(paths[0])
	if err != nil {
		return Device{}, err
	}
	parent, err := filepath.EvalSymlinks(filepath.Join("/sys/class/video4linux", filepath.Base(real), "device"))
	if err != nil {
		return Device{}, err
	}
	d := Device{Path: paths[0]}
	for parent != "/" && parent != "." {
		vendor, e1 := os.ReadFile(filepath.Join(parent, "idVendor"))
		product, e2 := os.ReadFile(filepath.Join(parent, "idProduct"))
		if e1 == nil && e2 == nil {
			d.USBID = strings.TrimSpace(string(vendor)) + ":" + strings.TrimSpace(string(product))
			break
		}
		parent = filepath.Dir(parent)
	}
	return d, nil
}
func start(device string) (Process, error) {
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-f", "v4l2", "-input_format", "yuyv422", "-video_size", "1920x1080", "-framerate", "30", "-i", device, "-vf", "select=gte(n\\,5),fps=10", "-f", "image2pipe", "-vcodec", "mjpeg", "-q:v", "5", "pipe:1")
	parentDeath(cmd)
	reader, err := cmd.StdoutPipe()
	if err != nil {
		return Process{}, err
	}
	if err = cmd.Start(); err != nil {
		reader.Close()
		return Process{}, err
	}
	var once sync.Once
	return Process{Reader: reader, Stop: func() { once.Do(func() { _ = cmd.Process.Kill() }) }, Wait: cmd.Wait}, nil
}
