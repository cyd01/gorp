package server

import (
	"fmt"
	"strings"
	"time"

	"github.com/cyd01/gorp/pkg/backend"
	"github.com/cyd01/gorp/pkg/config"
	"github.com/cyd01/gorp/pkg/dynamic"
	"github.com/cyd01/gorp/pkg/helper"
	"github.com/cyd01/gorp/pkg/routing"
	"github.com/cyd01/gorp/pkg/selector"
)

// Build constructs a new server instance from the configuration.
//
// This function does not start any listeners; it only prepares the objects
// required for execution.
func Build(cfg *config.Config) (*Server, error) {
	if err := config.Validate(cfg); err != nil {
		return nil, err
	}
	routes, healthCheckBackends, backends, err := buildRoutesWithHealthChecks(cfg)
	if err != nil {
		return nil, err
	}

	router := buildRouter(routes, cfg.Directory)
	srv := New(cfg, router)
	if err := srv.mocks.Err(); err != nil {
		return nil, fmt.Errorf("invalid mock response code: %w", err)
	}
	srv.healthCheckBackends = healthCheckBackends
	srv.backends = backends
	return srv, nil
}

func buildRouter(routes []*routing.Route, directory string) *routing.Router {
	return routing.New(routes, directory)
}

// buildMiddlewareForListener creates middleware for a specific listener from the configuration.
func buildMiddlewareForListener(middlewareConfigs []config.MiddlewareConfig) ([]routing.Middleware, error) {
	return buildMiddlewareForRoute(middlewareConfigs)
}

func parseDurationOrDefault(value string, fallback time.Duration) time.Duration {
	if value == "" {
		return fallback
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return fallback
	}
	return duration
}

type responseMiddleware struct {
	modifier       backend.ModifyResponse
	affinityHeader string
	withCookie     bool
}

// buildMiddlewareForResponse creates response middleware for a specific route from the configuration.
func buildMiddlewareForResponse(middlewareConfigs []config.MiddlewareConfig) ([]responseMiddleware, error) {
	middlewares := make([]responseMiddleware, 0)
	builtins := routing.NewBuiltinMiddleware()

	for _, mc := range middlewareConfigs {
		if !config.IsResponseMiddleware(mc.Name) {
			if config.IsKnownMiddleware(mc.Name) {
				continue
			}
			return nil, fmt.Errorf("unknown response middleware %q", mc.Name)
		}
		switch strings.ToLower(mc.Name) {
		case "add_response_headers":
			if headerMap, err := helper.ParseStringMap(mc.Config, "headers"); err == nil && len(headerMap) > 0 {
				middlewares = append(middlewares, responseMiddleware{modifier: builtins.AddResponseHeaders(headerMap)})
			}
		case "set_response_headers":
			if headerMap, err := helper.ParseStringMap(mc.Config, "headers"); err == nil && len(headerMap) > 0 {
				middlewares = append(middlewares, responseMiddleware{modifier: builtins.SetResponseHeaders(headerMap)})
			}
		case "modify_response_headers":
			if headerMap, err := helper.ParseStringMap(mc.Config, "headers"); err == nil && len(headerMap) > 0 {
				middlewares = append(middlewares, responseMiddleware{modifier: builtins.ModifyResponseHeaders(headerMap)})
			}
		case "remove_response_headers":
			if names, err := helper.ParseStringSlice(mc.Config, "headers"); err == nil && len(names) > 0 {
				middlewares = append(middlewares, responseMiddleware{modifier: builtins.RemoveResponseHeaders(names)})
			}
		case "add_location_prefix", "add_response_location_prefix":
			if prefix := helper.ParseStringOrDefault(mc.Config, "prefix", ""); prefix != "" {
				middlewares = append(middlewares, responseMiddleware{modifier: builtins.AddResponseLocationPrefix(prefix)})
			}
		case "set_location_host", "replace_location_host", "set_response_location_host":
			if host := helper.ParseStringOrDefault(mc.Config, "host", ""); host != "" {
				middlewares = append(middlewares, responseMiddleware{modifier: builtins.SetResponseLocationHost(host)})
			}
		case "dynamic_response", "response_dynamic":
			source, err := helper.ReadFile(helper.ParseStringOrDefault(mc.Config, "code", ""))
			if err != nil {
				return nil, fmt.Errorf("can not read dynamic response middleware source: %w", err)
			}
			modifier, err := dynamic.Response(string(source))
			if err != nil {
				return nil, fmt.Errorf("dynamic response middleware: %w", err)
			}
			middlewares = append(middlewares, responseMiddleware{modifier: modifier})
		case "response_affinity":
			header := helper.ParseStringOrDefault(mc.Config, "header", "X-Gorp-Backend-Affinity")
			if header == "" {
				header = "X-Gorp-Backend-Affinity"
			}
			middlewares = append(middlewares, responseMiddleware{
				affinityHeader: header,
				withCookie:     helper.ParseBool(mc.Config, "with_cookie", false),
			})
		case "response_throttle":
			bytesPerSecond := int64(helper.ParseInt(mc.Config, "bytes_per_second", 0))
			switch raw := mc.Config["bytes_per_second"].(type) {
			case int64:
				bytesPerSecond = raw
			case uint64:
				if raw <= uint64(1<<63-1) {
					bytesPerSecond = int64(raw)
				}
			case float64:
				if raw > 0 && raw < float64(1<<63) && raw == float64(int64(raw)) {
					bytesPerSecond = int64(raw)
				}
			}
			if bytesPerSecond <= 0 {
				return nil, fmt.Errorf("response_throttle requires a positive bytes_per_second")
			}
			middlewares = append(middlewares, responseMiddleware{modifier: builtins.ThrottleResponse(bytesPerSecond)})
		default:
			return nil, fmt.Errorf("unknown response middleware %q", mc.Name)
		}
	}
	return middlewares, nil
}

// buildMiddlewareForRoute creates middleware for a specific route from the configuration.
func buildMiddlewareForRoute(middlewareConfigs []config.MiddlewareConfig) ([]routing.Middleware, error) {
	middlewares := make([]routing.Middleware, 0)
	builtins := routing.NewBuiltinMiddleware()

	for _, mc := range middlewareConfigs {
		switch strings.ToLower(mc.Name) {
		case "add_prefix", "addprefix":
			if prefix := helper.ParseStringOrDefault(mc.Config, "prefix", ""); len(prefix) > 0 {
				middlewares = append(middlewares, builtins.AddPrefix(prefix))
			}

		case "remove_prefix":
			prefix := helper.ParseStringOrDefault(mc.Config, "prefix", "")
			if prefix == "" {
				return nil, fmt.Errorf("remove_prefix requires a non-empty prefix")
			}
			middlewares = append(middlewares, builtins.RemovePrefix(prefix))

		case "rewrite_path":
			pattern := helper.ParseStringOrDefault(mc.Config, "regex", "")
			replacement := helper.ParseStringOrDefault(mc.Config, "replacement", "")
			middleware, err := builtins.RewritePath(pattern, replacement)
			if err != nil {
				return nil, fmt.Errorf("rewrite_path middleware: %w", err)
			}
			middlewares = append(middlewares, middleware)

		case "redirect":
			status, ok := middlewareInt(mc.Config["status"])
			if !ok {
				return nil, fmt.Errorf("redirect requires a valid status")
			}
			host := helper.ParseStringOrDefault(mc.Config, "host", "")
			pattern := helper.ParseStringOrDefault(mc.Config, "regex", "")
			replacement := helper.ParseStringOrDefault(mc.Config, "replacement", "")
			middleware, err := builtins.Redirect(status, host, pattern, replacement)
			if err != nil {
				return nil, fmt.Errorf("redirect middleware: %w", err)
			}
			middlewares = append(middlewares, middleware)

		case "ip_allow_list", "ipallowlist", "ip_white_list", "ip_whitelist", "ipwhitelist":
			if cidr, err := helper.ParseStringSlice(mc.Config, "sources"); err == nil && len(cidr) > 0 {
				middlewares = append(middlewares, builtins.IPWhitelist(cidr))
			}

		case "method_allow_list", "method_deny_list":
			methods, err := helper.ParseStringSlice(mc.Config, "methods")
			if err != nil {
				return nil, fmt.Errorf("%s requires a methods list: %w", mc.Name, err)
			}
			if strings.EqualFold(mc.Name, "method_allow_list") {
				middlewares = append(middlewares, builtins.MethodAllowList(methods))
			} else {
				middlewares = append(middlewares, builtins.MethodDenyList(methods))
			}

		case "delay":
			if duration, err := helper.ParseDuration(mc.Config, "duration", 0); err == nil && duration > 0 {
				middlewares = append(middlewares, builtins.Delay(duration))
			}

		case "add_request_headers":
			if headerMap, err := helper.ParseStringMap(mc.Config, "headers"); err == nil && len(headerMap) > 0 {
				middlewares = append(middlewares, builtins.AddRequestHeaders(headerMap))
			}

		case "set_request_headers":
			if headerMap, err := helper.ParseStringMap(mc.Config, "headers"); err == nil && len(headerMap) > 0 {
				middlewares = append(middlewares, builtins.SetRequestHeader(headerMap))
			}

		case "modify_request_headers":
			if headerMap, err := helper.ParseStringMap(mc.Config, "headers"); err == nil && len(headerMap) > 0 {
				middlewares = append(middlewares, builtins.ModifyRequestHeaders(headerMap))
			}

		case "remove_request_headers":
			if names, err := helper.ParseStringSlice(mc.Config, "headers"); err == nil && len(names) > 0 {
				middlewares = append(middlewares, builtins.RemoveRequestHeaders(names))
			}

		case "correlation_id":
			uuidtype := helper.ParseStringOrDefault(mc.Config, "type", "")
			middlewares = append(middlewares, builtins.CorrelationID(uuidtype))

		case "distributed_tracing", "tracing", "trace_context":
			middlewares = append(middlewares, builtins.DistributedTracing())

		case "cors":
			if len(mc.Config) == 0 {
				middlewares = append(middlewares, builtins.CORS())
				break
			}
			origins, err := helper.ParseStringSlice(mc.Config, "origins")
			if err != nil {
				return nil, fmt.Errorf("cors middleware: %w", err)
			}
			methods, err := helper.ParseStringSlice(mc.Config, "methods")
			if _, configured := mc.Config["methods"]; configured && err != nil {
				return nil, fmt.Errorf("cors middleware: %w", err)
			}
			headers, err := helper.ParseStringSlice(mc.Config, "headers")
			if _, configured := mc.Config["headers"]; configured && err != nil {
				return nil, fmt.Errorf("cors middleware: %w", err)
			}
			exposeHeaders, err := helper.ParseStringSlice(mc.Config, "expose_headers")
			if _, configured := mc.Config["expose_headers"]; configured && err != nil {
				return nil, fmt.Errorf("cors middleware: %w", err)
			}
			middleware, err := builtins.CORSWithOptions(routing.CORSOptions{
				Origins:       origins,
				Methods:       methods,
				Headers:       headers,
				ExposeHeaders: exposeHeaders,
				Credentials:   helper.ParseBool(mc.Config, "credentials", false),
				MaxAgeSeconds: helper.ParseInt(mc.Config, "max_age", 0),
			})
			if err != nil {
				return nil, fmt.Errorf("cors middleware: %w", err)
			}
			middlewares = append(middlewares, middleware)

		case "log", "logger", "logging":
			middlewares = append(middlewares, builtins.Logging())

		case "rate", "rate_limit", "rate_limiter":
			maxReqs := int(100)
			window := time.Duration(60) * time.Second
			maxReqs = helper.ParseInt(mc.Config, "max_requests", maxReqs)
			if val, err := helper.ParseDuration(mc.Config, "window", window); err == nil {
				window = val
			}
			if extensions, err := helper.ParseStringSlice(mc.Config, "extensions"); err == nil && len(extensions) > 0 {
				middlewares = append(middlewares, builtins.RateLimitExtensions(maxReqs, window, extensions))
			} else {
				middlewares = append(middlewares, builtins.RateLimitSimple(maxReqs, window))
			}

		case "basic_auth", "auth_basic":
			realm := helper.ParseStringOrDefault(mc.Config, "realm", "Restricted")
			users, err := helper.ParseStringMap(mc.Config, "users")
			if err != nil || len(users) == 0 {
				return nil, fmt.Errorf("basic_auth requires a non-empty users map")
			}
			middlewares = append(middlewares, builtins.BasicAuth(realm, users))

		case "token_auth", "auth_token":
			realm := helper.ParseStringOrDefault(mc.Config, "realm", "Restricted")
			tokens, err := helper.ParseStringSlice(mc.Config, "tokens")
			if err != nil || len(tokens) == 0 {
				return nil, fmt.Errorf("token_auth requires a non-empty tokens list")
			}
			header := helper.ParseStringOrDefault(mc.Config, "header", "Authorization")
			prefix := helper.ParseStringOrDefault(mc.Config, "prefix", "Bearer ")
			middlewares = append(middlewares, builtins.TokenAuth(realm, tokens, header, prefix))

		case "auth_openid", "openid_auth", "auth_oidc", "oidc_auth":
			issuer := helper.ParseStringOrDefault(mc.Config, "issuer", "")
			audience := helper.ParseStringOrDefault(mc.Config, "audience", "")
			header := helper.ParseStringOrDefault(mc.Config, "header", "Authorization")
			prefix := helper.ParseStringOrDefault(mc.Config, "prefix", "Bearer ")
			algorithm := helper.ParseStringOrDefault(mc.Config, "algorithm", "RS256")
			removeHeader := helper.ParseBool(mc.Config, "remove_header", false)
			clientID := helper.ParseStringOrDefault(mc.Config, "client_id", "")
			var metadata helper.OpenIDProviderMetadata
			if clientID != "" {
				var err error
				metadata, err = helper.GetOpenIDProviderMetadata(issuer)
				if err != nil {
					return nil, fmt.Errorf("auth_openid login discovery: %w", err)
				}
				if metadata.Issuer != issuer {
					return nil, fmt.Errorf("auth_openid discovery issuer %q does not match configured issuer %q", metadata.Issuer, issuer)
				}
			}
			keys, err := helper.ParseStringSlice(mc.Config, "keys")
			if err != nil || len(keys) == 0 {
				keys, err = helper.GetJWKSPEM(issuer)
				if err != nil {
					return nil, fmt.Errorf("auth_openid requires a non-empty key list, %s", err.Error())
				}
			}
			if clientID == "" {
				middlewares = append(middlewares, builtins.OpenIDAuth(issuer, audience, header, prefix, algorithm, keys, removeHeader))
				break
			}
			loginMiddleware, err := builtins.OpenIDAuthWithLogin(issuer, audience, header, prefix, algorithm, keys, removeHeader, routing.OpenIDLoginConfig{
				ClientID:              clientID,
				ClientSecret:          helper.ParseStringOrDefault(mc.Config, "client_secret", ""),
				RedirectURI:           helper.ParseStringOrDefault(mc.Config, "redirect_uri", ""),
				CallbackPath:          helper.ParseStringOrDefault(mc.Config, "callback_path", ""),
				AuthorizationEndpoint: metadata.AuthorizationEndpoint,
				TokenEndpoint:         metadata.TokenEndpoint,
				CookieName:            helper.ParseStringOrDefault(mc.Config, "cookie_name", ""),
			})
			if err != nil {
				return nil, fmt.Errorf("auth_openid login: %w", err)
			}
			middlewares = append(middlewares, loginMiddleware)

		case "digest_auth", "auth_digest":
			realm := helper.ParseStringOrDefault(mc.Config, "realm", "Restricted")
			users, err := helper.ParseStringMap(mc.Config, "users")
			if err != nil || len(users) == 0 {
				return nil, fmt.Errorf("digest_auth requires a non-empty users map")
			}
			timeout, _ := helper.ParseDuration(mc.Config, "nonce_timeout", 5*time.Minute)
			middlewares = append(middlewares, builtins.DigestAuth(realm, users, timeout))

		case "secure_access", "secureaccess", "access_secure":
			path := helper.ParseStringOrDefault(mc.Config, "path", "")
			if len(path) == 0 {
				return nil, fmt.Errorf("secure_access requires a non-empty path")
			}
			key := helper.ParseStringOrDefault(mc.Config, "key", "this-is-a-very-secure-key")
			redirect := helper.ParseStringOrDefault(mc.Config, "redirect", "/")
			duration, err := helper.ParseDuration(mc.Config, "duration", time.Duration(15)*time.Minute)
			if err != nil {
				duration = time.Duration(15) * time.Minute
			}
			middlewares = append(middlewares, builtins.Secure(path, key, redirect, duration))

		case "dynamic_request", "request_dynamic":
			source, err := helper.ReadFile(helper.ParseStringOrDefault(mc.Config, "code", ""))
			if err != nil {
				return nil, fmt.Errorf("can not read dynamic request middleware source: %w", err)
			}
			middleware, err := dynamic.Request(string(source))
			if err != nil {
				return nil, fmt.Errorf("dynamic request middleware: %w", err)
			}
			middlewares = append(middlewares, middleware)

		case "openapi", "openapi_validate", "openapi_validation":
			filename := helper.ParseStringOrDefault(mc.Config, "file", "")
			middleware, err := routing.OpenAPIMiddleware(filename)
			if err != nil {
				return nil, fmt.Errorf("openapi middleware: %w", err)
			}
			middlewares = append(middlewares, middleware)

		case "prefer_header", "prefer":
			middlewares = append(middlewares, builtins.Prefer())

		case "add_response_headers", "set_response_headers", "modify_response_headers",
			"remove_response_headers", "add_location_prefix", "add_response_location_prefix",
			"set_location_host", "replace_location_host", "set_response_location_host",
			"dynamic_response", "response_dynamic", "response_affinity", "response_throttle":
		default:
			return nil, fmt.Errorf("unknown middleware %q", mc.Name)
		}
	}

	return middlewares, nil
}

func middlewareInt(value any) (int, bool) {
	switch number := value.(type) {
	case int:
		return number, number >= 300 && number <= 308
	case int64:
		if number >= 300 && number <= 308 {
			return int(number), true
		}
	case uint64:
		if number >= 300 && number <= 308 {
			return int(number), true
		}
	case float64:
		if number >= 300 && number <= 308 && number == float64(int(number)) {
			return int(number), true
		}
	}
	return 0, false
}

func buildRoutes(cfg *config.Config) ([]*routing.Route, error) {
	routes, _, _, err := buildRoutesWithHealthChecks(cfg)
	return routes, err
}

func buildRoutesWithHealthChecks(cfg *config.Config) ([]*routing.Route, []*backend.Backend, []*backend.Backend, error) {
	routes := []*routing.Route{}
	healthCheckBackends := []*backend.Backend{}
	allBackends := []*backend.Backend{}
	if cfg == nil {
		return nil, nil, nil, fmt.Errorf("no configuration")
	}
	servicesByName := make(map[string][]config.Backend, len(cfg.Services))
	for _, s := range cfg.Services {
		servicesByName[s.Name] = s.Backends
	}

	for _, r := range cfg.Routes {
		backends := []*backend.Backend{}

		// Get response middleware for the route from the configuration.
		responseMiddlewares, err := buildMiddlewareForResponse(r.Middlewares)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("route %s: %w", r.Name, err)
		}

		backendsConfig := r.Backends
		if len(backendsConfig) == 0 && r.Service != "" {
			backendsConfig = servicesByName[r.Service]
		}
		if len(backendsConfig) == 0 {
			return nil, nil, nil, fmt.Errorf("route %s: no backends configured and no service named %q found", r.Name, r.Service)
		}

		responseBuiltins := routing.NewBuiltinMiddleware()
		for backendIndex, b := range backendsConfig {
			baseTimeout := 30 * time.Second
			if len(b.Timeout) > 0 {
				if d, err := time.ParseDuration(b.Timeout); err == nil {
					baseTimeout = d
				}
			}

			connectTimeout := baseTimeout
			if len(b.ConnectTimeout) > 0 {
				if d, err := time.ParseDuration(b.ConnectTimeout); err == nil {
					connectTimeout = d
				}
			}
			headersTimeout := baseTimeout
			if len(b.HeadersTimeout) > 0 {
				if d, err := time.ParseDuration(b.HeadersTimeout); err == nil {
					headersTimeout = d
				}
			}
			idleTimeout := 90 * time.Second
			if len(b.IdleTimeout) > 0 {
				if d, err := time.ParseDuration(b.IdleTimeout); err == nil {
					idleTimeout = d
				}
			}

			transportCfg := backend.TransportConfig{
				Timeout:        baseTimeout,
				ConnectTimeout: connectTimeout,
				HeadersTimeout: headersTimeout,
				IdleTimeout:    idleTimeout,
				Retries:        b.Retries,
				RetryBackoff:   parseDurationOrDefault(b.RetryBackoff, 100*time.Millisecond),
				Compression:    b.Compression,
				Insecure:       b.TLS.Insecure,
				CAFile:         b.TLS.CAFile,
				CertFile:       b.TLS.CertFile,
				KeyFile:        b.TLS.KeyFile,
				KeyPassphrase:  b.TLS.KeyPassphrase,
				ServerName:     b.TLS.ServerName,
			}
			if b.Auth != nil {
				transportCfg.Auth = &backend.AuthConfig{
					Type:            b.Auth.Type,
					Username:        b.Auth.Username,
					Password:        b.Auth.Password,
					Token:           b.Auth.Token,
					Header:          b.Auth.Header,
					Prefix:          b.Auth.Prefix,
					AccessKeyID:     b.Auth.AccessKeyID,
					SecretAccessKey: b.Auth.SecretAccessKey,
					Region:          b.Auth.Region,
					Service:         b.Auth.Service,
				}
			}
			if b.Proxy != nil && b.Proxy.URL != "" {
				transportCfg.Proxy = &backend.ProxyConfig{
					URL:      b.Proxy.URL,
					Username: b.Proxy.Username,
					Password: b.Proxy.Password,
				}
			}

			transport, err := backend.NewTransport(transportCfg)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("backend %s: %w", b.Name, err)
			}

			be, err := backend.New(b.Name, b.URL, r.PreserveHost, transport)
			if err != nil {
				return nil, nil, nil, err
			}

			be.ConnectTimeout = connectTimeout
			be.HeadersTimeout = headersTimeout
			be.IdleTimeout = idleTimeout
			if b.HealthCheck != nil {
				be.HealthCheckPath = b.HealthCheck.Path
				if be.HealthCheckPath == "" {
					be.HealthCheckPath = "/health"
				}
				be.HealthCheckInterval = parseDurationOrDefault(b.HealthCheck.Interval, 10*time.Second)
				be.HealthCheckTimeout = parseDurationOrDefault(b.HealthCheck.Timeout, 2*time.Second)
				be.Healthy.Store(false)
				healthCheckBackends = append(healthCheckBackends, be)
			}
			allBackends = append(allBackends, be)

			// Add response middleware to the backend.
			if len(responseMiddlewares) > 0 {
				be.ModifyResponse = make([]backend.ModifyResponse, 0, len(responseMiddlewares))
				for _, responseMiddleware := range responseMiddlewares {
					if responseMiddleware.affinityHeader != "" {
						if responseMiddleware.withCookie {
							be.ModifyResponse = append(be.ModifyResponse, responseBuiltins.SetBackendAffinityCookie(responseMiddleware.affinityHeader, backendIndex))
						} else {
							be.ModifyResponse = append(be.ModifyResponse, responseBuiltins.SetBackendAffinityHeader(responseMiddleware.affinityHeader, backendIndex))
						}
					} else {
						be.ModifyResponse = append(be.ModifyResponse, responseMiddleware.modifier)
					}
				}
			}

			backends = append(backends, be)
		}

		// Add middleware for this specific route.
		middlewares, err := buildMiddlewareForRoute(r.Middlewares)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("route %s: %w", r.Name, err)
		}

		routes = append(routes, &routing.Route{
			Name:        r.Name,
			Prefix:      r.Prefix,
			StripPrefix: r.StripPrefix,
			Hosts:       r.Hosts,
			Paths:       r.Paths,
			Endpoints:   r.Endpoints,
			Selector:    selector.New(r.Selector, backends),
			Middleware:  middlewares,
		})
	}

	return routes, healthCheckBackends, allBackends, nil
}
