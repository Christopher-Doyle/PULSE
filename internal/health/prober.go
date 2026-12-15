// Package health probes HTTP health endpoints on behalf of the agent
// without becoming a request-forgery tool. Every safeguard is enforced at
// the point it matters:
//
//   - only http and https URLs without embedded credentials are probed;
//   - the address actually dialled is checked after DNS resolution, so a
//     name that re-resolves to an internal address (DNS rebinding) is
//     refused;
//   - loopback, private and shared address space is refused unless the
//     target is explicitly marked local; link-local (including cloud
//     metadata services), unspecified and multicast addresses are always
//     refused;
//   - proxies are never used, so the address check cannot be bypassed;
//   - redirects are followed only to URLs that are themselves allowed;
//   - every probe has a hard timeout, reads at most a small part of the
//     body and never sends cookies, credentials or custom headers.
package health

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// Limits.
const (
	MinTimeout    = 100 * time.Millisecond
	MaxTimeout    = 10 * time.Second
	maxBodyRead   = 64 << 10
	maxRedirects  = 3
	userAgentName = "pulse-agent-healthcheck"
)

// Error categories reported with failed probes.
const (
	ErrTimeout         = "timeout"
	ErrRefused         = "refused"
	ErrDNS             = "dns"
	ErrBlocked         = "blocked"
	ErrTLS             = "tls"
	ErrRedirectBlocked = "redirect_blocked"
	ErrHTTPStatus      = "http_status"
	ErrNotAllowlisted  = "not_allowlisted"
	ErrInvalidURL      = "invalid_url"
	ErrOther           = "error"
)

// ValidateURL checks the shape of a probe URL: http or https, a host, and
// no credentials or fragment. It does not resolve anything.
func ValidateURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("is not a valid URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("must use http or https")
	}
	if u.Host == "" || u.Hostname() == "" {
		return nil, errors.New("must include a host")
	}
	if u.User != nil {
		return nil, errors.New("must not contain credentials")
	}
	if u.Fragment != "" {
		return nil, errors.New("must not contain a fragment")
	}
	if len(raw) > 2048 {
		return nil, errors.New("must be at most 2048 characters")
	}
	return u, nil
}

// Normalize returns the canonical form used to compare a URL with the
// allowlist: lower-case scheme and host, default port removed, empty path
// as "/". Query strings are kept and compared exactly.
func Normalize(raw string) (string, error) {
	u, err := ValidateURL(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	out := u.Scheme + "://" + host + path
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}
	return out, nil
}

var (
	cgnat     = netip.MustParsePrefix("100.64.0.0/10")
	thisNet   = netip.MustParsePrefix("0.0.0.0/8")
	metadata6 = netip.MustParseAddr("fd00:ec2::254")
)

// AddressAllowed decides whether a resolved address may be dialled.
// allowLocal opens loopback, private (RFC 1918 and fc00::/7) and shared
// (100.64.0.0/10) space; nothing opens link-local, metadata, unspecified,
// multicast or broadcast addresses.
func AddressAllowed(a netip.Addr, allowLocal bool) bool {
	a = a.Unmap()
	switch {
	case !a.IsValid(), a.IsUnspecified(), a.IsMulticast(), a.IsLinkLocalUnicast(),
		a.IsLinkLocalMulticast(), a.IsInterfaceLocalMulticast(), thisNet.Contains(a),
		a == netip.AddrFrom4([4]byte{255, 255, 255, 255}), a == metadata6:
		return false
	case a.IsLoopback(), a.IsPrivate(), cgnat.Contains(a):
		return allowLocal
	}
	return a.IsGlobalUnicast()
}

// Target is one probe request.
type Target struct {
	URL        string
	Timeout    time.Duration
	AllowLocal bool
}

// Result is the outcome of one probe.
type Result struct {
	Success    bool
	StatusCode *int
	Latency    *time.Duration
	Error      string // one of the Err* categories, empty on success
}

// Prober runs probes. Allowed reports whether a URL (normalised) is on the
// agent's local allowlist; it is consulted for the target and for every
// redirect.
type Prober struct {
	Allowed  func(normalized string) bool
	resolver *net.Resolver
}

// NewProber returns a prober that consults allowed.
func NewProber(allowed func(string) bool) *Prober {
	return &Prober{Allowed: allowed, resolver: net.DefaultResolver}
}

var errBlockedAddress = errors.New("destination address is not allowed")

func (p *Prober) client(t Target) *http.Client {
	dialer := &net.Dialer{
		Timeout:  t.Timeout,
		Resolver: p.resolver,
		// Control runs for the address actually being connected to, after
		// name resolution, so it also covers names that resolve
		// differently each time.
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !AddressAllowed(ap.Addr(), t.AllowLocal) {
				return errBlockedAddress
			}
			return nil
		},
	}
	tr := &http.Transport{
		Proxy:                  nil, // a proxy would bypass the address check
		DialContext:            dialer.DialContext,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:    t.Timeout,
		ResponseHeaderTimeout:  t.Timeout,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 64 << 10,
	}
	return &http.Client{
		Timeout:   t.Timeout,
		Transport: tr,
		Jar:       nil, // never store or send cookies
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errRedirect
			}
			n, err := Normalize(req.URL.String())
			if err != nil || !p.Allowed(n) {
				return errRedirect
			}
			// Do not carry anything over from the previous request.
			req.Header = http.Header{"User-Agent": {userAgentName}}
			return nil
		},
	}
}

var errRedirect = errors.New("redirect to a URL that is not allowlisted")

// Probe runs one GET against the target. 2xx counts as success; any other
// final status is a failure with its status code.
func (p *Prober) Probe(ctx context.Context, t Target) Result {
	if t.Timeout < MinTimeout {
		t.Timeout = MinTimeout
	}
	if t.Timeout > MaxTimeout {
		t.Timeout = MaxTimeout
	}
	n, err := Normalize(t.URL)
	if err != nil {
		return Result{Error: ErrInvalidURL}
	}
	if p.Allowed == nil || !p.Allowed(n) {
		return Result{Error: ErrNotAllowlisted}
	}
	ctx, cancel := context.WithTimeout(ctx, t.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.URL, nil)
	if err != nil {
		return Result{Error: ErrInvalidURL}
	}
	req.Header = http.Header{"User-Agent": {userAgentName}}
	start := time.Now()
	resp, err := p.client(t).Do(req)
	if err != nil {
		return Result{Error: classify(err)}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBodyRead))
	lat := time.Since(start)
	code := resp.StatusCode
	r := Result{StatusCode: &code, Latency: &lat}
	if code >= 200 && code < 300 {
		r.Success = true
	} else {
		r.Error = ErrHTTPStatus
	}
	return r
}

func classify(err error) string {
	var dnsErr *net.DNSError
	var certErr *tls.CertificateVerificationError
	var recErr tls.RecordHeaderError
	switch {
	case errors.Is(err, errRedirect):
		return ErrRedirectBlocked
	case errors.Is(err, errBlockedAddress):
		return ErrBlocked
	case errors.Is(err, context.DeadlineExceeded), isTimeout(err):
		return ErrTimeout
	case errors.As(err, &dnsErr):
		return ErrDNS
	case errors.As(err, &certErr), errors.As(err, &recErr), strings.Contains(err.Error(), "tls:"):
		return ErrTLS
	case errors.Is(err, syscall.ECONNREFUSED), strings.Contains(strings.ToLower(err.Error()), "refused"):
		return ErrRefused
	}
	return ErrOther
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// String describes a result for logs.
func (r Result) String() string {
	if r.Success {
		return fmt.Sprintf("ok %d in %s", *r.StatusCode, r.Latency.Round(time.Millisecond))
	}
	if r.StatusCode != nil {
		return fmt.Sprintf("%s %d", r.Error, *r.StatusCode)
	}
	return r.Error
}
