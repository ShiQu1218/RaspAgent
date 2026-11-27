package hid

import (
	"errors"
	"io"
	"math"
	"strings"
)

const (
	frameHead0 byte = 0x57
	frameHead1 byte = 0xAB
	frameAddr  byte = 0x00

	cmdGetInfo  byte = 0x01
	cmdSendKB   byte = 0x02
	cmdSendAbsM byte = 0x04
	cmdSendRelM byte = 0x05

	modCtrl  byte = 0x01
	modShift byte = 0x02
	modAlt   byte = 0x04
	modMeta  byte = 0x08

	mouseLeft   byte = 0x01
	mouseRight  byte = 0x02
	mouseMiddle byte = 0x04

	maxKeySteps = 32
	maxTextLen  = 512
)

var (
	ErrDisabled     = errors.New("hid_disabled")
	ErrNoDevice     = errors.New("no_device")
	ErrNoResponse   = errors.New("no_response")
	ErrDisconnected = errors.New("disconnected")
	ErrInvalidInput = errors.New("invalid_hid_input")
)

type Device struct {
	Path  string
	USBID string
}

type Port interface {
	io.ReadWriteCloser
	Flush() error
}

type Info struct {
	USBConnected bool
	NumLock      bool
	CapsLock     bool
	ScrollLock   bool
}

type KeyStep struct {
	Key       string   `json:"key"`
	Modifiers []string `json:"modifiers,omitempty"`
}

type MouseAction struct {
	Action string  `json:"action"`
	Button string  `json:"button,omitempty"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Wheel  int     `json:"wheel,omitempty"`
}

var allowedUSBIDs = map[string]bool{
	"1a86:7523": true, // CH340
	"10c4:ea60": true, // CP2102
}

func isAllowedUSBID(id string) bool {
	return allowedUSBIDs[strings.ToLower(strings.TrimSpace(id))]
}

func buildFrame(cmd byte, data []byte) []byte {
	frame := make([]byte, 0, 6+len(data))
	frame = append(frame, frameHead0, frameHead1, frameAddr, cmd, byte(len(data)))
	frame = append(frame, data...)
	var sum byte
	for _, b := range frame {
		sum += b
	}
	return append(frame, sum)
}

func readResponse(r io.Reader, cmd byte) ([]byte, error) {
	var buf [1]byte
	// Resync on 0x57 0xAB header, bounding junk bytes read.
	prev := byte(0)
	synced := false
	for i := 0; i < 64; i++ {
		if _, err := io.ReadFull(r, buf[:]); err != nil {
			return nil, ErrNoResponse
		}
		if prev == frameHead0 && buf[0] == frameHead1 {
			synced = true
			break
		}
		prev = buf[0]
	}
	if !synced {
		return nil, ErrNoResponse
	}
	var hdr [3]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, ErrNoResponse
	}
	addr, rcmd, length := hdr[0], hdr[1], int(hdr[2])
	if length > 64 {
		return nil, ErrNoResponse
	}
	payload := make([]byte, length+1)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, ErrNoResponse
	}
	sum := byte((uint16(frameHead0)+uint16(frameHead1))&0xFF) + addr + rcmd + byte(length)
	for _, b := range payload[:length] {
		sum += b
	}
	if sum != payload[length] {
		return nil, ErrNoResponse
	}
	if rcmd == cmd|0xC0 {
		return nil, errors.New("hid_command_failed")
	}
	if rcmd != cmd|0x80 {
		return nil, ErrNoResponse
	}
	return payload[:length], nil
}

func parseInfo(data []byte) (Info, error) {
	if len(data) < 3 {
		return Info{}, ErrNoResponse
	}
	leds := data[2]
	return Info{
		USBConnected: data[1] == 0x01,
		NumLock:      leds&0x01 != 0,
		CapsLock:     leds&0x02 != 0,
		ScrollLock:   leds&0x04 != 0,
	}, nil
}

var namedKeys = map[string]byte{
	"enter":       0x28,
	"escape":      0x29,
	"esc":         0x29,
	"backspace":   0x2A,
	"tab":         0x2B,
	"space":       0x2C,
	"capslock":    0x39,
	"f1":          0x3A,
	"f2":          0x3B,
	"f3":          0x3C,
	"f4":          0x3D,
	"f5":          0x3E,
	"f6":          0x3F,
	"f7":          0x40,
	"f8":          0x41,
	"f9":          0x42,
	"f10":         0x43,
	"f11":         0x44,
	"f12":         0x45,
	"printscreen": 0x46,
	"scrolllock":  0x47,
	"pause":       0x48,
	"insert":      0x49,
	"home":        0x4A,
	"pageup":      0x4B,
	"delete":      0x4C,
	"del":         0x4C,
	"end":         0x4D,
	"pagedown":    0x4E,
	"right":       0x4F,
	"arrowright":  0x4F,
	"left":        0x50,
	"arrowleft":   0x50,
	"down":        0x51,
	"arrowdown":   0x51,
	"up":          0x52,
	"arrowup":     0x52,
}

func modifierBit(name string) (byte, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "ctrl", "control":
		return modCtrl, nil
	case "shift":
		return modShift, nil
	case "alt":
		return modAlt, nil
	case "meta", "win", "super":
		return modMeta, nil
	default:
		return 0, ErrInvalidInput
	}
}

// shortcut: US layout ASCII only, add layouts when needed
func asciiKey(ch rune) (code byte, shift bool, isLetter bool, ok bool) {
	switch {
	case ch >= 'a' && ch <= 'z':
		return byte(0x04 + (ch - 'a')), false, true, true
	case ch >= 'A' && ch <= 'Z':
		return byte(0x04 + (ch - 'A')), true, true, true
	case ch >= '1' && ch <= '9':
		return byte(0x1E + (ch - '1')), false, false, true
	case ch == '0':
		return 0x27, false, false, true
	}
	switch ch {
	case '\n':
		return 0x28, false, false, true
	case '\t':
		return 0x2B, false, false, true
	case ' ':
		return 0x2C, false, false, true
	case '-':
		return 0x2D, false, false, true
	case '_':
		return 0x2D, true, false, true
	case '=':
		return 0x2E, false, false, true
	case '+':
		return 0x2E, true, false, true
	case '[':
		return 0x2F, false, false, true
	case '{':
		return 0x2F, true, false, true
	case ']':
		return 0x30, false, false, true
	case '}':
		return 0x30, true, false, true
	case '\\':
		return 0x31, false, false, true
	case '|':
		return 0x31, true, false, true
	case ';':
		return 0x33, false, false, true
	case ':':
		return 0x33, true, false, true
	case '\'':
		return 0x34, false, false, true
	case '"':
		return 0x34, true, false, true
	case '`':
		return 0x35, false, false, true
	case '~':
		return 0x35, true, false, true
	case ',':
		return 0x36, false, false, true
	case '<':
		return 0x36, true, false, true
	case '.':
		return 0x37, false, false, true
	case '>':
		return 0x37, true, false, true
	case '/':
		return 0x38, false, false, true
	case '?':
		return 0x38, true, false, true
	case '!':
		return 0x1E, true, false, true
	case '@':
		return 0x1F, true, false, true
	case '#':
		return 0x20, true, false, true
	case '$':
		return 0x21, true, false, true
	case '%':
		return 0x22, true, false, true
	case '^':
		return 0x23, true, false, true
	case '&':
		return 0x24, true, false, true
	case '*':
		return 0x25, true, false, true
	case '(':
		return 0x26, true, false, true
	case ')':
		return 0x27, true, false, true
	default:
		return 0, false, false, false
	}
}

func encodeKeyReport(key string, modifiers []string) ([8]byte, error) {
	var report [8]byte
	for _, m := range modifiers {
		bit, err := modifierBit(m)
		if err != nil {
			return report, err
		}
		report[0] |= bit
	}
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return report, ErrInvalidInput
	}
	if code, ok := namedKeys[strings.ToLower(trimmed)]; ok {
		report[2] = code
		return report, nil
	}
	runes := []rune(trimmed)
	if len(runes) == 1 {
		if code, shift, _, ok := asciiKey(runes[0]); ok {
			if shift {
				report[0] |= modShift
			}
			report[2] = code
			return report, nil
		}
	}
	return report, ErrInvalidInput
}

func encodeCharReport(ch rune, capsLock bool) ([8]byte, error) {
	var report [8]byte
	code, shift, isLetter, ok := asciiKey(ch)
	if !ok {
		return report, ErrInvalidInput
	}
	if isLetter && capsLock {
		shift = !shift
	}
	if shift {
		report[0] = modShift
	}
	report[2] = code
	return report, nil
}

func encodeAbsMouse(button byte, x, y float64, wheel int) [7]byte {
	clamp := func(v float64) uint16 {
		if math.IsNaN(v) || v <= 0 {
			return 0
		}
		if v >= 1 {
			return 4095
		}
		return uint16(math.Round(v * 4095))
	}
	cx, cy := clamp(x), clamp(y)
	if wheel > 127 {
		wheel = 127
	}
	if wheel < -127 {
		wheel = -127
	}
	return [7]byte{
		0x02,
		button,
		byte(cx & 0xFF),
		byte(cx >> 8),
		byte(cy & 0xFF),
		byte(cy >> 8),
		byte(int8(wheel)),
	}
}

func encodeRelMouse(button byte, dx, dy, wheel int) [5]byte {
	clamp := func(v int) byte {
		if v > 127 {
			v = 127
		}
		if v < -127 {
			v = -127
		}
		return byte(int8(v))
	}
	return [5]byte{0x01, button, clamp(dx), clamp(dy), clamp(wheel)}
}

func mouseButtonMask(button string) (byte, error) {
	switch strings.ToLower(strings.TrimSpace(button)) {
	case "", "left":
		return mouseLeft, nil
	case "right":
		return mouseRight, nil
	case "middle":
		return mouseMiddle, nil
	default:
		return 0, ErrInvalidInput
	}
}
