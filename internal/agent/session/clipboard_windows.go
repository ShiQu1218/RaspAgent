package session

import (
	"errors"
	"runtime"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	clipboardDLL           = windows.NewLazySystemDLL("user32.dll")
	createClipboardWindow  = clipboardDLL.NewProc("CreateWindowExW")
	destroyClipboardWindow = clipboardDLL.NewProc("DestroyWindow")
	openClipboard          = clipboardDLL.NewProc("OpenClipboard")
	closeClipboard         = clipboardDLL.NewProc("CloseClipboard")
	emptyClipboard         = clipboardDLL.NewProc("EmptyClipboard")
	getClipboardData       = clipboardDLL.NewProc("GetClipboardData")
	setClipboardData       = clipboardDLL.NewProc("SetClipboardData")
	clipboardKernel        = windows.NewLazySystemDLL("kernel32.dll")
	globalAlloc            = clipboardKernel.NewProc("GlobalAlloc")
	globalFree             = clipboardKernel.NewProc("GlobalFree")
	globalLock             = clipboardKernel.NewProc("GlobalLock")
	globalUnlock           = clipboardKernel.NewProc("GlobalUnlock")
	globalSize             = clipboardKernel.NewProc("GlobalSize")
	copyClipboardMemory    = clipboardKernel.NewProc("RtlMoveMemory")
)

func withClipboard(fn func() error) (err error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	class, _ := windows.UTF16PtrFromString("STATIC")
	hwnd, _, err := createClipboardWindow.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	if hwnd == 0 {
		return err
	}
	defer destroyClipboardWindow.Call(hwnd)
	ok, _, err := openClipboard.Call(hwnd)
	if ok == 0 {
		return err
	}
	defer func() {
		ok, _, closeErr := closeClipboard.Call()
		if ok == 0 {
			err = errors.Join(err, closeErr)
		}
	}()
	return fn()
}
func readClipboard() (string, error) {
	var text string
	err := withClipboard(func() error {
		h, _, err := getClipboardData.Call(13)
		if h == 0 {
			return err
		}
		size, _, err := globalSize.Call(h)
		if size == 0 {
			return err
		}
		if size < 2 || size > 2*(clipboardLimit+1) {
			return errors.New("clipboard exceeds size limit")
		}
		ptr, _, err := globalLock.Call(h)
		if ptr == 0 {
			return err
		}
		defer globalUnlock.Call(h)
		data := make([]uint16, int(size/2))
		copyClipboardMemory.Call(uintptr(unsafe.Pointer(&data[0])), ptr, uintptr(len(data)*2))
		end := 0
		for end < len(data) && data[end] != 0 {
			end++
		}
		if end == len(data) {
			return errors.New("clipboard has no terminator")
		}
		text = string(utf16.Decode(data[:end]))
		if !validClipboard(text) {
			return errors.New("clipboard exceeds size limit")
		}
		return nil
	})
	return text, err
}
func writeClipboard(text string) error {
	if !validClipboard(text) {
		return errors.New("invalid clipboard text")
	}
	data, err := windows.UTF16FromString(text)
	if err != nil {
		return err
	}
	return withClipboard(func() error {
		h, _, err := globalAlloc.Call(0x42, uintptr(len(data)*2))
		if h == 0 {
			return err
		}
		owned := true
		defer func() {
			if owned {
				globalFree.Call(h)
			}
		}()
		ptr, _, err := globalLock.Call(h)
		if ptr == 0 {
			return err
		}
		copyClipboardMemory.Call(ptr, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)*2))
		globalUnlock.Call(h)
		ok, _, err := emptyClipboard.Call()
		if ok == 0 {
			return err
		}
		ok, _, err = setClipboardData.Call(13, h)
		if ok == 0 {
			return err
		}
		owned = false
		return nil
	})
}
