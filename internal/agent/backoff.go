package agent

import "time"

// Backoff spaces out retries: the ceiling doubles from Base up to Max, and
// each wait is drawn from the upper half of the ceiling so many agents
// recovering together do not retry in step.
type Backoff struct {
	Base, Max time.Duration
}

// DefaultBackoff starts at one second and settles at one minute.
var DefaultBackoff = Backoff{Base: time.Second, Max: time.Minute}

// Delay returns the wait before retry number attempt (1 for the first
// retry). rnd returns a value in [0, 1). A server-requested Retry-After
// wins when it is longer.
func (b Backoff) Delay(attempt int, retryAfter time.Duration, rnd func() float64) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	ceiling := b.Base
	for i := 1; i < attempt && ceiling < b.Max; i++ {
		ceiling *= 2
	}
	if ceiling > b.Max {
		ceiling = b.Max
	}
	d := ceiling/2 + time.Duration(rnd()*float64(ceiling/2))
	if retryAfter > d {
		return retryAfter
	}
	return d
}
