//go:build !windows

package session

func readClipboard() (string, error) { return "", ErrNoUserSession }
func writeClipboard(string) error    { return ErrNoUserSession }
