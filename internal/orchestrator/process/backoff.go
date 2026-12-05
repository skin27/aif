package process

import (
	"fmt"
	"net"
	"strings"
	"time"
)

// backoff is the wait before a runtime is started again: min, doubling up to
// max, and min again after reset.
type backoff struct {
	min, max, cur time.Duration
}

func (b *backoff) next() time.Duration {
	switch {
	case b.cur == 0:
		b.cur = b.min
	case b.cur >= b.max/2:
		b.cur = b.max
	default:
		b.cur *= 2
	}
	return b.cur
}

func (b *backoff) reset() { b.cur = 0 }

// afterExit is the wait before a runtime that exited at now is started
// again. A runtime that had been ready since readySince for at least
// stableAfter ran well: its exit is a new failure, and the wait starts at
// min again. Zero readySince means it never was ready.
func (b *backoff) afterExit(readySince, now time.Time, stableAfter time.Duration) time.Duration {
	if !readySince.IsZero() && now.Sub(readySince) >= stableAfter {
		b.reset()
	}
	return b.next()
}

// maxPortRetries is how often in a row a runtime that lost the race for its
// monitor port is started again at once, before its exit counts as a
// failure.
const maxPortRetries = 3

// freePort asks the system for a loopback TCP port nobody listens on. The
// port is free when this returns, not reserved: a runtime that loses the race
// for it exits (see lostPort), and is started again on another port.
func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("find a free port: %w", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if err := l.Close(); err != nil {
		return 0, fmt.Errorf("find a free port: %w", err)
	}
	return port, nil
}

// lostPort reports whether the reason of an exit says that the runtime could
// not bind its monitor port. dif says "monitor listener: listen tcp
// 127.0.0.1:N: bind: ..." in the words of the platform.
func lostPort(reason string) bool {
	return strings.Contains(reason, "monitor listener") && strings.Contains(reason, "bind")
}
