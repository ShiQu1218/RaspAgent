//go:build !windows

package enginehost

func NewLocalHost() Host {
	return newUnixLocalHost()
}
