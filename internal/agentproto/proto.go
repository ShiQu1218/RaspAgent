package agentproto

import (
	"errors"
	"net/netip"
	"net/url"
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
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || !netip.MustParsePrefix("100.64.0.0/10").Contains(ip) || u.Scheme != "http" || u.Port() != Port || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return errors.New("Agent URL must use its tailnet IPv4 address and port 8765")
	}
	return nil
}
