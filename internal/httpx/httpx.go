// Package httpx provides the HTTP plumbing shared by every handler: strict
// JSON decoding, the single error shape, and correlation IDs.
package httpx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/Christopher-Doyle/PULSE/internal/api"
)

type ctxKey int

const correlationKey ctxKey = iota

// ClientIP is the address of the connection's peer. Forwarded-for headers
// are deliberately ignored: any client can set them.
func ClientIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// CorrelationHeader carries the request's correlation ID in responses.
const CorrelationHeader = "X-Correlation-ID"

// NewCorrelationID returns a short random identifier.
func NewCorrelationID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// WithCorrelationID stores id in ctx.
func WithCorrelationID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, correlationKey, id)
}

// CorrelationID returns the request's correlation ID (empty if none).
func CorrelationID(ctx context.Context) string {
	id, _ := ctx.Value(correlationKey).(string)
	return id
}

// WriteJSON writes v with the given status.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(v)
}

// Error is a typed API error a handler can return.
type Error struct {
	Status     int
	Code       string
	Message    string
	Fields     []api.FieldError
	RetryAfter int
}

func (e *Error) Error() string { return fmt.Sprintf("%d %s: %s", e.Status, e.Code, e.Message) }

// Errorf builds an *Error.
func Errorf(status int, code, format string, args ...any) *Error {
	return &Error{Status: status, Code: code, Message: fmt.Sprintf(format, args...)}
}

// Validation returns a 400 with field-level errors.
func Validation(fields ...api.FieldError) *Error {
	return &Error{Status: http.StatusBadRequest, Code: api.CodeValidation, Message: "request validation failed", Fields: fields}
}

// WriteError writes the canonical error shape. Unknown errors become an
// opaque 500 whose details are only logged, under the correlation ID.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	cid := CorrelationID(r.Context())
	var e *Error
	if !errors.As(err, &e) {
		slog.ErrorContext(r.Context(), "unhandled error", "correlation_id", cid, "method", r.Method, "path", r.URL.Path, "err", err)
		e = &Error{Status: http.StatusInternalServerError, Code: api.CodeInternal,
			Message: "unexpected error; quote the correlation ID when reporting it"}
	}
	if e.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(e.RetryAfter))
	}
	WriteJSON(w, e.Status, api.ErrorResponse{Error: api.ErrorBody{
		Code: e.Code, Message: e.Message, Fields: e.Fields, CorrelationID: cid, RetryAfterSec: e.RetryAfter,
	}})
}

// DecodeJSON strictly decodes one JSON object from the body: the content
// type must be JSON, the body is capped at maxBytes, unknown fields are
// rejected (no mass assignment) and trailing data is an error.
//
// Requiring the JSON content type matters beyond tidiness: a browser can
// send a cross-site "simple" request without a preflight only with a form
// or text content type, so a JSON body can never arrive that way.
func DecodeJSON(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) error {
	ct := r.Header.Get("Content-Type")
	if !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		return Errorf(http.StatusUnsupportedMediaType, api.CodeBadRequest, "content type must be application/json")
	}
	if r.ContentLength > maxBytes {
		return Errorf(http.StatusRequestEntityTooLarge, api.CodeTooLarge, "request body exceeds %d bytes", maxBytes)
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var mbe *http.MaxBytesError
		var se *json.SyntaxError
		var te *json.UnmarshalTypeError
		switch {
		case errors.As(err, &mbe):
			return Errorf(http.StatusRequestEntityTooLarge, api.CodeTooLarge, "request body exceeds %d bytes", maxBytes)
		case errors.Is(err, io.EOF):
			return Errorf(http.StatusBadRequest, api.CodeBadRequest, "request body is empty")
		case errors.As(err, &se):
			return Errorf(http.StatusBadRequest, api.CodeBadRequest, "malformed JSON at offset %d", se.Offset)
		case errors.As(err, &te):
			return Validation(api.FieldError{Field: te.Field, Message: "has the wrong type"})
		case strings.HasPrefix(err.Error(), "json: unknown field "):
			field := strings.Trim(strings.TrimPrefix(err.Error(), "json: unknown field "), `"`)
			return Validation(api.FieldError{Field: field, Message: "is not a recognised field"})
		default:
			return Errorf(http.StatusBadRequest, api.CodeBadRequest, "malformed JSON body")
		}
	}
	if dec.More() {
		return Errorf(http.StatusBadRequest, api.CodeBadRequest, "request body must contain a single JSON object")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Errorf(http.StatusBadRequest, api.CodeBadRequest, "request body must contain a single JSON object")
	}
	return nil
}

// DecodeOptionalJSON is DecodeJSON for a request whose body may be left
// out entirely; dst is then left as it is.
func DecodeOptionalJSON(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) error {
	if r.ContentLength == 0 {
		return nil
	}
	return DecodeJSON(w, r, maxBytes, dst)
}

// Handler is an http handler that returns an error.
type Handler func(w http.ResponseWriter, r *http.Request) error

// ServeHTTP implements http.Handler, writing any returned error.
func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := h(w, r); err != nil {
		WriteError(w, r, err)
	}
}
