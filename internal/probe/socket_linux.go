package probe

import (
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// Use a ping socket where permitted. Keep access to the descriptor for
// extended ICMP errors, which Linux delivers separately from replies.
func (s *Session) listen(c Config, bind, udp, raw string) error {
	family, proto, level, recv, discover := unix.AF_INET, unix.IPPROTO_ICMP, unix.IPPROTO_IP, unix.IP_RECVERR, unix.IP_MTU_DISCOVER
	var sa unix.Sockaddr
	local, err := net.ResolveIPAddr("ip", bind)
	if err != nil {
		return err
	}
	// Binding a scoped link-local address already selects its device on
	// Linux. A second SO_BINDTODEVICE can fail for unprivileged callers.
	if s.ip.Is6() && local.IP.IsLinkLocalUnicast() {
		if local.Zone == "" {
			local.Zone = c.Device
		}
		if local.Zone == "" {
			return fmt.Errorf("link-local source requires an interface via -I or %%zone")
		}
		if c.Device != "" && c.Device != local.Zone {
			return fmt.Errorf("source zone %q conflicts with interface %q", local.Zone, c.Device)
		}
		c.Device = ""
	}
	if s.ip.Is6() {
		family, proto, level, recv, discover = unix.AF_INET6, unix.IPPROTO_ICMPV6, unix.IPPROTO_IPV6, unix.IPV6_RECVERR, unix.IPV6_MTU_DISCOVER
		a := &unix.SockaddrInet6{}
		copy(a.Addr[:], local.IP.To16())
		if local.Zone != "" {
			dev, e := net.InterfaceByName(local.Zone)
			if e != nil {
				return e
			}
			a.ZoneId = uint32(dev.Index)
		}
		sa = a
	} else {
		a := &unix.SockaddrInet4{}
		copy(a.Addr[:], local.IP.To4())
		sa = a
	}
	fd, err := unix.Socket(family, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, proto)
	if err == nil {
		file := os.NewFile(uintptr(fd), "peep")
		defer file.Close()
		if err = unix.Bind(fd, sa); err == nil {
			s.conn, err = net.FilePacketConn(file)
		}
	}
	if err != nil {
		conn, e := net.ListenIP(raw, local)
		if e != nil {
			return fmt.Errorf("ICMP unavailable (datagram: %v, raw: %w). Check ICMP permissions or use -tcp PORT", err, e)
		}
		s.conn = conn
		s.raw = true
	}
	s.fd, err = s.conn.(syscall.Conn).SyscallConn()
	if err != nil {
		return err
	}
	var optErr error
	err = s.fd.Control(func(fd uintptr) {
		if c.Device != "" {
			optErr = unix.BindToDevice(int(fd), c.Device)
		}
		if optErr == nil && c.DF {
			optErr = unix.SetsockoptInt(int(fd), level, discover, unix.IP_PMTUDISC_DO)
		}
		if optErr == nil && !s.raw {
			optErr = unix.SetsockoptInt(int(fd), level, recv, 1)
		}
	})
	if err != nil {
		return err
	}
	return optErr
}

func (s *Session) queued(want []byte, localSizeError bool) (error, bool) {
	if s.raw {
		return nil, false
	}
	var data [32]byte
	var oob [512]byte
	var result error
	stale := false
	s.fd.Control(func(fd uintptr) {
		for {
			n, k, _, _, err := unix.Recvmsg(int(fd), data[:], oob[:], unix.MSG_ERRQUEUE|unix.MSG_DONTWAIT)
			if err != nil {
				return
			}

			msgs, _ := unix.ParseSocketControlMessage(oob[:k])
			for _, m := range msgs {
				if len(m.Data) < 16 || !(m.Header.Level == unix.IPPROTO_IP && m.Header.Type == unix.IP_RECVERR || m.Header.Level == unix.IPPROTO_IPV6 && m.Header.Type == unix.IPV6_RECVERR) {
					continue
				}
				if n >= 8 && !sameRequest(data[:n], want) {
					stale = true
					continue
				}
				result = decodeExtended(m.Data, data[:n], want, s.ip.Is6(), localSizeError)
				if result != nil {
					return
				}
			}
		}
	})
	return result, stale
}

// Linux can report a local EMSGSIZE without returning any of the original
// request. Accept it only alongside a synchronous oversized write.
func decodeExtended(data, quote, want []byte, v6, localSizeError bool) error {
	if len(data) < 16 {
		return nil
	}
	info := int(binary.NativeEndian.Uint32(data[8:]))
	if data[4] == unix.SO_EE_ORIGIN_LOCAL {
		if localSizeError && binary.NativeEndian.Uint32(data) == uint32(unix.EMSGSIZE) {
			return &TooBig{info}
		}
		return nil
	}
	if !sameRequest(quote, want) {
		return nil
	}
	err := icmpError(v6, data[5], data[6], info)
	if err == nil || len(data) < 18 {
		return err
	}
	// The sockaddr following sock_extended_err identifies the reporting router.
	var ip net.IP
	switch binary.NativeEndian.Uint16(data[16:]) {
	case unix.AF_INET:
		if len(data) >= 24 {
			ip = net.IP(data[20:24])
		}
	case unix.AF_INET6:
		if len(data) >= 40 {
			ip = net.IP(data[24:40])
		}
	}
	if ip != nil && !ip.IsUnspecified() {
		reporter := &net.IPAddr{IP: ip}
		if ip.IsLinkLocalUnicast() && v6 && len(data) >= 44 {
			index := int(binary.NativeEndian.Uint32(data[40:44]))
			if index > 0 {
				if dev, e := net.InterfaceByIndex(index); e == nil {
					reporter.Zone = dev.Name
				}
			}
		}
		return fmt.Errorf("from %s: %w", reporter, err)
	}
	return err
}
