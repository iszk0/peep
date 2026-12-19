package probe

import (
	"context"
	"encoding/binary"
	"errors"
	"net/netip"
	"strings"
	"testing"

	"golang.org/x/net/ipv4"
)

func TestQuotedError(t *testing.T) {
	for _, addr := range []string{"192.0.2.1", "2001:db8::1"} {
		ip := netip.MustParseAddr(addr)
		want := []byte{8, 0, 0, 0, 7, 9, 0, 1}
		p := make([]byte, 8+20)
		p[0], p[8], p[17] = 11, 0x45, 1
		if ip.Is6() {
			p = make([]byte, 8+40)
			p[0], p[8], p[14] = 3, 0x60, 58
			want[0] = 128
		}
		copy(p[len(p)-len(ip.AsSlice()):], ip.AsSlice())
		p = append(p, want...)
		for i := range p {
			if quotedError(p[:i], want, ip) != nil {
				t.Fatal("short quotation")
			}
		}
		if err := quotedError(p, want, ip); err == nil || !strings.Contains(err.Error(), "time exceeded") {
			t.Fatal(addr, err)
		}
		p[0] = 3
		if ip.Is6() {
			p[0] = 1
		}
		if err := quotedError(p, want, ip); err == nil || !strings.Contains(err.Error(), "unreachable") {
			t.Fatal(addr, err)
		}
		p[1] = 4
		if ip.Is6() {
			p[0], p[1] = 2, 0
		}
		binary.BigEndian.PutUint16(p[6:], 1400)
		var big *TooBig
		if !errors.As(quotedError(p, want, ip), &big) || big.MTU != 1400 {
			t.Fatal(addr, big)
		}
		p[len(p)-1]++
		if quotedError(p, want, ip) != nil {
			t.Fatal("accepted wrong sequence")
		}
	}
}
func TestDuplicate(t *testing.T) {
	s := Session{reply: ipv4.ICMPTypeEchoReply}
	p := make([]byte, 24)
	p[7] = 9
	s.recent[9] = sentProbe{seq: 9, size: 16, received: true}
	s.previousReply(p)
	p[8]++
	s.previousReply(p)
	s.previousReply(p[:12])
	if s.Duplicates != 1 {
		t.Fatal(s.Duplicates)
	}
}
func TestMTU(t *testing.T) {
	for _, hint := range []int{0, 1492} {
		m := new(Session).Search(9000)
		for attempts := 0; ; attempts++ {
			n, payload := m.Next()
			if attempts > 16 || payload < 16 || payload+28 != n {
				t.Fatal(n)
			}
			var err error
			if n > 1492 {
				err = &TooBig{hint}
			}
			if !m.Observe(n, err) {
				break
			}
		}
		if m.Confirmed() != 1492 {
			t.Fatal(m)
		}
	}
	m := new(Session).Search(1500)
	if m.Observe(1500, context.DeadlineExceeded) || m.Confirmed() != 0 {
		t.Fatal(m)
	}
}

func TestDestinationReasons(t *testing.T) {
	for _, tc := range []struct {
		v6         bool
		kind, code byte
		reason     string
	}{
		{false, 3, 1, "host unreachable"}, {true, 1, 3, "address unreachable"},
		{false, 3, 3, "port unreachable"}, {true, 1, 4, "port unreachable"},
		{false, 3, 13, "administratively prohibited"}, {true, 1, 0, "no route"},
	} {
		err := icmpError(tc.v6, tc.kind, tc.code, 0)
		if err == nil || !strings.Contains(err.Error(), tc.reason) {
			t.Fatal(tc, err)
		}
	}
}

func TestQuotedIPv6Fragment(t *testing.T) {
	ip := netip.MustParseAddr("2001:db8:3::1")
	req := []byte{128, 0, 0, 0, 1, 2, 3, 4}
	packet := make([]byte, 8+40+8)
	packet[0], packet[8], packet[14] = 1, 0x60, 44
	copy(packet[32:], ip.AsSlice())
	packet[48], packet[51] = 58, 1
	packet = append(packet, req...)
	if err := quotedError(packet, req, ip); err == nil || !strings.Contains(err.Error(), "no route") {
		t.Fatal(err)
	}
	for n := 48; n < len(packet); n++ {
		if quotedError(packet[:n], req, ip) != nil {
			t.Fatalf("accepted truncated fragment at %d", n)
		}
	}
	packet[51] = 9
	if quotedError(packet, req, ip) != nil {
		t.Fatal("accepted noninitial fragment")
	}
}

func TestLateRepliesAcrossSequenceWrap(t *testing.T) {
	s := Session{reply: ipv4.ICMPTypeEchoReply, highest: 65536}
	s.recent[127] = sentProbe{seq: 65535, size: 16}
	s.recent[1] = sentProbe{seq: 65537, size: 16}
	p := make([]byte, 24)
	for _, seq := range []uint16{65535, 65535, 1, 1, 129} {
		binary.BigEndian.PutUint16(p[6:8], seq)
		s.previousReply(p)
	}
	if s.Late != 2 || s.Duplicates != 2 || s.OutOfOrder != 1 || s.highest != 65537 {
		t.Fatalf("late=%d duplicates=%d reordered=%d highest=%d", s.Late, s.Duplicates, s.OutOfOrder, s.highest)
	}
}

func TestReceiveBufferTracksPayload(t *testing.T) {
	var s Session
	s.Resize(56)
	if len(s.buf) < 56+8 || len(s.buf) > 4096 {
		t.Fatal(len(s.buf))
	}
	s.Resize(65507)
	if len(s.buf) < 65507+8 || len(s.data) != 65507 {
		t.Fatal("large echo would be truncated")
	}
	buf := &s.buf[0]
	s.Resize(16)
	if buf != &s.buf[0] || len(s.data) != 16 {
		t.Fatal("expected buffer reuse")
	}
}
