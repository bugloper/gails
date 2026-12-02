// Package gailstest provides HTTP test helpers for Gails applications. It
// drives the app's http.Handler in-process with httptest, so tests need no
// network or running server.
//
//	func TestCreatePost(t *testing.T) {
//		app := gailstest.New(t, buildApp())
//		res := app.Post("/posts", gailstest.JSON{"title": "Hello"})
//		res.AssertStatus(http.StatusCreated)
//		res.AssertJSONPath("title", "Hello")
//	}
package gailstest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// JSON is a convenience type for JSON request bodies.
type JSON = map[string]any

// Form is a urlencoded form body.
type Form = url.Values

// App drives an http.Handler in tests.
type App struct {
	t testing.TB
	h http.Handler
}

// New returns a test driver for h, usually a *gails.App.
func New(t testing.TB, h http.Handler) *App { return &App{t: t, h: h} }

// RequestOption modifies a request before it is sent.
type RequestOption func(*http.Request)

// Header sets a request header.
func Header(key, value string) RequestOption {
	return func(r *http.Request) { r.Header.Set(key, value) }
}

// Cookie adds a cookie.
func Cookie(c *http.Cookie) RequestOption { return func(r *http.Request) { r.AddCookie(c) } }

// Get sends a GET request.
func (a *App) Get(path string, opts ...RequestOption) *Response {
	return a.Request(http.MethodGet, path, nil, opts...)
}

// Post sends a POST request; see Request for how body is encoded.
func (a *App) Post(path string, body any, opts ...RequestOption) *Response {
	return a.Request(http.MethodPost, path, body, opts...)
}

// Put sends a PUT request.
func (a *App) Put(path string, body any, opts ...RequestOption) *Response {
	return a.Request(http.MethodPut, path, body, opts...)
}

// Patch sends a PATCH request.
func (a *App) Patch(path string, body any, opts ...RequestOption) *Response {
	return a.Request(http.MethodPatch, path, body, opts...)
}

// Delete sends a DELETE request.
func (a *App) Delete(path string, opts ...RequestOption) *Response {
	return a.Request(http.MethodDelete, path, nil, opts...)
}

// Request sends a request. body is encoded by type: nil sends no body, Form
// (url.Values) is urlencoded, string, []byte and io.Reader are sent as is
// (set Content-Type with Header), anything else is encoded as JSON.
func (a *App) Request(method, path string, body any, opts ...RequestOption) *Response {
	a.t.Helper()
	var (
		r  io.Reader
		ct string
	)
	switch b := body.(type) {
	case nil:
	case url.Values:
		r, ct = strings.NewReader(b.Encode()), "application/x-www-form-urlencoded"
	case string:
		r = strings.NewReader(b)
	case []byte:
		r = bytes.NewReader(b)
	case io.Reader:
		r = b
	default:
		data, err := json.Marshal(b)
		if err != nil {
			a.t.Fatalf("gailstest: encoding JSON body: %v", err)
		}
		r, ct = bytes.NewReader(data), "application/json"
	}
	req := httptest.NewRequest(method, path, r)
	if ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	for _, o := range opts {
		o(req)
	}
	return a.Do(req)
}

// Do sends a prepared request.
func (a *App) Do(req *http.Request) *Response {
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, req)
	res := w.Result()
	return &Response{t: a.t, Status: res.StatusCode, Header: res.Header, Body: w.Body.Bytes(), Cookies: res.Cookies()}
}

// Response is a recorded response with assertions. Failed assertions call
// t.Errorf and return the Response, so they chain.
type Response struct {
	t       testing.TB
	Status  int
	Header  http.Header
	Body    []byte
	Cookies []*http.Cookie
}

// AssertStatus checks the status code.
func (r *Response) AssertStatus(want int) *Response {
	r.t.Helper()
	if r.Status != want {
		r.t.Errorf("status = %d, want %d; body: %s", r.Status, want, truncate(r.Body))
	}
	return r
}

// AssertHeader checks a response header.
func (r *Response) AssertHeader(key, want string) *Response {
	r.t.Helper()
	if got := r.Header.Get(key); got != want {
		r.t.Errorf("header %s = %q, want %q", key, got, want)
	}
	return r
}

// AssertBodyContains checks that the body contains s.
func (r *Response) AssertBodyContains(s string) *Response {
	r.t.Helper()
	if !bytes.Contains(r.Body, []byte(s)) {
		r.t.Errorf("body does not contain %q: %s", s, truncate(r.Body))
	}
	return r
}

// AssertJSON checks that the body is JSON equal to want (compared after
// encoding want, so structs, maps and slices all work).
func (r *Response) AssertJSON(want any) *Response {
	r.t.Helper()
	var got, exp any
	if err := json.Unmarshal(r.Body, &got); err != nil {
		r.t.Errorf("body is not JSON: %v; body: %s", err, truncate(r.Body))
		return r
	}
	data, err := json.Marshal(want)
	if err != nil {
		r.t.Fatalf("gailstest: encoding expected JSON: %v", err)
	}
	_ = json.Unmarshal(data, &exp)
	if !reflect.DeepEqual(got, exp) {
		r.t.Errorf("JSON body mismatch\n got: %s\nwant: %s", truncate(r.Body), data)
	}
	return r
}

// AssertJSONPath checks one value addressed by a dotted path, where numeric
// elements index arrays: "data.0.title". want is compared after a JSON round
// trip, so AssertJSONPath("id", 1) works.
func (r *Response) AssertJSONPath(path string, want any) *Response {
	r.t.Helper()
	got, err := r.JSONPath(path)
	if err != nil {
		r.t.Errorf("%v; body: %s", err, truncate(r.Body))
		return r
	}
	var exp any
	data, _ := json.Marshal(want)
	_ = json.Unmarshal(data, &exp)
	if !reflect.DeepEqual(got, exp) {
		r.t.Errorf("JSON %s = %#v, want %#v", path, got, exp)
	}
	return r
}

// JSONPath returns the value at a dotted path.
func (r *Response) JSONPath(path string) (any, error) {
	var v any
	if err := json.Unmarshal(r.Body, &v); err != nil {
		return nil, fmt.Errorf("body is not JSON: %v", err)
	}
	if path == "" {
		return v, nil
	}
	for _, key := range strings.Split(path, ".") {
		switch node := v.(type) {
		case map[string]any:
			var ok bool
			if v, ok = node[key]; !ok {
				return nil, fmt.Errorf("JSON path %q: key %q not found", path, key)
			}
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(node) {
				return nil, fmt.Errorf("JSON path %q: bad index %q for array of %d", path, key, len(node))
			}
			v = node[i]
		default:
			return nil, fmt.Errorf("JSON path %q: cannot descend into %T at %q", path, v, key)
		}
	}
	return v, nil
}

// DecodeJSON decodes the body into v, failing the test on error.
func (r *Response) DecodeJSON(v any) {
	r.t.Helper()
	if err := json.Unmarshal(r.Body, v); err != nil {
		r.t.Fatalf("decoding JSON body: %v; body: %s", err, truncate(r.Body))
	}
}

func truncate(b []byte) string {
	if len(b) > 2000 {
		return string(b[:2000]) + "…"
	}
	return string(b)
}
