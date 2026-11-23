package clientip

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWrapIgnoresForwardedHeadersFromUntrustedPeer(t *testing.T) {
	resolver, err := NewResolver([]string{"10.0.0.0/8"})
	if err != nil {
		t.Fatal(err)
	}

	handler := resolver.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := FromRequest(r); got != "198.51.100.10" {
			t.Errorf("client IP = %q, want peer IP", got)
		}
		if got := r.Header.Get("X-Forwarded-For"); got != "" {
			t.Errorf("X-Forwarded-For = %q, want removed", got)
		}
		if got := r.Header.Get("Forwarded"); got != "" {
			t.Errorf("Forwarded = %q, want removed", got)
		}
	}))
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.RemoteAddr = "198.51.100.10:4321"
	request.Header.Set("X-Forwarded-For", "192.0.2.99")
	request.Header.Set("Forwarded", "for=192.0.2.99")
	handler.ServeHTTP(httptest.NewRecorder(), request)
}

func TestWrapStripsForwardingHeadersWhenNoProxiesAreTrusted(t *testing.T) {
	resolver, err := NewResolver(nil)
	if err != nil {
		t.Fatal(err)
	}
	handler := resolver.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := FromRequest(r); got != "198.51.100.10" {
			t.Errorf("client IP = %q, want peer IP", got)
		}
		if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("Forwarded") != "" {
			t.Error("untrusted forwarding headers were not removed")
		}
	}))
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.RemoteAddr = "198.51.100.10:4321"
	request.Header.Set("X-Forwarded-For", "192.0.2.99")
	request.Header.Set("Forwarded", "for=192.0.2.99")
	handler.ServeHTTP(httptest.NewRecorder(), request)
}

func TestWrapResolvesTrustedProxyChainAndSanitizesHeaders(t *testing.T) {
	resolver, err := NewResolver([]string{"10.0.0.0/8"})
	if err != nil {
		t.Fatal(err)
	}

	handler := resolver.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := FromRequest(r); got != "203.0.113.9" {
			t.Errorf("client IP = %q, want rightmost untrusted hop", got)
		}
		if got := r.Header.Get("X-Forwarded-For"); got != "203.0.113.9" {
			t.Errorf("sanitized X-Forwarded-For = %q, want resolved client", got)
		}
		if got := r.Header.Get("Forwarded"); got != "" {
			t.Errorf("Forwarded = %q, want removed", got)
		}
	}))
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.RemoteAddr = "10.0.0.2:4321"
	request.Header.Set("X-Forwarded-For", "192.0.2.99, 203.0.113.9, 10.0.0.1")
	handler.ServeHTTP(httptest.NewRecorder(), request)
}

func TestWrapPrefersForwardedAndFallsBackToPeerForMalformedChain(t *testing.T) {
	for _, test := range []struct {
		name         string
		forwarded    string
		xForwarded   string
		wantClient   string
		wantXForward string
	}{
		{
			name:         "Forwarded takes precedence",
			forwarded:    `for="[2001:db8::8]:443";proto=https, for=10.0.0.1;by=10.0.0.2`,
			xForwarded:   "203.0.113.99",
			wantClient:   "2001:db8::8",
			wantXForward: "2001:db8::8",
		},
		{
			name:         "malformed Forwarded fails closed",
			forwarded:    "for=unknown",
			xForwarded:   "203.0.113.99",
			wantClient:   "10.0.0.2",
			wantXForward: "",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			resolver, err := NewResolver([]string{"10.0.0.0/8"})
			if err != nil {
				t.Fatal(err)
			}
			handler := resolver.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := FromRequest(r); got != test.wantClient {
					t.Errorf("client IP = %q, want %q", got, test.wantClient)
				}
				if got := r.Header.Get("X-Forwarded-For"); got != test.wantXForward {
					t.Errorf("sanitized X-Forwarded-For = %q, want %q", got, test.wantXForward)
				}
			}))
			request := httptest.NewRequest(http.MethodGet, "/", nil)
			request.RemoteAddr = "10.0.0.2:4321"
			request.Header.Set("Forwarded", test.forwarded)
			request.Header.Set("X-Forwarded-For", test.xForwarded)
			handler.ServeHTTP(httptest.NewRecorder(), request)
		})
	}
}

func TestNewResolverRejectsInvalidCIDR(t *testing.T) {
	if _, err := NewResolver([]string{"not-a-cidr"}); err == nil {
		t.Fatal("NewResolver() accepted invalid CIDR")
	}
	if _, err := NewResolver([]string{"0.0.0.0/0"}); err == nil {
		t.Fatal("NewResolver() accepted a CIDR that trusts every IP")
	}
}
