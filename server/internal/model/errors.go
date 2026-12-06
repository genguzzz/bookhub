package model

import (
	"errors"
	"fmt"
	"net/http"
)

// Error codes of docs/API.md "Conventions".
const (
	CodeBadRequest         = "bad_request"
	CodeUnauthorized       = "unauthorized"
	CodeForbidden          = "forbidden"
	CodeNotFound           = "not_found"
	CodeConflict           = "conflict"
	CodeTooLarge           = "too_large"
	CodeUnsupportedFormat  = "unsupported_format"
	CodeSourceError        = "source_error"
	CodeSourceVerification = "source_needs_verification"
	CodeSourceLogin        = "source_needs_login"
	CodeSourceLimit        = "source_limit"
	CodeRateLimited        = "rate_limited"
	CodeInternal           = "internal"
	CodeNotImplemented     = "not_implemented"
	CodeUnavailable        = "unavailable"
	CodeShareExpired       = "share_expired"    // 410: the share link expired or was revoked
	CodeSharePassword      = "share_password"   // 403: the share needs its password (not 401: clients send 401 to the login page)
	CodeQuotaExceeded      = "quota_exceeded"   // 409: adding would pass the user's book quota
	CodeEmailTaken         = "email_taken"      // 409: registration with an email that has an account
	CodeInviteInvalid      = "invite_invalid"   // 400: unknown, disabled, expired or used-up invite code
	CodeAccountDisabled    = "account_disabled" // 403: login of a disabled account
)

// Action kinds a client can offer next to an error.
const (
	ActionRetry    = "retry"
	ActionVerify   = "verify"
	ActionLogin    = "login"
	ActionSettings = "settings"
	ActionReauth   = "reauth"
	ActionOpenTask = "open_task"
)

type ErrorAction struct {
	Kind   string `json:"kind"`
	Label  string `json:"label"`
	TaskID *int64 `json:"taskId,omitempty"`
}

// UserError is an error with a user-facing Chinese message, an API code and an optional action.
// Sources, tasks and handlers return it; the API layer turns it into the JSON error body.
// Err (optional) is the technical cause for the log line; it is never sent to clients.
type UserError struct {
	Code    string       `json:"code"`
	Message string       `json:"message"`
	Action  *ErrorAction `json:"action,omitempty"`
	Err     error        `json:"-"`
}

func (e *UserError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.Err)
	}
	return e.Code + ": " + e.Message
}

func (e *UserError) Unwrap() error { return e.Err }

// HTTPStatus maps the code to the HTTP status of docs/API.md.
func (e *UserError) HTTPStatus() int {
	switch e.Code {
	case CodeBadRequest, CodeInviteInvalid:
		return http.StatusBadRequest
	case CodeUnauthorized:
		return http.StatusUnauthorized
	case CodeForbidden, CodeAccountDisabled:
		return http.StatusForbidden
	case CodeNotFound:
		return http.StatusNotFound
	case CodeConflict, CodeQuotaExceeded, CodeEmailTaken:
		return http.StatusConflict
	case CodeTooLarge:
		return http.StatusRequestEntityTooLarge
	case CodeUnsupportedFormat:
		return http.StatusUnprocessableEntity
	case CodeSourceError, CodeSourceVerification, CodeSourceLogin, CodeSourceLimit:
		return http.StatusFailedDependency
	case CodeRateLimited:
		return http.StatusTooManyRequests
	case CodeShareExpired:
		return http.StatusGone
	case CodeSharePassword:
		return http.StatusForbidden
	case CodeNotImplemented:
		return http.StatusNotImplemented
	case CodeUnavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

func Errorf(code, format string, a ...any) *UserError {
	return &UserError{Code: code, Message: fmt.Sprintf(format, a...)}
}

func (e *UserError) WithAction(kind, label string) *UserError {
	e.Action = &ErrorAction{Kind: kind, Label: label}
	return e
}

func (e *UserError) Wrap(err error) *UserError {
	e.Err = err
	return e
}

// AsUserError returns err as *UserError, or an internal error wrapping it.
func AsUserError(err error) *UserError {
	var ue *UserError
	if errors.As(err, &ue) {
		return ue
	}
	return &UserError{Code: CodeInternal, Message: "服务器内部错误", Err: err}
}

var (
	ErrNotFound       = &UserError{Code: CodeNotFound, Message: "未找到"}
	ErrNotImplemented = &UserError{Code: CodeNotImplemented, Message: "这个功能还没有完成"}
)
