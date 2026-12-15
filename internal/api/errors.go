package api

// ErrorResponse is the single JSON error shape returned by every endpoint.
type ErrorResponse struct {
	Error ErrorBody `json:"error"`
}

// ErrorBody describes what failed and, for validation errors, which fields.
type ErrorBody struct {
	Code          string       `json:"code"`
	Message       string       `json:"message"`
	Fields        []FieldError `json:"fields,omitempty"`
	CorrelationID string       `json:"correlation_id"`
	// RetryAfterSec is set on 429 and 503 responses.
	RetryAfterSec int `json:"retry_after_sec,omitempty"`
}

// FieldError is one field-level validation failure.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// Canonical error codes.
const (
	CodeBadRequest      = "bad_request"
	CodeValidation      = "validation_failed"
	CodeUnauthenticated = "unauthenticated"
	CodeForbidden       = "forbidden"
	CodeNotFound        = "not_found"
	CodeConflict        = "conflict"
	CodeTooLarge        = "payload_too_large"
	CodeUnprocessable   = "unprocessable"
	CodeRateLimited     = "rate_limited"
	CodeUnavailable     = "unavailable"
	CodeQuotaExceeded   = "storage_quota_exceeded"
	CodeInternal        = "internal_error"
	CodeReadOnlyDemo    = "read_only_demo"
	CodeSetupRequired   = "setup_required"
)
