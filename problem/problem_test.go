package problem

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

type custom struct{}

func (custom) Error() string   { return "custom" }
func (custom) Problem() *Error { return Conflict("taken") }

func TestFrom(t *testing.T) {
	secret := errors.New("pq: password authentication failed for user admin")
	tests := []struct {
		err    error
		status int
	}{
		{NotFound("x"), 404},
		{fmt.Errorf("wrapped: %w", Forbidden("x")), 403},
		{custom{}, 409},
		{&http.MaxBytesError{Limit: 1}, 413},
		{context.DeadlineExceeded, 503},
		{secret, 500},
	}
	for _, tt := range tests {
		if got := From(tt.err).Status; got != tt.status {
			t.Errorf("From(%v).Status = %d, want %d", tt.err, got, tt.status)
		}
	}
	p := From(secret)
	if !errors.Is(p, secret) {
		t.Error("cause must be preserved for logging")
	}
	body, _ := json.Marshal(p)
	if string(body) == "" || json.Valid(body) == false {
		t.Fatal("invalid json")
	}
	var m map[string]any
	_ = json.Unmarshal(body, &m)
	if _, leaked := m["detail"]; leaked {
		t.Errorf("internal error leaked: %s", body)
	}
}

func TestRender(t *testing.T) {
	w := httptest.NewRecorder()
	w.Header().Set(RequestIDHeader, "req-1")
	p := Unprocessable("bad", FieldError{Field: "email", Code: "email", Message: "invalid"}).With("status", 1).With("hint", "x")
	Render(w, p)
	if w.Code != 422 || w.Header().Get("Content-Type") != ContentType {
		t.Fatalf("status %d, type %q", w.Code, w.Header().Get("Content-Type"))
	}
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m["status"] != float64(422) || m["request_id"] != "req-1" || m["hint"] != "x" || m["type"] != "about:blank" || m["title"] != "Unprocessable Entity" {
		t.Fatalf("unexpected body: %v", m)
	}
	if errs, _ := m["errors"].([]any); len(errs) != 1 {
		t.Fatalf("errors missing: %v", m)
	}
}

func TestWithDoesNotMutate(t *testing.T) {
	a := NotFound("x")
	b := a.With("k", 1)
	if a.Extensions != nil || b.Extensions["k"] != 1 {
		t.Fatal("With must copy")
	}
}
