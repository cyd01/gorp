package routing

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/cyd01/gorp/pkg/backend"
	"github.com/cyd01/gorp/pkg/selector"
)

// AddResponseHeaders adds headers to the response.
func (bm *BuiltinMiddleware) AddResponseHeaders(headers map[string]string) backend.ModifyResponse {
	return func(resp *http.Response) error {
		for key, value := range headers {
			resp.Header.Add(key, value)
		}
		return nil
	}
}

// SetResponseHeaders replaces headers in the response.
func (bm *BuiltinMiddleware) SetResponseHeaders(headers map[string]string) backend.ModifyResponse {
	return func(resp *http.Response) error {
		for key, value := range headers {
			resp.Header.Set(key, value)
		}
		return nil
	}
}

// ModifyResponseHeaders replaces headers in the response.
func (bm *BuiltinMiddleware) ModifyResponseHeaders(headers map[string]string) backend.ModifyResponse {
	return func(resp *http.Response) error {
		for key, value := range headers {
			resp.Header.Set(key, value)
		}
		return nil
	}
}

// SetBackendAffinityHeader adds a selector-compatible value unless the
// backend has already supplied the configured header.
func (bm *BuiltinMiddleware) SetBackendAffinityHeader(header string, backendIndex int) backend.ModifyResponse {
	return func(resp *http.Response) error {
		if responseHasHeader(resp, header) {
			return nil
		}
		resp.Header.Set(header, selector.BackendAffinityKey(backendIndex))
		return nil
	}
}

// SetBackendAffinityCookie adds a selector-compatible cookie unless the
// backend has already supplied the cookie.
func (bm *BuiltinMiddleware) SetBackendAffinityCookie(name string, backendIndex int) backend.ModifyResponse {
	return func(resp *http.Response) error {
		for _, cookie := range resp.Cookies() {
			if cookie.Name == name {
				return nil
			}
		}

		value := selector.BackendAffinityKey(backendIndex)
		if responseHasHeader(resp, name) {
			value = resp.Header.Get(name)
		}
		cookie := &http.Cookie{
			Name:     name,
			Value:    value,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
		}
		resp.Header.Add("Set-Cookie", cookie.String())
		return nil
	}
}

func responseHasHeader(resp *http.Response, header string) bool {
	for name := range resp.Header {
		if strings.EqualFold(name, header) {
			return true
		}
	}
	return false
}

// RemoveResponseHeaders removes headers from the response.
func (bm *BuiltinMiddleware) RemoveResponseHeaders(headerNames []string) backend.ModifyResponse {
	return func(resp *http.Response) error {
		for _, name := range headerNames {
			resp.Header.Del(name)
		}
		return nil
	}
}

// AddResponseLocationPrefix adds a prefix to the Location header path.
func (bm *BuiltinMiddleware) AddResponseLocationPrefix(prefix string) backend.ModifyResponse {
	return func(resp *http.Response) error {
		if resp == nil {
			return nil
		}

		location := resp.Header.Get("Location")
		if location == "" {
			return nil
		}

		u, err := url.Parse(location)
		if err != nil {
			return err
		}
		u.Path = prefixLocationPath(prefix, u.Path)
		u.RawPath = ""
		resp.Header.Set("Location", u.String())
		return nil
	}
}

// SetResponseLocationHost replaces the host of an absolute HTTP(S) Location.
func (bm *BuiltinMiddleware) SetResponseLocationHost(host string) backend.ModifyResponse {
	return func(resp *http.Response) error {
		if resp == nil {
			return nil
		}

		location := resp.Header.Get("Location")
		if location == "" {
			return nil
		}

		u, err := url.Parse(location)
		if err != nil {
			return err
		}
		if u.Host == "" {
			return nil
		}

		u.Host = host
		resp.Header.Set("Location", u.String())
		return nil
	}
}

func prefixLocationPath(prefix, path string) string {
	if prefix == "" {
		return path
	}
	if path == "" {
		return prefix
	}
	if prefix == "/" {
		return "/" + strings.TrimLeft(path, "/")
	}
	return strings.TrimRight(prefix, "/") + "/" + strings.TrimLeft(path, "/")
}
