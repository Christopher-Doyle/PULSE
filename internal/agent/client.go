package agent

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
)

// ParseServer validates the server origin. Plain http is accepted only for
// a loopback host, so an agent token never crosses a network unencrypted.
// The result has no path, query or credentials.
func ParseServer(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("server must be an origin such as http://127.0.0.1:4320 or https://pulse.example.net")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, fmt.Errorf("server must be an origin only, without credentials, path or query")
	}
	if u.Scheme == "http" && !isLoopback(u.Hostname()) {
		return nil, fmt.Errorf("use https for %s: plain http is only allowed to a loopback address, so the agent token is never sent unencrypted over a network", u.Hostname())
	}
	return &url.URL{Scheme: u.Scheme, Host: u.Host}, nil
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// HTTPError is a non-2xx answer from the server.
type HTTPError struct {
	Status        int
	Code          string
	Message       string
	Fields        []api.FieldError
	CorrelationID string
	RetryAfter    time.Duration
}

func (e *HTTPError) Error() string {
	msg := fmt.Sprintf("server answered %d", e.Status)
	if e.Message != "" {
		msg += ": " + e.Message
	}
	if e.CorrelationID != "" {
		msg += " (correlation " + e.CorrelationID + ")"
	}
	return msg
}

// Kind says what the agent should do about a failed request.
type Kind int

const (
	// Retry later with back-off: network errors, 429, 5xx and anything
	// unexpected.
	Retry Kind = iota
	// Unauthorized: the token was revoked or belongs to another device. Keep
	// buffering and retry slowly; the owner must register the agent again.
	Unauthorized
	// Reject: the server refused this batch's content (400, 413, 422). It
	// will never be accepted, so it is dropped to avoid blocking the queue.
	Reject
)

// Classify maps an error from Client to the agent's response.
func Classify(err error) Kind {
	var he *HTTPError
	if !errors.As(err, &he) {
		return Retry
	}
	switch he.Status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return Unauthorized
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return Reject
	}
	return Retry
}

// Client talks to the server's agent endpoints.
type Client struct {
	base    *url.URL
	token   string
	version string
	http    *http.Client
}

// maxResponse bounds what the agent reads from any response.
const maxResponse = 1 << 20

// NewClient returns a client for server (validated by ParseServer). token
// may be empty for registration.
func NewClient(server, token, version string) (*Client, error) {
	base, err := ParseServer(server)
	if err != nil {
		return nil, err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	tr.MaxIdleConns = 2
	return &Client{base: base, token: token, version: version, http: &http.Client{
		Timeout:   15 * time.Second,
		Transport: tr,
		// Never follow redirects: the bearer token must only ever reach the
		// configured origin.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// Origin returns the server origin.
func (c *Client) Origin() string { return c.base.String() }

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base.String()+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "pulse-agent/"+c.version)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if out == nil {
			return nil
		}
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("unreadable response from %s: %w", path, err)
		}
		return nil
	}
	he := &HTTPError{Status: resp.StatusCode}
	var env api.ErrorResponse
	if json.Unmarshal(data, &env) == nil {
		he.Code, he.Message, he.Fields, he.CorrelationID = env.Error.Code, env.Error.Message, env.Error.Fields, env.Error.CorrelationID
		he.RetryAfter = time.Duration(env.Error.RetryAfterSec) * time.Second
	}
	if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
		he.RetryAfter = time.Duration(s) * time.Second
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		he.Message = "the server redirected the request, which the agent does not follow; check the server URL"
	}
	return he
}

// Register exchanges a single-use registration token for device
// credentials.
func (c *Client) Register(ctx context.Context, req api.RegisterRequest) (api.RegisterResponse, error) {
	var out api.RegisterResponse
	err := c.do(ctx, http.MethodPost, "/api/v1/devices/register", req, &out)
	return out, err
}

// Send delivers one batch.
func (c *Client) Send(ctx context.Context, b api.IngestBatch) (api.IngestResult, error) {
	var out api.IngestResult
	err := c.do(ctx, http.MethodPost, "/api/v1/ingest", b, &out)
	return out, err
}

// Config fetches the agent's settings from the server.
func (c *Client) Config(ctx context.Context) (api.AgentConfig, error) {
	var out api.AgentConfig
	err := c.do(ctx, http.MethodGet, "/api/v1/agent/config", nil, &out)
	return out, err
}
