package node

import (
	"net"
	"slices"
	"strings"
)

var excludedInterfacePrefixes = []string{
	"tailscale",
	"utun",
	"docker",
	"veth",
	"br-",
	"vEthernet",
}

func MACs() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return []string{}
	}
	return FilterMACs(ifaces)
}

func FilterMACs(ifaces []net.Interface) []string {
	out := []string{}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if len(iface.HardwareAddr) != 6 {
			continue
		}
		if hasExcludedPrefix(iface.Name) {
			continue
		}
		out = append(out, strings.ToLower(iface.HardwareAddr.String()))
	}
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) > 8 {
		out = out[:8]
	}
	return out
}

func hasExcludedPrefix(name string) bool {
	for _, p := range excludedInterfacePrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}
