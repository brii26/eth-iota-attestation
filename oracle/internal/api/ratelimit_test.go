package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/brii26/eth-iota-attestation/oracle/internal/model"
)

func requestFrom(t *testing.T, s *Server, addr string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/networks", nil)
	req.RemoteAddr = addr
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestRateLimitRejectsAfterBurst(t *testing.T) {
	s := NewServer(Config{RateLimitPerMinute: 60, RateLimitBurst: 2})
	now := time.Unix(1_800_000_000, 0)
	s.limiter.now = func() time.Time { return now }

	for i := range 2 {
		if rec := requestFrom(t, s, "10.0.0.1:5000"); rec.Code != http.StatusOK {
			t.Fatalf("request %d: status %d, want 200", i+1, rec.Code)
		}
	}

	rec := requestFrom(t, s, "10.0.0.1:5001")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status %d, want 429", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "1" {
		t.Fatalf("Retry-After %q, want 1", got)
	}
	var body model.ErrorResponse
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != model.ErrCodeRateLimited {
		t.Fatalf("error code %q, want %q", body.Error.Code, model.ErrCodeRateLimited)
	}

	if rec := requestFrom(t, s, "10.0.0.2:5000"); rec.Code != http.StatusOK {
		t.Fatalf("other client: status %d, want 200", rec.Code)
	}

	now = now.Add(time.Second)
	if rec := requestFrom(t, s, "10.0.0.1:5000"); rec.Code != http.StatusOK {
		t.Fatalf("after refill: status %d, want 200", rec.Code)
	}
}

func TestRateLimitIgnoresForwardedFor(t *testing.T) {
	s := NewServer(Config{RateLimitPerMinute: 60, RateLimitBurst: 1})
	now := time.Unix(1_800_000_000, 0)
	s.limiter.now = func() time.Time { return now }

	requestFrom(t, s, "10.0.0.1:5000")
	req := httptest.NewRequest(http.MethodGet, "/api/v1/networks", nil)
	req.RemoteAddr = "10.0.0.1:5000"
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status %d, want 429", rec.Code)
	}
}

func TestRateLimitDisabledByDefault(t *testing.T) {
	s := NewServer(Config{})
	if s.limiter != nil {
		t.Fatal("limiter is set without a configured rate")
	}
	for i := range 100 {
		if rec := requestFrom(t, s, "10.0.0.1:5000"); rec.Code != http.StatusOK {
			t.Fatalf("request %d: status %d, want 200", i+1, rec.Code)
		}
	}
}

func TestRateLimitSweepsIdleClients(t *testing.T) {
	l := newRateLimiter(60, 2)
	now := time.Unix(1_800_000_000, 0)
	l.now = func() time.Time { return now }

	l.allow("10.0.0.1")
	now = now.Add(2 * time.Minute)
	l.allow("10.0.0.2")
	if _, ok := l.clients["10.0.0.1"]; ok {
		t.Fatal("idle client was not removed")
	}
	if _, ok := l.clients["10.0.0.2"]; !ok {
		t.Fatal("active client was removed")
	}
}
