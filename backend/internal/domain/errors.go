package domain

import (
	"errors"
	"fmt"
	"net/http"
)

// ErrorKind classifies application errors so the transport layer can map them to
// stable HTTP status codes without inspecting error text.
type ErrorKind int

const (
	ErrorKindInternal ErrorKind = iota
	ErrorKindValidation
	ErrorKindNotFound
	ErrorKindConflict
	ErrorKindForbidden
)

// AppError is the unified application error returned by service layer functions.
// Message is safe to expose to clients; Err carries the internal cause for logs only.
type AppError struct {
	Kind    ErrorKind
	Message string
	Err     error
}

// Error implements the error interface, returning the client-safe message when available.
func (e *AppError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return "internal error"
}

// Unwrap exposes the underlying cause for errors.Is/errors.As.
func (e *AppError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// HTTPStatus maps the error kind to an HTTP status code.
func (k ErrorKind) HTTPStatus() int {
	switch k {
	case ErrorKindValidation:
		return http.StatusBadRequest
	case ErrorKindNotFound:
		return http.StatusNotFound
	case ErrorKindConflict:
		return http.StatusConflict
	case ErrorKindForbidden:
		return http.StatusForbidden
	default:
		return http.StatusInternalServerError
	}
}

// NewValidationError builds a 400-class error whose message is safe to return to the client.
func NewValidationError(format string, args ...any) *AppError {
	return &AppError{Kind: ErrorKindValidation, Message: fmt.Sprintf(format, args...)}
}

// NewNotFoundError builds a 404-class error whose message is safe to return to the client.
func NewNotFoundError(format string, args ...any) *AppError {
	return &AppError{Kind: ErrorKindNotFound, Message: fmt.Sprintf(format, args...)}
}

// NewConflictError builds a 409-class error whose message is safe to return to the client.
func NewConflictError(format string, args ...any) *AppError {
	return &AppError{Kind: ErrorKindConflict, Message: fmt.Sprintf(format, args...)}
}

// NewForbiddenError builds a 403-class error whose message is safe to return to the client.
func NewForbiddenError(format string, args ...any) *AppError {
	return &AppError{Kind: ErrorKindForbidden, Message: fmt.Sprintf(format, args...)}
}

// NewInternalError wraps an internal cause; its text is logged but never returned to clients.
func NewInternalError(err error) *AppError {
	return &AppError{Kind: ErrorKindInternal, Err: err}
}

// InternalErrorf builds an internal error from a format string.
func InternalErrorf(format string, args ...any) *AppError {
	return &AppError{Kind: ErrorKindInternal, Err: fmt.Errorf(format, args...)}
}

// AsAppError extracts an *AppError from err, if any.
func AsAppError(err error) (*AppError, bool) {
	var appErr *AppError
	if errors.As(err, &appErr) && appErr != nil {
		return appErr, true
	}
	return nil, false
}

// AppErrorKind extracts the ErrorKind of err when it wraps an AppError.
func AppErrorKind(err error) (ErrorKind, bool) {
	appErr, ok := AsAppError(err)
	if !ok {
		return ErrorKindInternal, false
	}
	return appErr.Kind, true
}
