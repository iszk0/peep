package probe

import "errors"

// Search tests complete IP packet sizes, including the IP and echo headers.
type Search struct {
	Best, upper, overhead int
	Failed                bool
}

func (s *Session) Search(maximum int) *Search {
	h := 28
	if s.ip.Is6() {
		h = 48
	}
	return &Search{upper: maximum, overhead: h}
}

func (s *Session) Resize(size int) {
	// Leave room for the echo header, IPv4 options, and the quoted part
	// of a router error. Keep the largest buffer when MTU probes shrink.
	if needed := max(2048, size+128); len(s.buf) < needed {
		s.buf = make([]byte, needed)
	}
	if cap(s.data) < size {
		s.data = make([]byte, size)
	} else {
		s.data = s.data[:size]
	}
}

func (m *Search) Next() (int, int) {
	size := m.upper
	if m.Best > 0 {
		size = m.Best + (m.upper-m.Best+1)/2
	}
	return size, size - m.overhead
}

// Only a size-specific rejection can establish an upper bound.
func (m *Search) Observe(size int, err error) bool {
	var big *TooBig
	switch {
	case err == nil:
		m.Best = size
	case errors.As(err, &big):
		m.Failed = true
		m.upper = size - 1
		if big.MTU > 0 && big.MTU < size {
			m.upper = min(m.upper, big.MTU)
		}
		if m.Best == 0 && m.upper >= m.overhead+16 && (big.MTU <= 0 || big.MTU >= size) {
			// Use a sentinel just below the smallest valid payload.
			m.Best = m.overhead + 15
		}
	default:
		return false
	}
	return m.upper > m.Best && m.upper >= m.overhead+16
}
func (m *Search) Confirmed() int {
	if m.Best < m.overhead+16 || m.Best != m.upper {
		return 0
	}
	return m.Best
}
