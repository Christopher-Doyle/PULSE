package health

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAddressAllowed(t *testing.T) {
	cases := []struct {
		addr          string
		public, local bool // allowed without / with allow_local
	}{
		{"8.8.8.8", true, true},
		{"2001:4860:4860::8888", true, true},
		{"127.0.0.1", false, true},
		{"::1", false, true},
		{"10.1.2.3", false, true},
		{"172.16.0.9", false, true},
		{"192.168.1.20", false, true},
		{"100.64.0.1", false, true},
		{"fc00::1", false, true},
		{"::ffff:127.0.0.1", false, true}, // IPv4-mapped loopback
		{"169.254.169.254", false, false}, // cloud metadata
		{"::ffff:169.254.169.254", false, false},
		{"fd00:ec2::254", false, false}, // AWS IPv6 metadata
		{"169.254.10.10", false, false},
		{"fe80::1", false, false},
		{"0.0.0.0", false, false},
		{"0.1.2.3", false, false},
		{"::", false, false},
		{"224.0.0.1", false, false},
		{"ff02::1", false, false},
		{"255.255.255.255", false, false},
		// IPv6 spellings of IPv4 addresses are judged by the IPv4 address.
		{"64:ff9b::8.8.8.8", true, true},
		{"64:ff9b::127.0.0.1", false, true},
		{"64:ff9b::a9fe:a9fe", false, false}, // NAT64 of 169.254.169.254
		{"2002:a9fe:a9fe::1", false, false},  // 6to4 of 169.254.169.254
		{"2002:0a00:0001::1", false, true},   // 6to4 of 10.0.0.1
		{"2002:0808:0808::1", true, true},    // 6to4 of 8.8.8.8
		{"64:ff9b:1::a00:1", false, false},   // local-use NAT64
		{"::a9fe:a9fe", false, false},        // IPv4-compatible
		{"::127.0.0.1", false, false},
		{"2001:0:4136:e378::1", false, false}, // Teredo
		{"fec0::1", false, true},              // site-local
		// Metadata, reserved, documentation and benchmarking space.
		{"100.100.100.200", false, false}, // Alibaba Cloud metadata
		{"192.0.0.192", false, false},
		{"192.0.2.10", false, false},
		{"198.18.0.1", false, false},
		{"198.51.100.7", false, false},
		{"203.0.113.9", false, false},
		{"240.0.0.1", false, false},
		{"2001:db8::1", false, false},
	}
	for _, c := range cases {
		a := netip.MustParseAddr(c.addr)
		if got := AddressAllowed(a, false); got != c.public {
			t.Errorf("%s without allow_local = %v; want %v", c.addr, got, c.public)
		}
		if got := AddressAllowed(a, true); got != c.local {
			t.Errorf("%s with allow_local = %v; want %v", c.addr, got, c.local)
		}
	}
}

func TestNormalize(t *testing.T) {
	cases := map[string]string{
		"HTTP://Example.COM":                 "http://example.com/",
		"https://example.com:443/health":     "https://example.com/health",
		"http://example.com:80/":             "http://example.com/",
		"http://127.0.0.1:8080/ready?full=1": "http://127.0.0.1:8080/ready?full=1",
		"http://[::1]:9000/x":                "http://[::1]:9000/x",
		" https://example.com/a%20b ":        "https://example.com/a%20b",
	}
	for in, want := range cases {
		if got, err := Normalize(in); err != nil || got != want {
			t.Errorf("Normalize(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"ftp://example.com", "http://user:pw@example.com/", "http:///path", "https://example.com/#frag", "file:///etc/passwd", "javascript:alert(1)"} {
		if _, err := Normalize(bad); err == nil {
			t.Errorf("Normalize(%q) accepted", bad)
		}
	}
}

type hits struct{ n atomic.Int32 }

func (h *hits) handler(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h.n.Add(1)
		fn(w, r)
	}
}

func allowAll(string) bool { return true }

func TestLocalTargetsNeedAllowLocalAndAreBlockedBeforeConnecting(t *testing.T) {
	var h hits
	srv := httptest.NewServer(h.handler(func(w http.ResponseWriter, _ *http.Request) {}))
	defer srv.Close()
	p := NewProber(allowAll)
	r := p.Probe(context.Background(), Target{URL: srv.URL, Timeout: time.Second})
	if r.Success || r.Error != ErrBlocked || h.n.Load() != 0 {
		t.Fatalf("loopback without allow_local = %+v, hits %d", r, h.n.Load())
	}
	// A host name that resolves to loopback is refused the same way: the
	// check runs on the dialled address, not on the name.
	byName := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	if r := p.Probe(context.Background(), Target{URL: byName, Timeout: time.Second}); r.Error != ErrBlocked {
		t.Fatalf("localhost by name = %+v", r)
	}
	r = p.Probe(context.Background(), Target{URL: srv.URL, Timeout: time.Second, AllowLocal: true})
	if !r.Success || *r.StatusCode != 200 || r.Latency == nil || h.n.Load() != 1 {
		t.Fatalf("allowed local probe = %+v", r)
	}
}

func TestOnlyAllowlistedURLsAreProbed(t *testing.T) {
	var h hits
	srv := httptest.NewServer(h.handler(func(w http.ResponseWriter, _ *http.Request) {}))
	defer srv.Close()
	allowed, _ := Normalize(srv.URL + "/health")
	p := NewProber(func(n string) bool { return n == allowed })
	if r := p.Probe(context.Background(), Target{URL: srv.URL + "/other", Timeout: time.Second, AllowLocal: true}); r.Error != ErrNotAllowlisted {
		t.Fatalf("unlisted = %+v", r)
	}
	if h.n.Load() != 0 {
		t.Fatal("an unlisted URL was requested")
	}
	if r := p.Probe(context.Background(), Target{URL: srv.URL + "/health", Timeout: time.Second, AllowLocal: true}); !r.Success {
		t.Fatalf("listed = %+v", r)
	}
	if r := (&Prober{}).Probe(context.Background(), Target{URL: srv.URL, AllowLocal: true}); r.Error != ErrNotAllowlisted {
		t.Fatalf("no allowlist = %+v", r)
	}
}

func TestRedirectsOnlyToAllowlistedURLsAndWithoutCookies(t *testing.T) {
	var secret hits
	var gotCookie, gotAuth atomic.Value
	mux := http.NewServeMux()
	mux.HandleFunc("/start", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "abc"})
		http.Redirect(w, r, "/ok", http.StatusFound)
	})
	mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) {
		gotCookie.Store(r.Header.Get("Cookie"))
		gotAuth.Store(r.Header.Get("Authorization"))
	})
	mux.HandleFunc("/away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/secret", http.StatusFound)
	})
	mux.HandleFunc("/secret", secret.handler(func(http.ResponseWriter, *http.Request) {}))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	list := map[string]bool{}
	for _, p := range []string{"/start", "/ok", "/away"} {
		n, _ := Normalize(srv.URL + p)
		list[n] = true
	}
	p := NewProber(func(n string) bool { return list[n] })

	r := p.Probe(context.Background(), Target{URL: srv.URL + "/start", Timeout: time.Second, AllowLocal: true})
	if !r.Success {
		t.Fatalf("allowlisted redirect = %+v", r)
	}
	if gotCookie.Load() != "" || gotAuth.Load() != "" {
		t.Fatalf("credentials carried over: cookie %q auth %q", gotCookie.Load(), gotAuth.Load())
	}
	r = p.Probe(context.Background(), Target{URL: srv.URL + "/away", Timeout: time.Second, AllowLocal: true})
	if r.Error != ErrRedirectBlocked || secret.n.Load() != 0 {
		t.Fatalf("redirect off the allowlist = %+v, secret hits %d", r, secret.n.Load())
	}
}

func TestFailuresAreCategorised(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	})
	mux.HandleFunc("/down", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
	mux.HandleFunc("/big", func(w http.ResponseWriter, _ *http.Request) {
		chunk := []byte(strings.Repeat("x", 1<<16))
		for range 200 { // 12.5 MiB; only the first 64 KiB is read
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	p := NewProber(allowAll)
	ctx := context.Background()

	start := time.Now()
	if r := p.Probe(ctx, Target{URL: srv.URL + "/slow", Timeout: 200 * time.Millisecond, AllowLocal: true}); r.Error != ErrTimeout {
		t.Fatalf("slow = %+v", r)
	}
	if time.Since(start) > time.Second {
		t.Fatal("the timeout was not enforced")
	}
	if r := p.Probe(ctx, Target{URL: srv.URL + "/down", Timeout: time.Second, AllowLocal: true}); r.Success || r.Error != ErrHTTPStatus || *r.StatusCode != 503 {
		t.Fatalf("503 = %+v", r)
	}
	if r := p.Probe(ctx, Target{URL: srv.URL + "/big", Timeout: 2 * time.Second, AllowLocal: true}); !r.Success {
		t.Fatalf("big body = %+v", r)
	}
	// A closed port on loopback.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	if r := p.Probe(ctx, Target{URL: "http://" + addr + "/", Timeout: time.Second, AllowLocal: true}); r.Error != ErrRefused {
		t.Fatalf("closed port = %+v", r)
	}
	if r := p.Probe(ctx, Target{URL: "http://no-such-host.invalid/", Timeout: time.Second}); r.Error != ErrDNS {
		t.Fatalf("unknown host = %+v", r)
	}
	if r := p.Probe(ctx, Target{URL: "gopher://x/"}); r.Error != ErrInvalidURL {
		t.Fatalf("bad scheme = %+v", r)
	}
}

func TestMetadataAddressIsRefusedEvenWhenMarkedLocal(t *testing.T) {
	p := NewProber(allowAll)
	r := p.Probe(context.Background(), Target{URL: "http://169.254.169.254/latest/meta-data/", Timeout: 500 * time.Millisecond, AllowLocal: true})
	if r.Error != ErrBlocked {
		t.Fatalf("metadata = %+v", r)
	}
}
