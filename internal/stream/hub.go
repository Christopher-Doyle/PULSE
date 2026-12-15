// Package stream fans server events out to dashboards over Server-Sent
// Events. Each event ID is "<epoch>-<seq>": the epoch changes when the
// server restarts, so a reconnecting client whose cursor belongs to another
// epoch, or has aged out of the replay ring, is told to resync (refetch its
// snapshot) instead of silently missing events.
package stream

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/httpx"
	"github.com/Christopher-Doyle/PULSE/internal/ids"
)

// Defaults.
const (
	DefaultRingSize   = 2048
	DefaultMaxClients = 32
	// DefaultMaxPerAddress bounds the streams one client address can hold,
	// so a single caller cannot take every slot.
	DefaultMaxPerAddress = 8
	clientBuffer         = 256
	heartbeatEvery       = 15 * time.Second
	writeTimeout         = 10 * time.Second
	retryMillis          = 3000
)

// Resync reasons sent in the resync event payload.
const (
	ResyncUnknownCursor = "cursor_unknown"
	ResyncExpired       = "cursor_expired"
	ResyncSlowClient    = "client_lagging"
)

// Options tune a Hub.
type Options struct {
	RingSize      int
	MaxClients    int
	MaxPerAddress int
	Heartbeat     time.Duration
	Now           func() time.Time
	Log           *slog.Logger
}

// Hub is the event fan-out. It implements server.Live.
type Hub struct {
	opts  Options
	epoch string

	mu      sync.Mutex
	seq     uint64
	ring    []api.Event // oldest first, at most RingSize
	clients map[*client]struct{}
	perAddr map[string]int
}

type client struct {
	addr   string
	ch     chan api.Event
	kicked chan struct{}
	once   sync.Once
}

func (c *client) kick() { c.once.Do(func() { close(c.kicked) }) }

// New creates a hub with a fresh epoch.
func New(opts Options) *Hub {
	if opts.RingSize <= 0 {
		opts.RingSize = DefaultRingSize
	}
	if opts.MaxClients <= 0 {
		opts.MaxClients = DefaultMaxClients
	}
	if opts.MaxPerAddress <= 0 {
		opts.MaxPerAddress = DefaultMaxPerAddress
	}
	if opts.Heartbeat <= 0 {
		opts.Heartbeat = heartbeatEvery
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	return &Hub{opts: opts, epoch: ids.NewUUID()[:8], clients: map[*client]struct{}{}, perAddr: map[string]int{}}
}

func (h *Hub) idOf(seq uint64) string { return h.epoch + "-" + strconv.FormatUint(seq, 10) }

// Cursor is the ID of the newest event (or the epoch's zero cursor). A client
// that reads a snapshot after taking the cursor and then subscribes from it
// sees every event that happened after the snapshot began.
func (h *Hub) Cursor() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.idOf(h.seq)
}

// Clients is the number of connected streams.
func (h *Hub) Clients() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

// QueueDepth is the number of events waiting in client buffers.
func (h *Hub) QueueDepth() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for c := range h.clients {
		n += len(c.ch)
	}
	return n
}

// Publish assigns the event an ID and delivers it. It never blocks: a client
// whose buffer is full is disconnected with a resync so it refetches.
func (h *Hub) Publish(typ, resourceID string, payload any) api.Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seq++
	ev := api.Event{ID: h.idOf(h.seq), Type: typ, OccurredAt: h.opts.Now().UTC(), ResourceID: resourceID, Payload: payload}
	if len(h.ring) == h.opts.RingSize {
		copy(h.ring, h.ring[1:])
		h.ring = h.ring[:len(h.ring)-1]
	}
	h.ring = append(h.ring, ev)
	for c := range h.clients {
		select {
		case c.ch <- ev:
		default:
			c.kick()
			h.removeLocked(c)
		}
	}
	return ev
}

// parseCursor splits an event ID; ok is false for foreign or malformed IDs.
func (h *Hub) parseCursor(id string) (uint64, bool) {
	epoch, n, found := strings.Cut(id, "-")
	if !found || epoch != h.epoch {
		return 0, false
	}
	seq, err := strconv.ParseUint(n, 10, 64)
	if err != nil || seq > h.seq {
		return 0, false
	}
	return seq, true
}

// subscribe registers a client and computes its replay atomically, so no
// event can fall between the replay and the live feed.
func (h *Hub) subscribe(lastID, addr string) (c *client, replay []api.Event, resync string, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.clients) >= h.opts.MaxClients || h.perAddr[addr] >= h.opts.MaxPerAddress {
		e := httpx.Errorf(http.StatusServiceUnavailable, api.CodeUnavailable, "too many live connections")
		e.RetryAfter = 5
		return nil, nil, "", e
	}
	c = &client{addr: addr, ch: make(chan api.Event, clientBuffer), kicked: make(chan struct{})}
	h.clients[c] = struct{}{}
	h.perAddr[addr]++
	if lastID == "" {
		return c, nil, "", nil
	}
	seq, ok := h.parseCursor(lastID)
	if !ok {
		return c, nil, ResyncUnknownCursor, nil
	}
	oldest := h.seq + 1
	if len(h.ring) > 0 {
		oldest = h.seq - uint64(len(h.ring)) + 1
	}
	if seq+1 < oldest {
		return c, nil, ResyncExpired, nil
	}
	start := len(h.ring) - int(h.seq-seq)
	replay = append([]api.Event(nil), h.ring[start:]...)
	return c, replay, "", nil
}

func (h *Hub) unsubscribe(c *client) {
	h.mu.Lock()
	h.removeLocked(c)
	h.mu.Unlock()
}

// removeLocked forgets a client once; h.mu must be held.
func (h *Hub) removeLocked(c *client) {
	if _, ok := h.clients[c]; !ok {
		return
	}
	delete(h.clients, c)
	if h.perAddr[c.addr]--; h.perAddr[c.addr] <= 0 {
		delete(h.perAddr, c.addr)
	}
}

// ServeHTTP streams events with no validity re-check; see Serve.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.Serve(w, r, nil) }

// Serve streams events. The cursor comes from the Last-Event-ID header
// (sent by browsers on reconnect) or the last_event_id query parameter.
// stillValid, if set, is asked at every heartbeat whether the caller may
// keep listening (for example, that its session has not ended); the stream
// closes when it says no.
func (h *Hub) Serve(w http.ResponseWriter, r *http.Request, stillValid func() bool) {
	lastID := r.Header.Get("Last-Event-ID")
	if lastID == "" {
		lastID = r.URL.Query().Get("last_event_id")
	}
	if len(lastID) > 64 {
		lastID = "invalid"
	}
	c, replay, resync, err := h.subscribe(lastID, httpx.ClientIP(r))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	defer h.unsubscribe(c)

	rc := http.NewResponseController(w)
	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream")
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	write := func(chunk string) error {
		_ = rc.SetWriteDeadline(time.Now().Add(writeTimeout))
		if _, err := fmt.Fprint(w, chunk); err != nil {
			return err
		}
		return rc.Flush()
	}
	send := func(ev api.Event) error {
		data, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		return write("id: " + ev.ID + "\nevent: " + ev.Type + "\ndata: " + string(data) + "\n\n")
	}
	sendResync := func(reason string) error {
		ev := api.Event{ID: h.Cursor(), Type: api.EventResync, OccurredAt: h.opts.Now().UTC(), Payload: map[string]string{"reason": reason}}
		return send(ev)
	}

	if err := write("retry: " + strconv.Itoa(retryMillis) + "\n\n"); err != nil {
		return
	}
	if resync != "" {
		if sendResync(resync) != nil {
			return
		}
	}
	for _, ev := range replay {
		if send(ev) != nil {
			return
		}
	}

	ctx := r.Context()
	tick := time.NewTicker(h.opts.Heartbeat)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.kicked:
			// Deliver what is buffered, then ask the client to refetch.
		drain:
			for {
				select {
				case ev := <-c.ch:
					if send(ev) != nil {
						return
					}
				default:
					break drain
				}
			}
			_ = sendResync(ResyncSlowClient)
			return
		case ev := <-c.ch:
			if send(ev) != nil {
				return
			}
		case <-tick.C:
			if stillValid != nil && !stillValid() {
				return
			}
			if write(": keep-alive\n\n") != nil {
				return
			}
		}
	}
}
