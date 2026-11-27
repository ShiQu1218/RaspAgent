//go:build linux

package hid

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

type linuxPort struct {
	fd int
}

func (p *linuxPort) Read(b []byte) (int, error) {
	for {
		n, err := unix.Read(p.fd, b)
		if err == syscall.EINTR {
			continue
		}
		if n == 0 && err == nil {
			return 0, ErrNoResponse
		}
		return n, err
	}
}

func (p *linuxPort) Write(b []byte) (int, error) {
	total := 0
	for total < len(b) {
		n, err := unix.Write(p.fd, b[total:])
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

func (p *linuxPort) Flush() error {
	return unix.IoctlSetInt(p.fd, unix.TCFLSH, unix.TCIFLUSH)
}

func (p *linuxPort) Close() error {
	return unix.Close(p.fd)
}

func openPort(path string) (Port, error) {
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if err := unix.IoctlSetInt(fd, unix.TIOCEXCL, 0); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	t, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	// Configure raw 9600 8N1 with bounded read timeout (~200ms).
	t.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON | unix.IXOFF | unix.IXANY
	t.Oflag &^= unix.OPOST
	t.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	t.Cflag &^= unix.CSIZE | unix.PARENB | unix.CRTSCTS | unix.HUPCL | unix.CBAUD
	t.Cflag |= unix.CS8 | unix.CREAD | unix.CLOCAL | unix.B9600
	t.Ispeed = unix.B9600
	t.Ospeed = unix.B9600
	t.Cc[unix.VMIN] = 0
	t.Cc[unix.VTIME] = 2
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, t); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	_ = unix.IoctlSetInt(fd, unix.TCFLSH, unix.TCIFLUSH)
	return &linuxPort{fd: fd}, nil
}

func lookup() ([]Device, error) {
	paths, err := filepath.Glob("/dev/serial/by-id/usb-*")
	if err != nil || len(paths) == 0 {
		return nil, ErrNoDevice
	}
	sort.Strings(paths)
	var devices []Device
	for _, path := range paths {
		realPath, err := filepath.EvalSymlinks(path)
		if err != nil {
			continue
		}
		parent, err := filepath.EvalSymlinks(filepath.Join("/sys/class/tty", filepath.Base(realPath), "device"))
		if err != nil {
			continue
		}
		var usbID string
		for parent != "/" && parent != "." {
			vendor, e1 := os.ReadFile(filepath.Join(parent, "idVendor"))
			product, e2 := os.ReadFile(filepath.Join(parent, "idProduct"))
			if e1 == nil && e2 == nil {
				usbID = strings.TrimSpace(string(vendor)) + ":" + strings.TrimSpace(string(product))
				break
			}
			parent = filepath.Dir(parent)
		}
		if isAllowedUSBID(usbID) {
			devices = append(devices, Device{Path: path, USBID: usbID})
		}
	}
	if len(devices) == 0 {
		return nil, ErrNoDevice
	}
	return devices, nil
}
