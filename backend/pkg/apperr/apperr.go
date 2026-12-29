package apperr

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"phishguard/pkg/i18n"
	"phishguard/pkg/msg"
)

type ErrorCode string

const (
	ErrNotFound           ErrorCode = "NOT_FOUND"
	ErrValidation         ErrorCode = "VALIDATION_ERROR"
	ErrUnauthorized       ErrorCode = "UNAUTHORIZED"
	ErrForbidden          ErrorCode = "FORBIDDEN"
	ErrMethodNotAllowed   ErrorCode = "METHOD_NOT_ALLOWED"
	ErrConflict           ErrorCode = "CONFLICT"
	ErrPrecondition       ErrorCode = "PRECONDITION_FAILED"
	ErrTooManyRequests    ErrorCode = "TOO_MANY_REQUESTS"
	ErrInternal           ErrorCode = "INTERNAL_ERROR"
	ErrServiceUnavailable ErrorCode = "SERVICE_UNAVAILABLE"
)

var httpStatusMap = map[ErrorCode]int{
	ErrNotFound:           http.StatusNotFound,
	ErrValidation:         http.StatusUnprocessableEntity,
	ErrUnauthorized:       http.StatusUnauthorized,
	ErrForbidden:          http.StatusForbidden,
	ErrMethodNotAllowed:   http.StatusMethodNotAllowed,
	ErrConflict:           http.StatusConflict,
	ErrPrecondition:       http.StatusPreconditionFailed,
	ErrTooManyRequests:    http.StatusTooManyRequests,
	ErrInternal:           http.StatusInternalServerError,
	ErrServiceUnavailable: http.StatusServiceUnavailable,
}

func (c ErrorCode) HTTPStatus() int {
	if s, ok := httpStatusMap[c]; ok {
		return s
	}
	return http.StatusInternalServerError
}

type AppError struct {
	Code    ErrorCode `json:"code"`
	Message msg.Message
	Cause   error `json:"-"`
	HTTP    int   `json:"-"`
}

func (e *AppError) Key() msg.Key       { return e.Message.Key }
func (e *AppError) Params() msg.Params { return e.Message.Params }
func (e *AppError) Unwrap() error      { return e.Cause }

func (e *AppError) Error() string {
	desc := e.Message.Text
	if e.Message.Key.Valid() {
		desc = e.Message.String()
	}
	if e.Cause != nil {
		return fmt.Sprintf("[%s] %s: %v", e.Code, desc, e.Cause)
	}
	return fmt.Sprintf("[%s] %s", e.Code, desc)
}

func (e *AppError) StatusCode() int {
	if e.HTTP != 0 {
		return e.HTTP
	}
	return e.Code.HTTPStatus()
}

func (e *AppError) ClientMessage(ctx context.Context) string {
	if e.Code == ErrInternal {
		return i18n.T(ctx, "error.internal")
	}
	if e.Message.Key.Valid() {
		return i18n.RenderCtx(ctx, e.Message)
	}
	return e.Message.Text
}

func (e *AppError) WithCause(cause error) *AppError { e.Cause = cause; return e }
func New(code ErrorCode, message string) *AppError {
	return &AppError{Code: code, Message: msg.TextOf(message)}
}
func NewKey(code ErrorCode, m msg.Message) *AppError   { return &AppError{Code: code, Message: m} }
func NewNotFoundKey(m msg.Message) *AppError           { return NewKey(ErrNotFound, m) }
func NewValidationKey(m msg.Message) *AppError         { return NewKey(ErrValidation, m) }
func NewUnauthorizedKey(m msg.Message) *AppError       { return NewKey(ErrUnauthorized, m) }
func NewForbiddenKey(m msg.Message) *AppError          { return NewKey(ErrForbidden, m) }
func NewConflictKey(m msg.Message) *AppError           { return NewKey(ErrConflict, m) }
func NewPreconditionKey(m msg.Message) *AppError       { return NewKey(ErrPrecondition, m) }
func NewTooManyRequestsKey(m msg.Message) *AppError    { return NewKey(ErrTooManyRequests, m) }
func NewServiceUnavailableKey(m msg.Message) *AppError { return NewKey(ErrServiceUnavailable, m) }
func NewNotFound(message string) *AppError             { return New(ErrNotFound, message) }
func NewValidation(message string) *AppError           { return New(ErrValidation, message) }
func NewConflict(message string) *AppError             { return New(ErrConflict, message) }
func NewPrecondition(message string) *AppError         { return New(ErrPrecondition, message) }
func NewServiceUnavailable(message string) *AppError   { return New(ErrServiceUnavailable, message) }
func LogPhrase(key string) string                      { return strings.ReplaceAll(key, "_", " ") }

func NewInternal(logMsg string, cause error) *AppError {
	return &AppError{
		Code:    ErrInternal,
		Message: msg.Message{Key: msg.Key("error.internal"), Text: logMsg},
		Cause:   cause,
	}
}
