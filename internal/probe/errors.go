package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net/netip"
)

type TooBig struct{ MTU int }

func (e *TooBig) Error() string {
	if e.MTU > 0 {
		return fmt.Sprintf("packet too big (MTU %d)", e.MTU)
	}
	return "packet too big (fragmentation needed)"
}
func icmpError(v6 bool, kind, code byte, mtu int) error {
	if v6 && kind == 2 || !v6 && kind == 3 && code == 4 {
		return &TooBig{mtu}
	}
	var name string
	switch {
	case v6 && kind == 1 || !v6 && kind == 3:
		name = "destination unreachable"
		reasons := map[byte]string{0: "network unreachable", 1: "host unreachable", 2: "protocol unreachable", 3: "port unreachable", 5: "source route failed", 9: "network administratively prohibited", 10: "host administratively prohibited", 13: "administratively prohibited"}
		if v6 {
			reasons = map[byte]string{0: "no route", 1: "administratively prohibited", 2: "beyond source scope", 3: "address unreachable", 4: "port unreachable", 5: "source policy failure", 6: "reject route"}
		}
		if reason := reasons[code]; reason != "" {
			name += ": " + reason
		}
	case v6 && kind == 3 || !v6 && kind == 11:
		name = "time exceeded"
	case v6 && kind == 4 || !v6 && kind == 12:
		name = "parameter problem"
	default:
		return nil
	}
	return fmt.Errorf("%s (code %d)", name, code)
}

// Routers may quote only the first eight bytes of the original ICMP packet.
// The checksum can be rewritten by the kernel.
func sameRequest(got, want []byte) bool {
	if len(got) < 8 || len(want) < 8 {
		return false
	}
	n := min(len(got), len(want), 24)
	return bytes.Equal(got[:2], want[:2]) && bytes.Equal(got[4:n], want[4:n])
}
func quotedError(packet, want []byte, ip netip.Addr) error {
	if len(packet) < 8 {
		return nil
	}
	q := packet[8:]
	var mtu int
	if ip.Is6() {
		if len(q) < 40 || q[0]>>4 != 6 || !bytes.Equal(q[24:40], ip.AsSlice()) {
			return nil
		}
		next := q[6]
		q = q[40:]
		// Linux may fragment a large echo before sending it. Only the first
		// fragment contains an ICMP header that can identify the original probe.
		if next == 44 {
			if len(q) < 8 || binary.BigEndian.Uint16(q[2:4])&0xfff8 != 0 {
				return nil
			}
			next, q = q[0], q[8:]
		}
		if next != 58 {
			return nil
		}
		mtu = int(binary.BigEndian.Uint32(packet[4:8]))
	} else {
		if len(q) < 20 || q[0]>>4 != 4 || q[9] != 1 || !bytes.Equal(q[16:20], ip.AsSlice()) || binary.BigEndian.Uint16(q[6:])&0x1fff != 0 {
			return nil
		}
		h := int(q[0]&15) * 4
		if h < 20 || len(q) < h {
			return nil
		}
		q = q[h:]
		mtu = int(binary.BigEndian.Uint16(packet[6:8]))
	}
	if !sameRequest(q, want) {
		return nil
	}
	return icmpError(ip.Is6(), packet[0], packet[1], mtu)
}
