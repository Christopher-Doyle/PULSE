package ratelimit

import (
	"fmt"
	"testing"
	"time"
)

func TestBurstThenRefill(t *testing.T) {
	now := time.Unix(0, 0)
	l := New(1, 3, 10).WithClock(func() time.Time { return now })
	for i := 0; i < 3; i++ {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("request %d within burst denied", i)
		}
	}
	ok, wait := l.Allow("a")
	if ok || wait <= 0 || wait > time.Second {
		t.Fatalf("4th request ok=%v wait=%v", ok, wait)
	}
	now = now.Add(1100 * time.Millisecond)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("token not refilled after 1.1 s")
	}
	if ok, _ := l.Allow("b"); !ok {
		t.Fatal("keys must be independent")
	}
}

func TestKeysAreBounded(t *testing.T) {
	now := time.Unix(0, 0)
	l := New(1, 1, 5).WithClock(func() time.Time { return now })
	for i := 0; i < 100; i++ {
		now = now.Add(time.Millisecond)
		l.Allow(fmt.Sprint(i))
	}
	if len(l.buckets) != 5 {
		t.Fatalf("buckets = %d, want 5", len(l.buckets))
	}
}

func TestResetAndRetrySeconds(t *testing.T) {
	l := New(0.1, 1, 10)
	l.Allow("k")
	if ok, _ := l.Allow("k"); ok {
		t.Fatal("second request should be denied")
	}
	l.Reset("k")
	if ok, _ := l.Allow("k"); !ok {
		t.Fatal("reset should restore the burst")
	}
	if RetrySeconds(10*time.Millisecond) != 1 || RetrySeconds(2100*time.Millisecond) != 3 {
		t.Fatal("RetrySeconds rounding")
	}
}
