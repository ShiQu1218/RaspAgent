package node

import (
	"fmt"
	"net"
	"reflect"
	"testing"
)

func mustMAC(t *testing.T, s string) net.HardwareAddr {
	t.Helper()
	hw, err := net.ParseMAC(s)
	if err != nil {
		t.Fatalf("ParseMAC(%q): %v", s, err)
	}
	return hw
}

func TestFilterMACs(t *testing.T) {
	tests := []struct {
		name   string
		ifaces []net.Interface
		want   []string
	}{
		{
			name:   "empty returns non-nil empty slice",
			ifaces: nil,
			want:   []string{},
		},
		{
			name: "filters down, loopback, non-6-byte, and virtual prefixes",
			ifaces: []net.Interface{
				{Name: "eth0", Flags: net.FlagUp, HardwareAddr: mustMAC(t, "AA:BB:CC:DD:EE:02")},
				{Name: "enp3s0", Flags: net.FlagUp, HardwareAddr: mustMAC(t, "aa:bb:cc:dd:ee:01")},
				{Name: "eth1-down", Flags: 0, HardwareAddr: mustMAC(t, "aa:bb:cc:dd:ee:03")},
				{Name: "lo", Flags: net.FlagUp | net.FlagLoopback, HardwareAddr: mustMAC(t, "aa:bb:cc:dd:ee:04")},
				{Name: "tun0", Flags: net.FlagUp, HardwareAddr: nil},
				{Name: "ib0", Flags: net.FlagUp, HardwareAddr: net.HardwareAddr{1, 2, 3, 4, 5, 6, 7, 8}},
				{Name: "tailscale0", Flags: net.FlagUp, HardwareAddr: mustMAC(t, "aa:bb:cc:dd:ee:05")},
				{Name: "utun3", Flags: net.FlagUp, HardwareAddr: mustMAC(t, "aa:bb:cc:dd:ee:06")},
				{Name: "docker0", Flags: net.FlagUp, HardwareAddr: mustMAC(t, "aa:bb:cc:dd:ee:07")},
				{Name: "veth1234", Flags: net.FlagUp, HardwareAddr: mustMAC(t, "aa:bb:cc:dd:ee:08")},
				{Name: "br-abcd", Flags: net.FlagUp, HardwareAddr: mustMAC(t, "aa:bb:cc:dd:ee:09")},
				{Name: "vEthernet (WSL)", Flags: net.FlagUp, HardwareAddr: mustMAC(t, "aa:bb:cc:dd:ee:0a")},
			},
			want: []string{"aa:bb:cc:dd:ee:01", "aa:bb:cc:dd:ee:02"},
		},
		{
			name: "deduplicates, sorts, and caps at 8",
			ifaces: func() []net.Interface {
				var list []net.Interface
				for i := 10; i >= 1; i-- {
					mac := mustMAC(t, fmt.Sprintf("02:00:00:00:00:%02x", i))
					list = append(list,
						net.Interface{Name: fmt.Sprintf("eth%d", i), Flags: net.FlagUp, HardwareAddr: mac},
						net.Interface{Name: fmt.Sprintf("eth%d-dup", i), Flags: net.FlagUp, HardwareAddr: mac},
					)
				}
				return list
			}(),
			want: []string{
				"02:00:00:00:00:01",
				"02:00:00:00:00:02",
				"02:00:00:00:00:03",
				"02:00:00:00:00:04",
				"02:00:00:00:00:05",
				"02:00:00:00:00:06",
				"02:00:00:00:00:07",
				"02:00:00:00:00:08",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := FilterMACs(tc.ifaces)
			if got == nil {
				t.Fatalf("FilterMACs returned nil slice, want non-nil")
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("FilterMACs() = %v, want %v", got, tc.want)
			}
		})
	}
}
