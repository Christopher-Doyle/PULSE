package httpx

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Christopher-Doyle/PULSE/internal/api"
)

type payload struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func decode(t *testing.T, body, ct string, max int64) (payload, error) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	if ct != "" {
		r.Header.Set("Content-Type", ct)
	}
	var p payload
	err := DecodeJSON(httptest.NewRecorder(), r, max, &p)
	return p, err
}

func status(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

func TestDecodeJSON(t *testing.T) {
	cases := []struct {
		name, body, ct string
		max            int64
		want           int
	}{
		{"valid", `{"name":"a","count":2}`, "application/json", 1024, 0},
		{"unknown field (mass assignment)", `{"name":"a","is_admin":true}`, "application/json", 1024, 400},
		{"wrong type", `{"count":"two"}`, "application/json", 1024, 400},
		{"trailing object", `{"name":"a"}{"name":"b"}`, "application/json", 1024, 400},
		{"empty", ``, "application/json", 1024, 400},
		{"malformed", `{"name":`, "application/json", 1024, 400},
		{"too large", `{"name":"` + strings.Repeat("x", 200) + `"}`, "application/json", 64, 413},
		{"wrong content type", `{"name":"a"}`, "text/plain", 1024, 415},
		{"array not object", `[1,2]`, "application/json", 1024, 400},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := decode(t, c.body, c.ct, c.max)
			if got := status(err); got != c.want {
				t.Fatalf("status = %d (%v), want %d", got, err, c.want)
			}
		})
	}
}

func TestWriteErrorHidesInternalDetails(t *testing.T) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/x", nil)
	r = r.WithContext(WithCorrelationID(r.Context(), "cid-123"))
	WriteError(w, r, errors.New("database password=hunter2 exploded"))
	if w.Code != 500 {
		t.Fatalf("status %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "hunter2") {
		t.Fatal("internal error details leaked to client")
	}
	var resp api.ErrorResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Error.Code != api.CodeInternal || resp.Error.CorrelationID != "cid-123" {
		t.Fatalf("resp = %+v", resp)
	}
}

func TestWriteErrorSetsRetryAfter(t *testing.T) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/x", nil)
	WriteError(w, r, &Error{Status: 429, Code: api.CodeRateLimited, Message: "slow down", RetryAfter: 7})
	if w.Header().Get("Retry-After") != "7" || !strings.Contains(w.Body.String(), `"retry_after_sec":7`) {
		t.Fatalf("headers=%v body=%s", w.Header(), w.Body.String())
	}
}
