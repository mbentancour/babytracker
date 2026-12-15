package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRateLimitBlocksAfterMax(t *testing.T) {
	handler := RateLimit(3, time.Minute)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	for i := 1; i <= 3; i++ {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
		req.RemoteAddr = "10.0.0.1:5000"
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: want 200, got %d", i, rec.Code)
		}
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	req.RemoteAddr = "10.0.0.1:5000"
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("want 429 after limit, got %d", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After header on 429")
	}
}

// Successive connections from the same client come from different source
// ports; they must share one bucket or the limit is trivially bypassed.
func TestRateLimitIgnoresSourcePort(t *testing.T) {
	handler := RateLimit(1, time.Minute)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.RemoteAddr = "10.0.0.2:1111"
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("first request: want 200, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/", nil)
	req.RemoteAddr = "10.0.0.2:2222" // same IP, new port
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("same IP on new port got fresh quota: want 429, got %d", rec.Code)
	}
}

func TestRateLimitPerIPIsolation(t *testing.T) {
	handler := RateLimit(1, time.Minute)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.RemoteAddr = "10.0.0.3:1111"
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("first IP: want 200, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/", nil)
	req.RemoteAddr = "10.0.0.4:1111"
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("second IP throttled by first IP's quota: want 200, got %d", rec.Code)
	}
}

func TestRateLimitWindowExpiry(t *testing.T) {
	rl := NewLimiter(1, 30*time.Millisecond)

	if !rl.Allow("10.0.0.5") {
		t.Fatal("first attempt should be allowed")
	}
	if rl.Allow("10.0.0.5") {
		t.Fatal("second attempt inside window should be blocked")
	}

	time.Sleep(40 * time.Millisecond)
	if !rl.Allow("10.0.0.5") {
		t.Fatal("attempt after window expiry should be allowed")
	}
}

// A caller that means to count only failures records the attempt before it
// knows the outcome and takes it back when the attempt was good.
func TestLimiterForgive(t *testing.T) {
	rl := NewLimiter(2, time.Minute)

	for i := 0; i < 5; i++ {
		if !rl.Allow("account") {
			t.Fatalf("attempt %d refused although every one before it was forgiven", i+1)
		}
		rl.Forgive("account")
	}

	rl.Allow("account")
	rl.Allow("account")
	if rl.Allow("account") {
		t.Fatal("a third attempt allowed with two standing")
	}

	rl.Forgive("account")
	if !rl.Allow("account") {
		t.Fatal("no room after one of the two was forgiven")
	}
	if rl.Allow("account") {
		t.Fatal("forgiving one attempt made room for two")
	}

	// Nothing recorded, nothing to take back.
	rl.Forgive("someone else")
	if !rl.Allow("someone else") {
		t.Fatal("a key with nothing against it was refused")
	}
}

// Behind a proxy the operator listed, the limit counts each client the proxy
// reports rather than the proxy; what a client adds to the header itself buys
// it nothing.
func TestRateLimitCountsTheClientBehindAListedProxy(t *testing.T) {
	handler := mustProxies(t, "10.0.0.2").Middleware(RateLimit(1, time.Minute)(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})))
	send := func(forwardedFor string) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.RemoteAddr = "10.0.0.2:4000"
		req.Header.Set("X-Forwarded-For", forwardedFor)
		handler.ServeHTTP(rec, req)
		return rec.Code
	}

	if got := send("198.51.100.9"); got != http.StatusOK {
		t.Fatalf("first client: got %d, want 200", got)
	}
	if got := send("198.51.100.10"); got != http.StatusOK {
		t.Fatalf("second client shares the first one's budget: got %d, want 200", got)
	}
	if got := send("198.51.100.9"); got != http.StatusTooManyRequests {
		t.Fatalf("first client again: got %d, want 429", got)
	}
	if got := send("1.2.3.4, 198.51.100.9"); got != http.StatusTooManyRequests {
		t.Fatalf("an invented first hop bought a new budget: got %d, want 429", got)
	}
}
