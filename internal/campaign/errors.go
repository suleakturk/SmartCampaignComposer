// Package campaign is the campaign service: the state machine of §5, the
// segment and content flows (LLM call, validation, optimistic versions), the
// approval transaction of §6, cancellation and the read models (stats,
// deliveries). It knows nothing about HTTP; internal/httpapi maps its errors.
package campaign

import "fmt"

// Code is a stable, machine-readable error code (ARCHITECTURE §10).
type Code string

// Error codes.
const (
	CodeNotFound         Code = "NOT_FOUND"
	CodeBadRequest       Code = "BAD_REQUEST"
	CodeInvalidState     Code = "INVALID_STATE"
	CodeVersionMismatch  Code = "VERSION_MISMATCH"
	CodeAlreadyApproved  Code = "ALREADY_APPROVED"
	CodeValidationFailed Code = "VALIDATION_FAILED"
	CodeRecipientLimit   Code = "RECIPIENT_LIMIT_EXCEEDED"
	CodeEmptyAudience    Code = "EMPTY_AUDIENCE"
	CodeLLMFailed        Code = "LLM_FAILED"
	CodeLLMTimeout       Code = "LLM_TIMEOUT"
)

// Error is a failure the caller can act on. Details is JSON-encodable.
type Error struct {
	Code    Code
	Message string
	Details any
}

func (e *Error) Error() string { return fmt.Sprintf("%s: %s", e.Code, e.Message) }

func errf(code Code, details any, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...), Details: details}
}
