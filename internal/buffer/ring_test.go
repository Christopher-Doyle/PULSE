package buffer

import (
	"sync"
	"testing"

	"github.com/Christopher-Doyle/PULSE/internal/api"
)

func s(seq int64) api.Sample { return api.Sample{Name: "cpu.utilisation", Seq: seq} }

func seqs(samples []api.Sample) []int64 {
	out := make([]int64, len(samples))
	for i, x := range samples {
		out[i] = x.Seq
	}
	return out
}

func equal(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestFIFOAndCommit(t *testing.T) {
	r := New[api.Sample](4)
	r.Push(s(1), s(2), s(3))
	got, start := r.Peek(2)
	if !equal(seqs(got), []int64{1, 2}) || start != 0 {
		t.Fatalf("peek = %v at %d", seqs(got), start)
	}
	r.Commit(start, len(got))
	if got, _ := r.Peek(10); !equal(seqs(got), []int64{3}) {
		t.Fatalf("after commit = %v", seqs(got))
	}
	if r.Len() != 1 || r.Dropped() != 0 {
		t.Fatalf("len %d dropped %d", r.Len(), r.Dropped())
	}
}

func TestOverflowDropsOldestAndCounts(t *testing.T) {
	r := New[api.Sample](3)
	if d := r.Push(s(1), s(2), s(3), s(4), s(5)); d != 2 {
		t.Fatalf("dropped by push = %d", d)
	}
	got, _ := r.Peek(10)
	if !equal(seqs(got), []int64{3, 4, 5}) {
		t.Fatalf("held = %v", seqs(got))
	}
	if r.Dropped() != 2 || r.Len() != 3 {
		t.Fatalf("dropped %d len %d", r.Dropped(), r.Len())
	}
}

// A batch is in flight while an outage fills the ring: the overflow drops
// part of the batch. Committing it must remove only what is left of it.
func TestCommitAfterOverflowRemovesOnlyTheSentRemainder(t *testing.T) {
	r := New[api.Sample](4)
	r.Push(s(1), s(2), s(3), s(4))
	batch, start := r.Peek(3) // 1, 2, 3 in flight
	r.Push(s(5), s(6))        // drops 1 and 2
	r.Commit(start, len(batch))
	got, _ := r.Peek(10)
	if !equal(seqs(got), []int64{4, 5, 6}) {
		t.Fatalf("held = %v; want 4 5 6", seqs(got))
	}
}

// If the whole batch was dropped meanwhile, the commit is a no-op.
func TestCommitOfAFullyDroppedBatchKeepsNewerSamples(t *testing.T) {
	r := New[api.Sample](2)
	r.Push(s(1), s(2))
	batch, start := r.Peek(2)
	r.Push(s(3), s(4))
	r.Commit(start, len(batch))
	if got, _ := r.Peek(10); !equal(seqs(got), []int64{3, 4}) {
		t.Fatalf("held = %v", seqs(got))
	}
	r.Commit(start, len(batch)) // repeated commit is harmless
	if r.Len() != 2 {
		t.Fatalf("len %d", r.Len())
	}
}

func TestWrapAroundKeepsOrder(t *testing.T) {
	r := New[api.Sample](3)
	var next int64
	for range 10 {
		next++
		r.Push(s(next))
		got, start := r.Peek(1)
		r.Commit(start, len(got))
	}
	r.Push(s(11), s(12))
	if got, _ := r.Peek(5); !equal(seqs(got), []int64{11, 12}) {
		t.Fatalf("held = %v", seqs(got))
	}
}

func TestBoundedAtTheSpecifiedCapacity(t *testing.T) {
	r := New[api.Sample](DefaultCapacity)
	for i := range int64(DefaultCapacity + 250) {
		r.Push(s(i))
	}
	if r.Len() != DefaultCapacity || r.Dropped() != 250 {
		t.Fatalf("len %d dropped %d", r.Len(), r.Dropped())
	}
	if got, _ := r.Peek(1); got[0].Seq != 250 {
		t.Fatalf("oldest = %d", got[0].Seq)
	}
}

func TestConcurrentPushAndCommit(t *testing.T) {
	r := New[api.Sample](100)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := range int64(5000) {
			r.Push(s(i))
		}
	}()
	go func() {
		defer wg.Done()
		for range 2000 {
			b, start := r.Peek(7)
			r.Commit(start, len(b))
		}
	}()
	wg.Wait()
	if r.Len() > r.Cap() {
		t.Fatalf("len %d exceeds cap", r.Len())
	}
	// Order is preserved: what remains is strictly increasing.
	got, _ := r.Peek(r.Len())
	for i := 1; i < len(got); i++ {
		if got[i].Seq <= got[i-1].Seq {
			t.Fatalf("order broken at %d: %v", i, seqs(got))
		}
	}
}
