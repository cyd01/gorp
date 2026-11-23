package routing

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type CORSOptions struct {
	Origins       []string
	Methods       []string
	Headers       []string
	ExposeHeaders []string
	Credentials   bool
	MaxAgeSeconds int
}

type corsOrigin struct {
	origin string
	scheme string
	host   string
	port   string
	suffix string
}

func corsWithOptions(options CORSOptions) (Middleware, error) {
	if len(options.Origins) == 0 {
		return nil, fmt.Errorf("cors requires at least one origin")
	}
	if options.MaxAgeSeconds < 0 {
		return nil, fmt.Errorf("cors max_age must not be negative")
	}
	if options.Credentials && containsString(options.Origins, "*") {
		return nil, fmt.Errorf("cors credentials cannot be enabled with wildcard origin \"*\"")
	}
	for _, method := range options.Methods {
		if !isHTTPToken(method) {
			return nil, fmt.Errorf("invalid cors method %q", method)
		}
	}
	for _, headers := range [][]string{options.Headers, options.ExposeHeaders} {
		for _, header := range headers {
			if header != "*" && !isHTTPToken(header) {
				return nil, fmt.Errorf("invalid cors header name %q", header)
			}
		}
	}

	origins := make([]corsOrigin, 0, len(options.Origins))
	for _, value := range options.Origins {
		origin, err := parseCORSOrigin(value)
		if err != nil {
			return nil, fmt.Errorf("invalid cors origin %q: %w", value, err)
		}
		origins = append(origins, origin)
	}

	methods := options.Methods
	if len(methods) == 0 {
		methods = []string{
			http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
			http.MethodPatch, http.MethodDelete, http.MethodOptions,
		}
	}
	headers := options.Headers

	allowMethods := strings.Join(methods, ", ")
	allowHeaders := strings.Join(headers, ", ")
	exposeHeaders := strings.Join(options.ExposeHeaders, ", ")

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestOrigin := r.Header.Get("Origin")
			if requestOrigin == "" {
				next.ServeHTTP(w, r)
				return
			}

			addVary(w.Header(), "Origin")
			if isCORSPreflight(r) {
				addVary(w.Header(), "Access-Control-Request-Method")
				addVary(w.Header(), "Access-Control-Request-Headers")
			}
			allowedOrigin, ok := matchCORSOrigin(origins, requestOrigin)
			if !ok {
				if isCORSPreflight(r) {
					http.Error(w, "CORS origin not allowed", http.StatusForbidden)
					return
				}
				next.ServeHTTP(w, r)
				return
			}

			if isCORSPreflight(r) {
				if !containsFold(methods, r.Header.Get("Access-Control-Request-Method")) {
					http.Error(w, "CORS method not allowed", http.StatusForbidden)
					return
				}
				requestedHeaders := parseHeaderTokens(r.Header.Get("Access-Control-Request-Headers"))
				if !corsHeadersAllowed(headers, requestedHeaders) {
					http.Error(w, "CORS headers not allowed", http.StatusForbidden)
					return
				}

				setCORSResponseHeaders(w.Header(), allowedOrigin, allowMethods, allowHeaders, exposeHeaders, options.Credentials)
				if len(requestedHeaders) > 0 && containsFold(headers, "*") && !options.Credentials {
					w.Header().Set("Access-Control-Allow-Headers", strings.Join(requestedHeaders, ", "))
				}
				if options.MaxAgeSeconds > 0 {
					w.Header().Set("Access-Control-Max-Age", strconv.Itoa(options.MaxAgeSeconds))
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}

			setCORSResponseHeaders(w.Header(), allowedOrigin, allowMethods, allowHeaders, exposeHeaders, options.Credentials)
			next.ServeHTTP(w, r)
		})
	}, nil
}

func parseCORSOrigin(value string) (corsOrigin, error) {
	if value == "*" {
		return corsOrigin{origin: "*"}, nil
	}
	if value == "null" {
		return corsOrigin{origin: "null"}, nil
	}

	wildcard := strings.Contains(value, "://*.")
	parseValue := value
	if wildcard {
		parseValue = strings.Replace(value, "://*.", "://cors-wildcard.", 1)
	}
	parsed, err := url.Parse(parseValue)
	if err != nil {
		return corsOrigin{}, fmt.Errorf("must be an http(s) origin with no path, query, or fragment")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if (scheme != "http" && scheme != "https") ||
		parsed.Host == "" || parsed.User != nil || parsed.Path != "" ||
		parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Opaque != "" {
		return corsOrigin{}, fmt.Errorf("must be an http(s) origin with no path, query, or fragment")
	}
	host := strings.ToLower(parsed.Hostname())
	port := parsed.Port()
	port = normalizeCORSOriginPort(scheme, port)
	if host == "" {
		return corsOrigin{}, fmt.Errorf("host is empty")
	}
	if net.ParseIP(host) == nil {
		if strings.Contains(host, "*") || strings.ContainsAny(host, " /\\") {
			return corsOrigin{}, fmt.Errorf("invalid host")
		}
	}

	result := corsOrigin{
		origin: scheme + "://" + parsed.Host,
		scheme: scheme,
		host:   host,
		port:   port,
	}
	if wildcard {
		if net.ParseIP(host) != nil || !strings.HasPrefix(host, "cors-wildcard.") {
			return corsOrigin{}, fmt.Errorf("wildcard must be a hostname pattern like https://*.example.com")
		}
		result.suffix = strings.TrimPrefix(host, "cors-wildcard")
		if result.suffix == "." || result.suffix == "" {
			return corsOrigin{}, fmt.Errorf("wildcard must specify a domain suffix")
		}
		result.host = ""
	}
	return result, nil
}

func matchCORSOrigin(allowed []corsOrigin, requestOrigin string) (string, bool) {
	if requestOrigin == "null" {
		for _, origin := range allowed {
			if origin.origin == "null" {
				return requestOrigin, true
			}
		}
		return "", false
	}

	request, err := url.Parse(requestOrigin)
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(request.Scheme)
	if (scheme != "http" && scheme != "https") ||
		request.Host == "" || request.User != nil || request.Path != "" ||
		request.RawQuery != "" || request.Fragment != "" {
		return "", false
	}
	host := strings.ToLower(request.Hostname())
	port := normalizeCORSOriginPort(scheme, request.Port())
	for _, origin := range allowed {
		if origin.origin == "*" {
			return "*", true
		}
		if origin.scheme != scheme || origin.port != port {
			continue
		}
		if origin.suffix != "" {
			if strings.HasSuffix(host, origin.suffix) && host != strings.TrimPrefix(origin.suffix, ".") {
				return requestOrigin, true
			}
			continue
		}
		if origin.host == host {
			return requestOrigin, true
		}
	}
	return "", false
}

func normalizeCORSOriginPort(scheme, port string) string {
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		return ""
	}
	return port
}

func isHTTPToken(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range []byte(value) {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') || strings.ContainsRune("!#$%&'*+-.^_`|~", rune(char)) {
			continue
		}
		return false
	}
	return true
}

func setCORSResponseHeaders(header http.Header, origin, methods, allowedHeaders, exposedHeaders string, credentials bool) {
	header.Set("Access-Control-Allow-Origin", origin)
	header.Set("Access-Control-Allow-Methods", methods)
	if allowedHeaders != "" {
		header.Set("Access-Control-Allow-Headers", allowedHeaders)
	}
	if exposedHeaders != "" {
		header.Set("Access-Control-Expose-Headers", exposedHeaders)
	}
	if credentials {
		header.Set("Access-Control-Allow-Credentials", "true")
	}
}

func corsHeadersAllowed(allowed, requested []string) bool {
	if len(requested) == 0 {
		return true
	}
	if containsFold(allowed, "*") {
		return true
	}
	for _, requestedHeader := range requested {
		if !containsFold(allowed, requestedHeader) {
			return false
		}
	}
	return true
}

func parseHeaderTokens(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	tokens := make([]string, 0, len(parts))
	for _, part := range parts {
		if token := strings.TrimSpace(part); token != "" {
			tokens = append(tokens, token)
		}
	}
	return tokens
}

func containsFold(values []string, value string) bool {
	for _, candidate := range values {
		if strings.EqualFold(candidate, value) {
			return true
		}
	}
	return false
}

func containsString(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func addVary(header http.Header, value string) {
	for _, existing := range header.Values("Vary") {
		for _, item := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(item), value) {
				return
			}
		}
	}
	header.Add("Vary", value)
}

func isCORSPreflight(r *http.Request) bool {
	return r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""
}
