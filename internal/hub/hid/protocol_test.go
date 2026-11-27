package hid

import (
	"bytes"
	"testing"
)

func TestBuildFrameAndChecksum(t *testing.T) {
	frame := buildFrame(cmdGetInfo, nil)
	want := []byte{0x57, 0xAB, 0x00, 0x01, 0x00, 0x03}
	if !bytes.Equal(frame, want) {
		t.Fatalf("got %x, want %x", frame, want)
	}
}

func TestReadResponseResyncAndErrors(t *testing.T) {
	reply := buildFrame(cmdGetInfo|0x80, []byte{0x31, 0x01, 0x02, 0, 0, 0, 0, 0})
	stream := append([]byte{0x00, 0xFF, 0x57, 0x00}, reply...)
	data, err := readResponse(bytes.NewReader(stream), cmdGetInfo)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(data) != 8 || data[1] != 0x01 || data[2] != 0x02 {
		t.Fatalf("unexpected data: %x", data)
	}

	errReply := buildFrame(cmdGetInfo|0xC0, []byte{0xE1})
	if _, err := readResponse(bytes.NewReader(errReply), cmdGetInfo); err == nil {
		t.Fatal("expected error for CMD|0xC0 reply")
	}

	badSum := append([]byte(nil), reply...)
	badSum[len(badSum)-1] ^= 0xFF
	if _, err := readResponse(bytes.NewReader(badSum), cmdGetInfo); err == nil {
		t.Fatal("expected checksum error")
	}
}

func TestParseInfo(t *testing.T) {
	info, err := parseInfo([]byte{0x31, 0x01, 0x02, 0, 0, 0, 0, 0})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !info.USBConnected || !info.CapsLock || info.NumLock || info.ScrollLock {
		t.Fatalf("unexpected info: %+v", info)
	}

	info, err = parseInfo([]byte{0x31, 0x00, 0x01, 0, 0, 0, 0, 0})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if info.USBConnected || !info.NumLock || info.CapsLock {
		t.Fatalf("unexpected info: %+v", info)
	}
}

func TestEncodeKeyReport(t *testing.T) {
	report, err := encodeKeyReport("Delete", []string{"ctrl", "alt"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := [8]byte{0x05, 0x00, 0x4C}
	if report != want {
		t.Fatalf("got %x, want %x", report, want)
	}

	report, err = encodeKeyReport("F2", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if report != ([8]byte{0x00, 0x00, 0x3B}) {
		t.Fatalf("got %x", report)
	}

	if _, err := encodeKeyReport("NotAKey", nil); err == nil {
		t.Fatal("expected error for unknown key")
	}
	if _, err := encodeKeyReport("a", []string{"hyper"}); err == nil {
		t.Fatal("expected error for unknown modifier")
	}
}

func TestEncodeCharReportCapsLock(t *testing.T) {
	cases := []struct {
		ch       rune
		capsLock bool
		mod      byte
		code     byte
	}{
		{'a', false, 0x00, 0x04},
		{'A', false, 0x02, 0x04},
		{'a', true, 0x02, 0x04},
		{'A', true, 0x00, 0x04},
		{'!', true, 0x02, 0x1E},
		{'\n', false, 0x00, 0x28},
		{'\t', false, 0x00, 0x2B},
	}
	for _, tc := range cases {
		report, err := encodeCharReport(tc.ch, tc.capsLock)
		if err != nil {
			t.Fatalf("char %q caps=%v: %v", tc.ch, tc.capsLock, err)
		}
		if report[0] != tc.mod || report[2] != tc.code {
			t.Fatalf("char %q caps=%v: got mod=%02x code=%02x, want mod=%02x code=%02x", tc.ch, tc.capsLock, report[0], report[2], tc.mod, tc.code)
		}
	}
	if _, err := encodeCharReport('中', false); err == nil {
		t.Fatal("expected error for non-ASCII rune")
	}
}

func TestEncodeAbsMouse(t *testing.T) {
	got := encodeAbsMouse(mouseLeft, 0.5, 1.0, -3)
	// round(0.5 * 4095) = 2048 = 0x0800; 4095 = 0x0FFF; -3 = 0xFD
	want := [7]byte{0x02, 0x01, 0x00, 0x08, 0xFF, 0x0F, 0xFD}
	if got != want {
		t.Fatalf("got %x, want %x", got, want)
	}

	clamped := encodeAbsMouse(0, -0.5, 1.5, 0)
	wantClamped := [7]byte{0x02, 0x00, 0x00, 0x00, 0xFF, 0x0F, 0x00}
	if clamped != wantClamped {
		t.Fatalf("got %x, want %x", clamped, wantClamped)
	}
}
