package power

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

func magicPacket(mac string) ([]byte, error) {
	hardware, err := net.ParseMAC(mac)
	if err != nil || len(hardware) != 6 || hardware[0]&1 != 0 || hardware.String() == "00:00:00:00:00:00" {
		return nil, errors.New("a nonzero unicast Ethernet MAC is required")
	}
	packet := make([]byte, 102)
	for i := range 6 {
		packet[i] = 0xff
	}
	for i := range 16 {
		copy(packet[6+i*6:], hardware)
	}
	return packet, nil
}

func broadcastAddress(addrs []net.Addr) (net.IP, net.IP, error) {
	for _, addr := range addrs {
		subnet, ok := addr.(*net.IPNet)
		if !ok {
			continue
		}
		ip := subnet.IP.To4()
		ones, bits := subnet.Mask.Size()
		if ip == nil || !ip.IsGlobalUnicast() || bits != 32 || ones > 30 || ones == 0 {
			continue
		}
		broadcast := make(net.IP, 4)
		for i := range 4 {
			broadcast[i] = ip[i] | ^subnet.Mask[i]
		}
		return ip, broadcast, nil
	}
	return nil, nil, errors.New("LAN interface has no IPv4 broadcast subnet")
}

func SendMagicPacket(ctx context.Context, lanInterface, mac string) error {
	return sendMagicPacket(ctx, lanInterface, mac)
}

func sendMagicPacket(ctx context.Context, lanInterface, mac string) error {
	packet, err := magicPacket(mac)
	if err != nil {
		return err
	}
	iface, err := net.InterfaceByName(lanInterface)
	if err != nil {
		return fmt.Errorf("find LAN interface: %w", err)
	}
	if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagBroadcast == 0 {
		return errors.New("LAN interface must be up and support broadcast")
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return fmt.Errorf("read LAN interface addresses: %w", err)
	}
	local, broadcast, err := broadcastAddress(addrs)
	if err != nil {
		return err
	}
	dialer := net.Dialer{LocalAddr: &net.UDPAddr{IP: local}, Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(ctx, "udp4", net.JoinHostPort(broadcast.String(), "9"))
	if err != nil {
		return fmt.Errorf("open Wake-on-LAN socket: %w", err)
	}
	defer conn.Close()
	deadline := time.Now().Add(5 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := conn.SetWriteDeadline(deadline); err != nil {
		return err
	}
	n, err := conn.Write(packet)
	if err != nil {
		return fmt.Errorf("send Wake-on-LAN packet: %w", err)
	}
	if n != len(packet) {
		return io.ErrShortWrite
	}
	return nil
}
