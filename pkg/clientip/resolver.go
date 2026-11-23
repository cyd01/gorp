package clientip

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
)

type contextKey struct{}

// Resolver derives a client IP from the immediate peer and trusted proxy headers.
type Resolver struct {
	trusted []*net.IPNet
}

// NewResolver constructs a resolver from trusted proxy CIDRs.
func NewResolver(cidrs []string) (*Resolver, error) {
	resolver := &Resolver{trusted: make([]*net.IPNet, 0, len(cidrs))}
	for _, cidr := range cidrs {
		_, network, err := net.ParseCIDR(cidr)
		if err != nil {
			return nil, fmt.Errorf("invalid trusted proxy CIDR %q: %w", cidr, err)
		}
		if prefix, _ := network.Mask.Size(); prefix == 0 {
			return nil, fmt.Errorf("trusted proxy CIDR %q must not trust every IP address", cidr)
		}
		resolver.trusted = append(resolver.trusted, network)
	}
	return resolver, nil
}

// Wrap resolves the client IP and sanitizes forwarding headers before handling a request.
func (resolver *Resolver) Wrap(next http.Handler) http.Handler {
	if resolver == nil {
		return next
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		client, trustedPeer, forwarded := resolver.resolve(r.RemoteAddr, r.Header)
		ctx := context.WithValue(r.Context(), contextKey{}, client)
		r = r.WithContext(ctx)

		r.Header.Del("Forwarded")
		if trustedPeer && forwarded {
			r.Header.Set("X-Forwarded-For", client)
		} else {
			r.Header.Del("X-Forwarded-For")
		}

		next.ServeHTTP(w, r)
	})
}

// FromRequest returns the resolved client IP, or the network peer if unresolved.
func FromRequest(r *http.Request) string {
	if r == nil {
		return ""
	}
	if client, ok := r.Context().Value(contextKey{}).(string); ok && client != "" {
		return client
	}
	return remoteHost(r.RemoteAddr)
}

func (resolver *Resolver) resolve(remoteAddr string, header http.Header) (string, bool, bool) {
	peer := parseAddress(remoteAddr)
	if peer == nil {
		return remoteHost(remoteAddr), false, false
	}
	if !resolver.isTrusted(peer) {
		return peer.String(), false, false
	}

	chain, found, valid := forwardedChain(header)
	if !found || !valid || len(chain) == 0 {
		return peer.String(), true, false
	}

	client := peer
	// Forwarding lists are ordered from the original client to the nearest proxy.
	for i := len(chain) - 1; i >= 0; i-- {
		if !resolver.isTrusted(client) {
			break
		}
		client = chain[i]
	}
	return client.String(), true, true
}

func (resolver *Resolver) isTrusted(ip net.IP) bool {
	for _, network := range resolver.trusted {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

func forwardedChain(header http.Header) ([]net.IP, bool, bool) {
	if values := header.Values("Forwarded"); len(values) > 0 {
		chain, err := parseForwarded(strings.Join(values, ","))
		return chain, true, err == nil
	}
	if values := header.Values("X-Forwarded-For"); len(values) > 0 {
		chain, err := parseXForwardedFor(strings.Join(values, ","))
		return chain, true, err == nil
	}
	return nil, false, false
}

func parseForwarded(value string) ([]net.IP, error) {
	elements, err := splitOutsideQuotes(value, ',')
	if err != nil || len(elements) == 0 {
		return nil, fmt.Errorf("invalid Forwarded header")
	}

	chain := make([]net.IP, 0, len(elements))
	for _, element := range elements {
		parameters, err := splitOutsideQuotes(element, ';')
		if err != nil {
			return nil, fmt.Errorf("invalid Forwarded header")
		}
		var address net.IP
		for _, parameter := range parameters {
			name, value, found := strings.Cut(strings.TrimSpace(parameter), "=")
			if !found {
				return nil, fmt.Errorf("invalid Forwarded parameter")
			}
			if !strings.EqualFold(strings.TrimSpace(name), "for") {
				continue
			}
			if address != nil {
				return nil, fmt.Errorf("duplicate for parameter")
			}
			parsed, err := parseForwardedValue(strings.TrimSpace(value))
			if err != nil {
				return nil, err
			}
			address = parsed
		}
		if address == nil {
			return nil, fmt.Errorf("Forwarded element has no for parameter")
		}
		chain = append(chain, address)
	}
	return chain, nil
}

func parseForwardedValue(value string) (net.IP, error) {
	if strings.HasPrefix(value, `"`) {
		if len(value) < 2 || !strings.HasSuffix(value, `"`) ||
			strings.ContainsAny(value[1:len(value)-1], `"\`) {
			return nil, fmt.Errorf("invalid quoted Forwarded address")
		}
		value = value[1 : len(value)-1]
	} else if strings.ContainsRune(value, '"') {
		return nil, fmt.Errorf("invalid Forwarded address")
	}
	ip := parseAddress(value)
	if ip == nil {
		return nil, fmt.Errorf("Forwarded address is not an IP")
	}
	return ip, nil
}

func parseXForwardedFor(value string) ([]net.IP, error) {
	values := strings.Split(value, ",")
	chain := make([]net.IP, 0, len(values))
	for _, value := range values {
		ip := parseAddress(strings.TrimSpace(value))
		if ip == nil {
			return nil, fmt.Errorf("X-Forwarded-For contains a non-IP value")
		}
		chain = append(chain, ip)
	}
	return chain, nil
}

func parseAddress(value string) net.IP {
	value = strings.TrimSpace(value)
	if ip := net.ParseIP(value); ip != nil {
		return ip
	}
	host, _, err := net.SplitHostPort(value)
	if err == nil {
		return net.ParseIP(host)
	}
	if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
		return net.ParseIP(value[1 : len(value)-1])
	}
	return nil
}

func remoteHost(remoteAddr string) string {
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil {
		return strings.Trim(host, "[]")
	}
	return strings.TrimSpace(remoteAddr)
}

func splitOutsideQuotes(value string, delimiter byte) ([]string, error) {
	var parts []string
	start := 0
	quoted := false
	escaped := false
	for i := 0; i < len(value); i++ {
		switch {
		case escaped:
			escaped = false
		case quoted && value[i] == '\\':
			escaped = true
		case value[i] == '"':
			quoted = !quoted
		case value[i] == delimiter && !quoted:
			parts = append(parts, value[start:i])
			start = i + 1
		}
	}
	if quoted || escaped {
		return nil, fmt.Errorf("unclosed quoted value")
	}
	parts = append(parts, value[start:])
	for _, part := range parts {
		if strings.TrimSpace(part) == "" {
			return nil, fmt.Errorf("empty list value")
		}
	}
	return parts, nil
}
