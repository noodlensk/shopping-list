package auth

import (
	"net/http"
	"net/netip"
	"strings"
	"sync"

	"golang.org/x/time/rate"
)

// ClientAddr is the address the reverse proxy saw: the last entry of X-Forwarded-For.
// Earlier entries can be forged. The result is invalid when there is none.
func ClientAddr(r *http.Request) netip.Addr {
	v := r.Header.Values("X-Forwarded-For")
	if len(v) == 0 {
		return netip.Addr{}
	}

	last := v[len(v)-1]

	addr, err := netip.ParseAddr(strings.TrimSpace(last[strings.LastIndexByte(last, ',')+1:]))
	if err != nil {
		return netip.Addr{}
	}

	return addr.Unmap()
}

const (
	maxLimited        = 10_000
	attemptsPerSecond = 1
	attemptsAtOnce    = 20
)

// limits slows down login attempts per address, so that one stranger cannot lock the owner out.
type limits struct {
	mu sync.Mutex
	by map[netip.Prefix]*rate.Limiter
}

func (l *limits) allow(addr netip.Addr) bool {
	bits := 32
	if addr.Is6() {
		bits = 64 // one connection usually owns a whole /64
	}

	key, _ := addr.WithZone("").Prefix(bits) // stays zero for an unknown address

	l.mu.Lock()
	defer l.mu.Unlock()

	one, ok := l.by[key]
	if !ok {
		if len(l.by) >= maxLimited {
			clear(l.by)
		}

		one = rate.NewLimiter(attemptsPerSecond, attemptsAtOnce)
		l.by[key] = one
	}

	return one.Allow()
}
