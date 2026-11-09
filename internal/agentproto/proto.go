package agentproto

import (
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

const ProtocolVersion = 1
const Port = "8765"

type Health struct {
	AgentVersion   string `json:"agentVersion"`
	Protocol       int    `json:"protocol"`
	MAC            string `json:"mac"`
	HasUserSession bool   `json:"hasUserSession"`
}

func ValidateURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("invalid Agent URL")
	}
	if u.Scheme != "http" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return errors.New("Agent URL must use its tailnet IPv4 address and port 8765")
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil {
		return errors.New("Agent URL must use its tailnet IPv4 address and port 8765")
	}
	if ip == netip.MustParseAddr("127.0.0.1") {
		port, err := strconv.Atoi(u.Port())
		if err != nil || port < 1 || port > 65535 || strconv.Itoa(port) != u.Port() {
			return errors.New("Agent URL must use its tailnet IPv4 address and port 8765")
		}
		return nil
	}
	if !netip.MustParsePrefix("100.64.0.0/10").Contains(ip) || u.Port() != Port {
		return errors.New("Agent URL must use its tailnet IPv4 address and port 8765")
	}
	return nil
}
