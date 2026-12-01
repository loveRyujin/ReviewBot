package ai

import (
	"errors"
	"strings"
)

// ErrorKind says what a provider failure means for the user, independent of
// how each upstream service reports it.
type ErrorKind string

const (
	// ErrAuthRequired: the user has to sign in again or supply a key.
	ErrAuthRequired ErrorKind = "auth_required"
	// ErrQuotaExceeded: the plan or key has no usage left for now.
	ErrQuotaExceeded ErrorKind = "quota_exceeded"
	// ErrNotEligible: the account cannot use this service at all.
	ErrNotEligible ErrorKind = "not_eligible"
	// ErrTransient: a temporary upstream failure; retrying later may work.
	ErrTransient ErrorKind = "transient"
	// ErrInvalidRequest: the request itself was refused (unsupported model,
	// parameter or input); resending it unchanged will fail again.
	ErrInvalidRequest ErrorKind = "invalid_request"
	// ErrNotInstalled: a required local tool is missing.
	ErrNotInstalled ErrorKind = "not_installed"
	// ErrFailed: any other failure.
	ErrFailed ErrorKind = "failed"
)

// Error is a provider failure with a message for the user and, when there
// is one, a hint on what to do next.
type Error struct {
	Kind      ErrorKind
	Message   string
	Hint      string
	RequestID string
	Err       error
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString(e.Message)
	if e.Message == "" && e.Err != nil {
		b.WriteString(e.Err.Error())
	}
	if e.RequestID != "" {
		b.WriteString(" (request id: " + e.RequestID + ")")
	}
	if e.Hint != "" {
		b.WriteString("\n" + e.Hint)
	}
	return b.String()
}

func (e *Error) Unwrap() error { return e.Err }

// KindOf reports the kind of a provider error, or "" for other errors.
func KindOf(err error) ErrorKind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return ""
}
