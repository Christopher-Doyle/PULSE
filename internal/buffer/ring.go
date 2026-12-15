// Package buffer holds the agent's bounded queues (PU-N02): samples, and
// service-check results. When the server is unreachable items accumulate
// here; once a queue is full the oldest are dropped first and counted, so
// memory stays bounded however long an outage lasts.
package buffer

import "sync"

// DefaultCapacity is the specified ring size in samples.
const DefaultCapacity = 5000

// Ring is a fixed-capacity FIFO, safe for concurrent use.
//
// Every item gets an absolute position when pushed. Peek reports the
// position of the first item it returns, and Commit removes up to an
// absolute position. That way an item dropped by overflow while a batch
// was in flight is never removed twice, and a newer item is never removed
// in its place.
type Ring[T any] struct {
	mu      sync.Mutex
	items   []T
	head    int   // index of the oldest sample in items
	size    int   // samples held
	first   int64 // absolute position of the oldest sample held
	dropped int64 // samples discarded because the ring was full
}

// New returns an empty ring. Capacity must be positive.
func New[T any](capacity int) *Ring[T] {
	if capacity <= 0 {
		panic("buffer: capacity must be positive")
	}
	return &Ring[T]{items: make([]T, capacity)}
}

// Push appends items, dropping the oldest when full. It returns how many
// items were dropped by this call.
func (r *Ring[T]) Push(items ...T) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	capacity := len(r.items)
	dropped := 0
	var zero T
	for _, s := range items {
		if r.size == capacity {
			r.items[r.head] = zero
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
func (r *Ring[T]) Peek(n int) ([]T, int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n > r.size {
		n = r.size
	}
	out := make([]T, n)
	for i := range n {
		out[i] = r.items[(r.head+i)%len(r.items)]
	}
	return out, r.first
}

// Commit removes every sample before absolute position start+n, typically
// after the batch Peek(n) returned at start was delivered. Items already
// dropped by overflow are not counted twice; later samples are untouched.
func (r *Ring[T]) Commit(start int64, n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	remove := start + int64(n) - r.first
	if remove <= 0 {
		return
	}
	if remove > int64(r.size) {
		remove = int64(r.size)
	}
	var zero T
	for range remove {
		r.items[r.head] = zero
		r.head = (r.head + 1) % len(r.items)
	}
	r.size -= int(remove)
	r.first += remove
}

// Len returns the number of samples held.
func (r *Ring[T]) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.size
}

// Dropped returns the total number of samples discarded on overflow.
func (r *Ring[T]) Dropped() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.dropped
}

// Cap returns the capacity in samples.
func (r *Ring[T]) Cap() int { return len(r.items) }
