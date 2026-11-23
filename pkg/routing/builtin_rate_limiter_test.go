package routing

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cyd01/gorp/pkg/clientip"
)

func TestRateLimiterPurgesExpiredBuckets(t *testing.T) {
	limiter := newRateLimiter(1, time.Second)
	now := time.Now()
	if !limiter.allow("client-a", now) || !limiter.allow("client-b", now) {
		t.Fatal("first request from each client should be allowed")
	}
	if got := len(limiter.buckets); got != 2 {
		t.Fatalf("bucket count = %d, want 2", got)
	}

	if !limiter.allow("client-c", now.Add(time.Second)) {
		t.Fatal("request after the window should be allowed")
	}
	if got := len(limiter.buckets); got != 1 {
		t.Fatalf("bucket count after cleanup = %d, want 1", got)
	}
}

func TestRateLimitExtensions(t *testing.T) {
	called := 0
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		called++
	})
	handler := NewBuiltinMiddleware().RateLimitExtensions(1, time.Minute, []string{"*.jpg", "*.png"})(next)

	request := func(path string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, "http://example.com"+path, nil)
		req.RemoteAddr = "192.0.2.10:1234"
		return req
	}

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request("/images/photo.jpg"))
	if response.Code != http.StatusOK {
		t.Fatalf("first image status = %d, want %d", response.Code, http.StatusOK)
	}

	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request("/images/other.jpg"))
	if response.Code != http.StatusTooManyRequests {
		t.Fatalf("second image status = %d, want %d", response.Code, http.StatusTooManyRequests)
	}

	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request("/videos/movie.mp4"))
	if response.Code != http.StatusOK {
		t.Fatalf("video status = %d, want %d", response.Code, http.StatusOK)
	}
	if called != 2 {
		t.Fatalf("next handler called %d times, want 2", called)
	}
}

func TestRateLimitUsesTrustedForwardedClientIP(t *testing.T) {
	resolver, err := clientip.NewResolver([]string{"10.0.0.0/8"})
	if err != nil {
		t.Fatal(err)
	}
	called := 0
	handler := resolver.Wrap(NewBuiltinMiddleware().RateLimitSimple(1, time.Minute)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		called++
	})))

	for _, forwardedIP := range []string{"203.0.113.1", "203.0.113.2"} {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.RemoteAddr = "10.0.0.2:4321"
		request.Header.Set("X-Forwarded-For", forwardedIP)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("status for client %s = %d, want 200", forwardedIP, response.Code)
		}
	}
	if called != 2 {
		t.Fatalf("next handler called %d times, want 2 distinct client buckets", called)
	}
}
