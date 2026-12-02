// Package problem implements HTTP errors rendered as RFC 9457 problem details.
//
// Every error that leaves a Gails application, whether a handler's returned
// error, a middleware rejection or a binding failure, is converted to an *Error
// and rendered as application/problem+json, so clients see one consistent shape.
package problem

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
)

// ContentType is the media type of rendered problems.
const ContentType = "application/problem+json"

// RequestIDHeader is the response header the request-ID middleware sets. When
// present, its value is copied into rendered problems as "request_id".
const RequestIDHeader = "X-Request-Id"

// FieldError describes one invalid input field.
type FieldError struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Error is an HTTP error with a status code and client-safe details.
//
// Title and Detail are sent to clients, so never put internal information
// in them. Wrap the underlying cause with WithCause instead; it is available
// to errors.Is/As and logging, but is never rendered.
type Error struct {
	Status     int
	Type       string // URI identifying the problem type; "about:blank" when empty
	Title      string // short summary; defaults to the status text
	Detail     string // human-readable explanation specific to this occurrence
	Fields     []FieldError
	Extensions map[string]any

	cause error
}

// New returns an *Error with the given status and detail.
func New(status int, detail string) *Error {
	return &Error{Status: status, Detail: detail}
}

// BadRequest returns a 400 error.
func BadRequest(detail string) *Error { return New(http.StatusBadRequest, detail) }

// Unauthorized returns a 401 error.
func Unauthorized(detail string) *Error { return New(http.StatusUnauthorized, detail) }

// Forbidden returns a 403 error.
func Forbidden(detail string) *Error { return New(http.StatusForbidden, detail) }

// NotFound returns a 404 error.
func NotFound(detail string) *Error { return New(http.StatusNotFound, detail) }

// Conflict returns a 409 error.
func Conflict(detail string) *Error { return New(http.StatusConflict, detail) }

// Unprocessable returns a 422 error carrying field errors.
func Unprocessable(detail string, fields ...FieldError) *Error {
	return &Error{Status: http.StatusUnprocessableEntity, Detail: detail, Fields: fields}
}

// TooManyRequests returns a 429 error.
func TooManyRequests(detail string) *Error { return New(http.StatusTooManyRequests, detail) }

// Error implements error.
func (e *Error) Error() string {
	msg := e.title()
	if e.Detail != "" {
		msg += ": " + e.Detail
	}
	if e.cause != nil {
		msg += ": " + e.cause.Error()
	}
	return msg
}

// Unwrap returns the cause set with WithCause.
func (e *Error) Unwrap() error { return e.cause }

// With returns a copy of e with an extension member added.
func (e *Error) With(key string, value any) *Error {
	c := *e
	c.Extensions = maps.Clone(e.Extensions)
	if c.Extensions == nil {
		c.Extensions = make(map[string]any, 1)
	}
	c.Extensions[key] = value
	return &c
}

// WithCause returns a copy of e that wraps cause. The cause is never rendered.
func (e *Error) WithCause(cause error) *Error {
	c := *e
	c.cause = cause
	return &c
}

func (e *Error) title() string {
	if e.Title != "" {
		return e.Title
	}
	if t := http.StatusText(e.Status); t != "" {
		return t
	}
	return "Error"
}

// reserved members cannot be overridden by extensions.
var reserved = map[string]bool{"type": true, "title": true, "status": true, "detail": true, "errors": true, "instance": true}

// MarshalJSON renders the RFC 9457 members followed by extension members.
func (e *Error) MarshalJSON() ([]byte, error) {
	m := make(map[string]any, 5+len(e.Extensions))
	for k, v := range e.Extensions {
		if !reserved[k] {
			m[k] = v
		}
	}
	m["type"] = e.Type
	if e.Type == "" {
		m["type"] = "about:blank"
	}
	m["title"] = e.title()
	m["status"] = e.Status
	if e.Detail != "" {
		m["detail"] = e.Detail
	}
	if len(e.Fields) > 0 {
		m["errors"] = e.Fields
	}
	return json.Marshal(m)
}

// Problemer is implemented by error types that know their HTTP representation,
// such as validation errors. From uses it via errors.As.
type Problemer interface {
	Problem() *Error
}

// From converts any error into an *Error. Unknown errors become a generic
// 500 that reveals nothing about the cause; the original error is kept as
// the cause for logging. From never returns nil for a non-nil err.
func From(err error) *Error {
	if err == nil {
		return nil
	}
	var p *Error
	if errors.As(err, &p) {
		return p
	}
	var pr Problemer
	if errors.As(err, &pr) {
		if p := pr.Problem(); p != nil {
			return p.WithCause(err)
		}
	}
	var mbe *http.MaxBytesError
	switch {
	case errors.As(err, &mbe):
		return New(http.StatusRequestEntityTooLarge, "request body too large").WithCause(err)
	case errors.Is(err, context.DeadlineExceeded):
		return New(http.StatusServiceUnavailable, "request timed out").WithCause(err)
	case errors.Is(err, context.Canceled):
		// The client went away; the status is never seen by it but is logged.
		return New(499, "request canceled").WithCause(err)
	}
	return New(http.StatusInternalServerError, "").WithCause(err)
}

// Render writes p as application/problem+json. If the response already
// carries a request ID header, it is included as the "request_id" member.
func Render(w http.ResponseWriter, p *Error) {
	if id := w.Header().Get(RequestIDHeader); id != "" {
		if _, set := p.Extensions["request_id"]; !set {
			p = p.With("request_id", id)
		}
	}
	body, err := json.Marshal(p)
	if err != nil {
		// Only extensions can fail to marshal; drop them rather than fail.
		q := *p
		q.Extensions = nil
		body, _ = json.Marshal(&q)
	}
	h := w.Header()
	h.Set("Content-Type", ContentType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Del("Content-Length")
	status := p.Status
	if status < 100 || status > 599 {
		status = http.StatusInternalServerError
	}
	w.WriteHeader(status)
	_, _ = w.Write(append(body, '\n'))
}

// Write converts err with From and renders it. Middleware uses it to reject
// requests in the same format handlers use.
func Write(w http.ResponseWriter, err error) {
	Render(w, From(err))
}
