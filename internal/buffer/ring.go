// Package buffer holds the agent's bounded sample queue (PU-N02). When the
// server is unreachable samples accumulate here; once it is full the oldest
// are dropped first and counted, so memory stays bounded however long an
// outage lasts.
package buffer

import (
	"sync"

	"github.com/Christopher-Doyle/PULSE/internal/api"
)

// DefaultCapacity is the specified ring size in samples.
const DefaultCapacity = 5000

// Ring is a fixed-capacity FIFO of samples, safe for concurrent use.
//
// Every sample gets an absolute position when pushed. Peek reports the
// position of the first sample it returns, and Commit removes up to an
// absolute position. That way a sample dropped by overflow while a batch
// was in flight is never removed twice, and a newer sample is never removed
// in its place.
type Ring struct {
	mu      sync.Mutex
	items   []api.Sample
	head    int   // index of the oldest sample in items
	size    int   // samples held
	first   int64 // absolute position of the oldest sample held
	dropped int64 // samples discarded because the ring was full
}

// New returns an empty ring. Capacity must be positive.
func New(capacity int) *Ring {
	if capacity <= 0 {
		panic("buffer: capacity must be positive")
	}
	return &Ring{items: make([]api.Sample, capacity)}
}

// Push appends samples, dropping the oldest when full. It returns how many
// samples were dropped by this call.
func (r *Ring) Push(samples ...api.Sample) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	capacity := len(r.items)
	dropped := 0
	for _, s := range samples {
		if r.size == capacity {
			r.items[r.head] = api.Sample{}
			r.head = (r.head + 1) % capacity
			r.size--
			r.first++
			dropped++
		}
		r.items[(r.head+r.size)%capacity] = s
		r.size++
	}
	r.dropped += int64(dropped)
	return dropped
}

// Peek returns a copy of up to n of the oldest samples and the absolute
// position of the first one.
func (r *Ring) Peek(n int) ([]api.Sample, int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n > r.size {
		n = r.size
	}
	out := make([]api.Sample, n)
	for i := range n {
		out[i] = r.items[(r.head+i)%len(r.items)]
	}
	return out, r.first
}

// Commit removes every sample before absolute position start+n, typically
// after the batch Peek(n) returned at start was delivered. Samples already
// dropped by overflow are not counted twice; later samples are untouched.
func (r *Ring) Commit(start int64, n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	remove := start + int64(n) - r.first
	if remove <= 0 {
		return
	}
	if remove > int64(r.size) {
		remove = int64(r.size)
	}
	for range remove {
		r.items[r.head] = api.Sample{}
		r.head = (r.head + 1) % len(r.items)
	}
	r.size -= int(remove)
	r.first += remove
}

// Len returns the number of samples held.
func (r *Ring) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.size
}

// Dropped returns the total number of samples discarded on overflow.
func (r *Ring) Dropped() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.dropped
}

// Cap returns the capacity in samples.
func (r *Ring) Cap() int { return len(r.items) }
