package routing

import (
	"net/http"
	"testing"

	"github.com/cyd01/gorp/pkg/selector"
)

func TestAddResponseLocationPrefix(t *testing.T) {
	tests := []struct {
		name     string
		location string
		want     string
	}{
		{name: "missing location", want: ""},
		{name: "path", location: "/login?next=/home#form", want: "/prefix/login?next=/home#form"},
		{name: "absolute http uri", location: "http://backend.example/login", want: "http://backend.example/prefix/login"},
		{name: "absolute https uri", location: "https://backend.example/login", want: "https://backend.example/prefix/login"},
		{name: "prefix slash", location: "/login", want: "/prefix/login"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := &http.Response{Header: make(http.Header)}
			if test.location != "" {
				response.Header.Set("Location", test.location)
			}

			if err := (&BuiltinMiddleware{}).AddResponseLocationPrefix("/prefix/")(response); err != nil {
				t.Fatalf("AddResponseLocationPrefix() error = %v", err)
			}
			if got := response.Header.Get("Location"); got != test.want {
				t.Fatalf("Location = %q, want %q", got, test.want)
			}
		})
	}
}

func TestSetResponseLocationHost(t *testing.T) {
	tests := []struct {
		name     string
		location string
		want     string
	}{
		{name: "missing location", want: ""},
		{name: "relative path", location: "/login", want: "/login"},
		{name: "absolute http uri", location: "http://backend.example/login?next=/home#form", want: "http://public.example/login?next=/home#form"},
		{name: "absolute https uri", location: "https://backend.example:8443/login", want: "https://public.example/login"},
		{name: "other scheme", location: "ftp://backend.example/file", want: "ftp://public.example/file"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := &http.Response{Header: make(http.Header)}
			if test.location != "" {
				response.Header.Set("Location", test.location)
			}

			if err := (&BuiltinMiddleware{}).SetResponseLocationHost("public.example")(response); err != nil {
				t.Fatalf("SetResponseLocationHost() error = %v", err)
			}
			if got := response.Header.Get("Location"); got != test.want {
				t.Fatalf("Location = %q, want %q", got, test.want)
			}
		})
	}
}

func TestSetBackendAffinityHeader(t *testing.T) {
	middleware := (&BuiltinMiddleware{}).SetBackendAffinityHeader("X-Affinity", 2)

	t.Run("adds marker when header is absent", func(t *testing.T) {
		response := &http.Response{Header: make(http.Header)}
		if err := middleware(response); err != nil {
			t.Fatalf("SetBackendAffinityHeader() error = %v", err)
		}
		if got, want := response.Header.Get("X-Affinity"), selector.BackendAffinityKey(2); got != want {
			t.Fatalf("X-Affinity = %q, want %q", got, want)
		}
	})

	t.Run("preserves existing header", func(t *testing.T) {
		response := &http.Response{Header: http.Header{"X-Affinity": {""}}}
		if err := middleware(response); err != nil {
			t.Fatalf("SetBackendAffinityHeader() error = %v", err)
		}
		if got := response.Header.Get("X-Affinity"); got != "" {
			t.Fatalf("X-Affinity = %q, want existing empty value", got)
		}
		if _, exists := response.Header["X-Affinity"]; !exists {
			t.Fatal("existing header was removed")
		}
	})
}

func TestSetBackendAffinityCookie(t *testing.T) {
	middleware := (&BuiltinMiddleware{}).SetBackendAffinityCookie("X-Affinity", 2)

	t.Run("adds marker cookie", func(t *testing.T) {
		response := &http.Response{Header: make(http.Header)}
		if err := middleware(response); err != nil {
			t.Fatalf("SetBackendAffinityCookie() error = %v", err)
		}
		cookies := response.Cookies()
		if len(cookies) != 1 {
			t.Fatalf("response cookies = %d, want one", len(cookies))
		}
		cookie := cookies[0]
		if cookie.Name != "X-Affinity" || cookie.Value != selector.BackendAffinityKey(2) {
			t.Fatalf("affinity cookie = %q=%q", cookie.Name, cookie.Value)
		}
		if cookie.Path != "/" || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode {
			t.Fatalf("affinity cookie attributes = %#v", cookie)
		}
		if response.Header.Get("X-Affinity") != "" {
			t.Fatal("SetBackendAffinityCookie() unexpectedly added an affinity header")
		}
	})

	t.Run("preserves backend cookie", func(t *testing.T) {
		response := &http.Response{Header: make(http.Header)}
		response.Header.Add("Set-Cookie", (&http.Cookie{Name: "X-Affinity", Value: "upstream"}).String())
		if err := middleware(response); err != nil {
			t.Fatalf("SetBackendAffinityCookie() error = %v", err)
		}
		cookies := response.Cookies()
		if len(cookies) != 1 || cookies[0].Value != "upstream" {
			t.Fatalf("response cookies = %#v, want the upstream affinity cookie", cookies)
		}
	})
}
