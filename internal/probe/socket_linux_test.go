package probe

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestLoopbackOptions(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "::1"} {
		s, err := Open(t.Context(), ip, Config{Device: "lo", Source: ip, TTL: 17, DF: true, Size: 56})
		if err != nil {
			t.Skipf("loopback ICMP unavailable: %v", err)
		}
		defer s.Close()
		var ttl int
		if s.ip.Is6() {
			ttl, err = s.v6.HopLimit()
		} else {
			ttl, err = s.v4.TTL()
		}
		if err != nil || ttl != 17 {
			t.Fatal(ip, ttl, err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		_, err = s.Ping(ctx, 1)
		cancel()
		if err != nil || s.TTL < 1 {
			t.Fatal(ip, s.TTL, err)
		}
	}
}

func TestExtendedErrors(t *testing.T) {
	d := make([]byte, 32)
	binary.NativeEndian.PutUint32(d, uint32(unix.EMSGSIZE))
	d[4] = unix.SO_EE_ORIGIN_LOCAL
	binary.NativeEndian.PutUint32(d[8:], 1492)
	var big *TooBig
	if !errors.As(decodeExtended(d, nil, nil, false, true), &big) || big.MTU != 1492 {
		t.Fatal(big)
	}
	if decodeExtended(d, nil, nil, false, false) != nil {
		t.Fatal("unexpected local error")
	}
	d[4], d[5] = unix.SO_EE_ORIGIN_ICMP, 11
	binary.NativeEndian.PutUint16(d[16:], unix.AF_INET)
	copy(d[20:], []byte{192, 0, 2, 1})
	req := []byte{8, 0, 0, 0, 1, 2, 3, 4}
	err := decodeExtended(d, req, req, false, false)
	if err == nil || !strings.Contains(err.Error(), "from 192.0.2.1: time exceeded") {
		t.Fatal(err)
	}
	if decodeExtended(d, nil, req, false, false) != nil {
		t.Fatal("accepted unmatched error")
	}
}

func TestScopedUnreachable(t *testing.T) {
	dev, err := net.InterfaceByName("lo")
	if err != nil {
		t.Skip(err)
	}
	d := make([]byte, 44)
	d[4], d[5], d[6] = unix.SO_EE_ORIGIN_ICMP6, 1, 2
	binary.NativeEndian.PutUint16(d[16:], unix.AF_INET6)
	copy(d[24:], net.ParseIP("fe80::1").To16())
	binary.NativeEndian.PutUint32(d[40:], uint32(dev.Index))
	req := []byte{128, 0, 0, 0, 1, 2, 3, 4}
	err = decodeExtended(d, req, req, true, false)
	if err == nil || err.Error() != "from fe80::1%lo: destination unreachable: beyond source scope (code 2)" {
		t.Fatal(err)
	}
}
func TestConflictingSourceZone(t *testing.T) {
	_, err := Open(t.Context(), "2001:db8::1", Config{Source: "fe80::2%lo", Device: "other", Size: 56})
	if err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatal(err)
	}
}
