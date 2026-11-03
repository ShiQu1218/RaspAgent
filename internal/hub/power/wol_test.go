package power

import (
	"bytes"
	"context"
	"net"
	"testing"
)

func TestWakeSenderRejectsInvalidConfiguration(t *testing.T) {
	if err := sendMagicPacket(context.Background(), "", "invalid"); err == nil {
		t.Fatal("accepted invalid MAC")
	}
	if err := sendMagicPacket(context.Background(), "raspagent-nonexistent-interface", "02:00:00:00:00:01"); err == nil {
		t.Fatal("accepted missing interface")
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagLoopback != 0 {
			if err := sendMagicPacket(context.Background(), iface.Name, "02:00:00:00:00:01"); err == nil {
				t.Fatal("accepted loopback interface")
			}
			return
		}
	}
	t.Fatal("no loopback interface found")
}

func TestMagicPacketFormat(t *testing.T) {
	mac := "02:00:00:00:00:01"
	packet, err := magicPacket(mac)
	if err != nil {
		t.Fatal(err)
	}
	hardware, err := net.ParseMAC(mac)
	if err != nil {
		t.Fatal(err)
	}
	want := append(bytes.Repeat([]byte{0xff}, 6), bytes.Repeat(hardware, 16)...)
	if len(packet) != 102 || !bytes.Equal(packet, want) {
		t.Fatalf("invalid magic packet: %x", packet)
	}
}

func TestMagicPacketRejectsInvalidMAC(t *testing.T) {
	for _, mac := range []string{"", "invalid", "00:00:00:00:00:00", "ff:ff:ff:ff:ff:ff", "01:00:00:00:00:01", "02:00:00:00:00:00:00:01"} {
		if _, err := magicPacket(mac); err == nil {
			t.Errorf("accepted MAC %q", mac)
		}
	}
}

func TestBroadcastUsesInterfaceSubnet(t *testing.T) {
	ip, subnet, err := net.ParseCIDR("192.0.2.65/26")
	if err != nil {
		t.Fatal(err)
	}
	subnet.IP = ip
	local, target, err := broadcastAddress([]net.Addr{subnet})
	if err != nil {
		t.Fatal(err)
	}
	if !local.Equal(ip) || target.String() != "192.0.2.127" {
		t.Fatalf("local %v, broadcast %v", local, target)
	}
	for _, cidr := range []string{"2001:db8::1/64", "127.0.0.1/8", "192.0.2.1/32", "192.0.2.0/31"} {
		ip, subnet, err := net.ParseCIDR(cidr)
		if err != nil {
			t.Fatal(err)
		}
		subnet.IP = ip
		if _, _, err := broadcastAddress([]net.Addr{subnet}); err == nil {
			t.Errorf("accepted %s", cidr)
		}
	}
}
