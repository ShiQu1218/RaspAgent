//go:build windows

package session

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestClipboardRoundTripsUnicode(t *testing.T) {
	if os.Getenv("RASPBERRY_CLIPBOARD_TEST") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestClipboardRoundTripsUnicode$")
		cmd.Env = append(os.Environ(), "RASPBERRY_CLIPBOARD_TEST=1")
		out, err := cmd.CombinedOutput()
		if strings.Contains(string(out), "CLIPBOARD_ISOLATION_UNAVAILABLE") {
			t.Skip("Windows denies creation of an isolated clipboard window station")
		}
		if err != nil {
			t.Fatalf("isolated clipboard: %v\n%s", err, out)
		}
		return
	}
	// A private window station keeps this test away from the user's clipboard.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dll := windows.NewLazySystemDLL("user32.dll")
	stationName, _ := windows.UTF16PtrFromString("RaspberryClipboardTest")
	station, _, err := dll.NewProc("CreateWindowStationW").Call(uintptr(unsafe.Pointer(stationName)), 0, 0x37f, 0)
	if station == 0 {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			fmt.Println("CLIPBOARD_ISOLATION_UNAVAILABLE")
			t.Skip("Cannot isolate clipboard")
		}
		t.Fatal(err)
	}
	ok, _, err := dll.NewProc("SetProcessWindowStation").Call(station)
	if ok == 0 {
		t.Fatal(err)
	}
	desktopName, _ := windows.UTF16PtrFromString("test")
	desktop, _, err := dll.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(desktopName)), 0, 0, 0, 0x10000000, 0)
	if desktop == 0 {
		t.Fatal(err)
	}
	ok, _, err = dll.NewProc("SetThreadDesktop").Call(desktop)
	if ok == 0 {
		t.Fatal(err)
	}
	h := Handler(NewHelper(nil))
	text := "中文😀"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("PUT", "/clipboard", strings.NewReader(`{"text":"`+text+`"}`)))
	if w.Code != 204 {
		t.Fatalf("write: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/clipboard", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), text) {
		t.Fatalf("read: %d %s", w.Code, w.Body)
	}
}
