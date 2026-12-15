package stream

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
)

type sseEvent struct {
	ID, Type string
	Data     api.Event
}

// sseReader reads events from a live response, skipping comments.
type sseReader struct {
	t    *testing.T
	sc   *bufio.Scanner
	body io.Closer
}

func open(t *testing.T, url, lastID string) (*sseReader, *http.Response) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return &sseReader{t: t, sc: bufio.NewScanner(resp.Body), body: resp.Body}, resp
}

func (r *sseReader) next() (sseEvent, bool) {
	r.t.Helper()
	var ev sseEvent
	for r.sc.Scan() {
		line := r.sc.Text()
		switch {
		case line == "":
			if ev.Type != "" {
				return ev, true
			}
		case strings.HasPrefix(line, "id: "):
			ev.ID = strings.TrimPrefix(line, "id: ")
		case strings.HasPrefix(line, "event: "):
			ev.Type = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev.Data); err != nil {
				r.t.Fatal(err)
			}
		}
	}
	return ev, false
}

// newHub starts a hub behind a test server. The server is closed in a
// cleanup registered before any stream is opened, so stream bodies (closed
// in later-registered cleanups) are released first and Close does not wait
// on open handlers.
func newHub(t *testing.T, opts Options) (*Hub, *httptest.Server) {
	opts.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	h := New(opts)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return h, srv
}

// waitClients waits until the hub has n subscribers (subscription happens
// on the server goroutine after the response headers are sent).
func waitClients(t *testing.T, h *Hub, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for h.Clients() != n {
		if time.Now().After(deadline) {
			t.Fatalf("clients = %d, want %d", h.Clients(), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestLiveEventsAndReplayFromCursor(t *testing.T) {
	h, srv := newHub(t, Options{})
	r, resp := open(t, srv.URL, "")
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	waitClients(t, h, 1)
	first := h.Publish(api.EventSamples, "dev-1", map[string]int{"n": 1})
	ev, ok := r.next()
	if !ok || ev.ID != first.ID || ev.Type != api.EventSamples || ev.Data.ResourceID != "dev-1" {
		t.Fatalf("event = %+v", ev)
	}

	// A client reconnecting from the first event gets only what followed.
	h.Publish(api.EventSamples, "dev-1", 2)
	h.Publish(api.EventDeviceStatus, "dev-2", 3)
	r2, _ := open(t, srv.URL, first.ID)
	for _, want := range []string{api.EventSamples, api.EventDeviceStatus} {
		ev, ok := r2.next()
		if !ok || ev.Type != want {
			t.Fatalf("replay got %+v, want %s", ev, want)
		}
	}
	// The query parameter works too (initial EventSource connect cannot set headers).
	r3, _ := open(t, srv.URL+"?last_event_id="+h.Cursor(), "")
	waitClients(t, h, 3)
	h.Publish(api.EventSamples, "dev-3", 4)
	if ev, ok := r3.next(); !ok || ev.Data.ResourceID != "dev-3" {
		t.Fatalf("after cursor got %+v", ev)
	}
}

func TestUnknownOrExpiredCursorAsksForResync(t *testing.T) {
	h, srv := newHub(t, Options{RingSize: 4})
	old := h.Publish(api.EventSamples, "a", nil)
	for i := range 6 {
		h.Publish(api.EventSamples, fmt.Sprint(i), nil)
	}
	cases := map[string]string{
		old.ID:              ResyncExpired,
		"deadbeef-1":        ResyncUnknownCursor, // another server epoch
		"garbage":           ResyncUnknownCursor,
		h.epoch + "-999999": ResyncUnknownCursor, // from the future
	}
	for cursor, reason := range cases {
		r, _ := open(t, srv.URL, cursor)
		ev, ok := r.next()
		if !ok || ev.Type != api.EventResync {
			t.Fatalf("cursor %q: got %+v", cursor, ev)
		}
		if p, _ := ev.Data.Payload.(map[string]any); p["reason"] != reason {
			t.Fatalf("cursor %q: reason %v, want %s", cursor, p["reason"], reason)
		}
		if ev.ID != h.Cursor() {
			t.Fatalf("resync should carry the current cursor, got %s", ev.ID)
		}
	}
}

func TestClientCapRefusesExtraStreams(t *testing.T) {
	h, srv := newHub(t, Options{MaxClients: 2})
	open(t, srv.URL, "")
	open(t, srv.URL, "")
	waitClients(t, h, 2)
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestSlowClientIsDroppedWithResync(t *testing.T) {
	h := New(Options{Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	c, _, _, err := h.subscribe("", "192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	for range clientBuffer + 1 {
		h.Publish(api.EventSamples, "x", nil)
	}
	select {
	case <-c.kicked:
	default:
		t.Fatal("client with a full buffer should be kicked")
	}
	if h.Clients() != 0 {
		t.Fatal("kicked client should be removed")
	}
	// Publishing never blocks on the dropped client.
	done := make(chan struct{})
	go func() { h.Publish(api.EventSamples, "y", nil); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("publish blocked")
	}
}

func TestStreamEndsWithRequestContext(t *testing.T) {
	h := New(Options{Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest("GET", "/", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { h.ServeHTTP(rec, req); close(done) }()
	waitClients(t, h, 1)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("stream did not end")
	}
	if h.Clients() != 0 {
		t.Fatal("client not unsubscribed")
	}
}

// One address cannot hold every stream slot; slots come back when its
// streams end, including streams dropped for being too slow.
func TestStreamsAreCappedPerAddress(t *testing.T) {
	h := New(Options{MaxPerAddress: 2, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	a1, _, _, err1 := h.subscribe("", "192.0.2.1")
	_, _, _, err2 := h.subscribe("", "192.0.2.1")
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	if _, _, _, err := h.subscribe("", "192.0.2.1"); err == nil {
		t.Fatal("a third stream from one address was accepted")
	}
	if _, _, _, err := h.subscribe("", "198.51.100.1"); err != nil {
		t.Fatalf("another address was refused: %v", err)
	}
	h.unsubscribe(a1)
	h.unsubscribe(a1) // twice is harmless
	if _, _, _, err := h.subscribe("", "192.0.2.1"); err != nil {
		t.Fatalf("slot not returned: %v", err)
	}
	// Overflow every client: the dropped ones free their slots.
	for range clientBuffer + 1 {
		h.Publish(api.EventSamples, "x", nil)
	}
	h.mu.Lock()
	n := len(h.perAddr)
	h.mu.Unlock()
	if h.Clients() != 0 || n != 0 {
		t.Fatalf("after dropping slow clients: %d clients, %d addresses counted", h.Clients(), n)
	}
}

// The stream asks at every heartbeat whether it may continue, so a session
// that ends (sign-out, owner reset) stops receiving events.
func TestStreamEndsWhenNoLongerValid(t *testing.T) {
	h := New(Options{Heartbeat: 10 * time.Millisecond, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	var valid atomic.Bool
	valid.Store(true)
	req := httptest.NewRequest("GET", "/", nil)
	done := make(chan struct{})
	go func() { h.Serve(httptest.NewRecorder(), req, valid.Load); close(done) }()
	waitClients(t, h, 1)
	select {
	case <-done:
		t.Fatal("stream ended while still valid")
	case <-time.After(60 * time.Millisecond):
	}
	valid.Store(false)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("stream kept running after it stopped being valid")
	}
	if h.Clients() != 0 {
		t.Fatal("client not unsubscribed")
	}
}
