//go:build !linux

package hid

func openPort(string) (Port, error) {
	return nil, ErrNoDevice
}

func lookup() ([]Device, error) {
	return nil, ErrNoDevice
}
