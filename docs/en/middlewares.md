# Middlewares

Middlewares allow you to modify a request, control access, or modify the response.

## Where to place them?

### Listener

```yaml
listeners:
  - name: https
    type: https
    address: ":443"
    middlewares:
      - name: logging
```

The middleware is applied to all routes of this listener.

### Route

```yaml
routes:
  - name: admin
    prefix: "/admin"
    middlewares:
      - name: basic_auth
        config:
          users:
            admin: change-me
    backends:
      - name: app
        url: "http://127.0.0.1:8000"
```

Response middlewares are configured at the route level.

## Basic Authentication

```yaml
- name: basic_auth
  config:
    realm: "Restricted"
    users:
      alice: "secret"
      bob: "password"
```

The client must provide `Authorization: Basic ...`. In case of failure, GORP returns `401` and `WWW-Authenticate`.

## Digest Authentication

```yaml
- name: digest_auth
  config:
    realm: "Restricted"
    users:
      alice: "secret"
    nonce_timeout: "5m"
```

The mechanism uses Digest with `MD5` and `qop="auth"`. The nonce expires according to `nonce_timeout` (5 minutes by default).

## Token Authentication

```yaml
- name: token_auth
  config:
    realm: "API"
    tokens:
      - "token-one"
      - "token-two"
    header: "Authorization"
    prefix: "Bearer "
```

The header and prefix can be customized:

```yaml
header: "X-API-Key"
prefix: ""
```

## OpenID Connect / JWT

```yaml
- name: auth_openid
  config:
    issuer: "https://issuer.example.com"
    audience: "api://default"
    algorithm: "RS256"
    header: "Authorization"
    prefix: "Bearer "
    remove_header: false
    keys:
      - |
        -----BEGIN PUBLIC KEY-----
        ...
        -----END PUBLIC KEY-----
```

The middleware verifies the JWT structure, algorithm, signature, `exp`, `nbf`, `iss` and `aud` according to the provided parameters.

If `keys` is absent, GORP attempts to retrieve the public keys via the configured provider.

To enable interactive browser sign-in as well, add `client_id` and `redirect_uri`:

```yaml
- name: auth_openid
  config:
    issuer: "https://openid.example.com"
    audience: "api://default"
    client_id: "id-222222"
    client_secret: "..." # optional for a public PKCE client; do not commit the real value
    redirect_uri: "https://app.example.com/oidc/callback"
    callback_path: "/oidc/callback" # optional; path seen after strip_prefix
    cookie_name: "gorp_oidc_session" # optional
```

The provider must expose `/.well-known/openid-configuration` with authorization
and token endpoints. Register the callback URI with the provider and ensure it
matches a GORP route protected by this middleware. If that route uses
`strip_prefix`, set `callback_path` to the remaining path seen by the middleware.
For `GET` requests accepting `text/html`, GORP uses Authorization Code + PKCE,
validates the ID token, and
creates an `HttpOnly`, `Secure`, `SameSite=Lax` session cookie that expires with
the token. It then returns the browser to the originally requested page. The
session cookie is not forwarded to the backend; its ID token is sent as a Bearer
token unless `remove_header: true`.

Requests without a session that do not accept `text/html` still receive
`401 Unauthorized`. `SameSite=Lax` does not replace application-level CSRF
protection for state-changing operations. Use HTTPS callback and issuer URLs in
production, and protect `client_secret` like any other configuration secret.

## IP Whitelist

```yaml
- name: ip_whitelist
  config:
    sources:
      - "10.0.0.0/8"
      - "192.168.10.0/24"
```

An address that does not match any CIDR receives `403 Forbidden`.

By default, the middleware checks the network peer in `RemoteAddr`. To use a
load balancer's client address, configure `trusted_proxies` on that HTTP
listener. Forwarding headers are ignored unless the immediate peer is trusted;
see [HTTP limits and timeouts](./listeners.md#http-limits-and-timeouts).

## HTTP Method Filtering

### Allow a list of methods

```yaml
- name: method_allow_list
  config:
    methods:
      - GET
      - POST
```

Only listed methods are passed to the next middleware. Any other method
receives `405 Method Not Allowed` with an `Allow` header containing the
configured list.

### Deny a list of methods

```yaml
- name: method_deny_list
  config:
    methods:
      - DELETE
      - TRACE
```

Listed methods receive `403 Forbidden`; all other methods continue through the
middleware chain. Method names are compared exactly, as defined by HTTP.

## Rate limiting

```yaml
- name: rate_limit
  config:
    max_requests: 100
    window: "1m"
```

The counter is local to the process and indexed by source IP. Once the quota is exceeded, the response is `429 Too Many Requests`. When `trusted_proxies` is configured on the listener, this uses the resolved client IP; otherwise, it uses the network peer.

To limit only certain paths:

```yaml
- name: rate_limit
  config:
    max_requests: 20
    window: "1m"
    extensions:
      - "/api/*"
      - "*.json"
```

The name `extensions` is historical: it actually refers to wildcard path patterns.

Default values: `100` requests per `60s`.

## Correlation

```yaml
- name: correlation_id
  config:
    type: uuidV7
```

Accepted types: `uuid`, `uuidV4`, `uuidV6`, `uuidV7`.

The middleware adds `X-Correlation-Id` if the client has not provided it and also returns it in the response.

To ensure the logger uses this identifier, place `correlation_id` before `logging`.

## Logging

```yaml
- name: logging
```

Aliases: `log`, `logger`.

The logger writes the method, URI, remote address, HTTP status, duration,
route, backend, and any correlation ID. Logging never reads or buffers the
request or response body, so streaming is preserved.

## Distributed tracing

```yaml
- name: distributed_tracing
```

Aliases: `tracing`, `trace_context`.

The middleware reads and propagates the W3C `traceparent` header. It creates a new Span ID and transmits a new `traceparent` to the backend.

It does not transmit spans to a collector: it only ensures the creation and propagation of the context.

## Request Headers

### Add

```yaml
- name: add_request_headers
  config:
    headers:
      X-Source: gorp
```

### Replace

```yaml
- name: set_request_headers
  config:
    headers:
      X-Source: gorp
```

### Modify

```yaml
- name: modify_request_headers
  config:
    headers:
      User-Agent: gorp
```

### Remove

```yaml
- name: remove_request_headers
  config:
    headers:
      - Accept
      - X-Debug
```

Header values must be strings.

## CORS

With no configuration, the middleware preserves its historical permissive behavior: it adds CORS headers and responds directly with `200` to `OPTIONS` requests.

```yaml
- name: cors
```

To enable a configurable policy, provide a list of allowed origins. Patterns such as `https://*.example.com` allow subdomains, but not `example.com` itself. Omitted options do not allow custom request headers and use the common methods as defaults.

```yaml
- name: cors
  config:
    origins:
      - https://app.example.com
      - https://*.trusted.example
    methods: [GET, POST, PUT, DELETE]
    headers: [Authorization, Content-Type, X-Request-ID]
    expose_headers: [X-Request-ID]
    credentials: true
    max_age: 600
```

`max_age` is expressed in seconds. Disallowed preflight requests (`OPTIONS` with `Access-Control-Request-Method`) receive `403`. A real request from a disallowed origin continues to the backend, but without an `Access-Control-Allow-Origin` header. `credentials` defaults to `false` and cannot be combined with the `*` origin. Set origins explicitly to use configurable mode.

## Path Prefixing

```yaml
- name: add_prefix
  config:
    prefix: "/internal"
```

The prefix is added to `r.URL.Path` before the rest of the chain.

To remove a matching prefix from the path sent to the backend:

```yaml
- name: remove_prefix
  config:
    prefix: "/internal"
```

The prefix is removed only when it appears at the start of the path. If this
leaves an empty path, it is replaced with `/`.

## Regex path rewrite

```yaml
- name: rewrite_path
  config:
    regex: "^/legacy/(.*)$"
    replacement: "/api/${1}"
```

The pattern uses Go regular expressions (RE2 syntax). All matches in the path are replaced; capture groups use `$1` or `${name}`. The query string is unchanged. Since the route has already been selected, this only changes the path sent to the backend and does not trigger a different route.

## Redirects

`redirect` sends a redirect to the client without calling the backend. Supported
status codes are `301`, `302`, `303`, `307`, and `308`. Configure a `host`, a
`regex`/`replacement` pair, or both. The query string is preserved.

Redirect a prefix-based route and rewrite its path:

```yaml
- name: redirect
  config:
    status: 302
    regex: "^/old/(.*)$"
    replacement: "/new/${1}"
```

Redirect a route selected by `Host`, replacing both the host and path:

```yaml
routes:
  - name: old-domain
    hosts:
      - "old.example.com"
    middlewares:
      - name: redirect
        config:
          status: 308
          host: "www.example.com"
          regex: "^/old/(.*)$"
          replacement: "/new/${1}"
    backends:
      - name: unused-for-redirect
        url: "http://127.0.0.1:8000"
```

When a target `host` is set, the `http` or `https` scheme is taken from the
incoming connection. Routes are selected before middleware runs, so rewriting
does not select a different route. Middleware order matters: a redirect uses
the path produced by any middleware placed before it.

## Artificial Delay

```yaml
- name: delay
  config:
    duration: "250ms"
```

Useful for testing and latency simulation.

## Secure access

```yaml
- name: secure_access
  config:
    path: "/unlock"
    key: "long-secret"
    redirect: "/"
    duration: "15m"
```

A request to `/unlock` obtains a signed cookie, then subsequent requests using this cookie can pass.

The cookie is tied to the User-Agent. Without a valid cookie, the middleware returns `410 Gone`.

## OpenAPI

```yaml
- name: openapi
  config:
    file: "/etc/gorp/openapi.yaml"
```

The contract is loaded during configuration construction. An invalid contract causes loading to fail.

Requests are checked according to path, method, parameters, and body. A non-existent operation can produce `404` or `405`, while a non-compliant request can produce `400`.

The file can also be referenced via HTTP(S) or `file://`.

**This middleware does not preserve request-body streaming** when an OpenAPI operation declares a `requestBody` and the request contains a body: the validator reads the entire body into memory for validation, then rebuilds it from memory before forwarding the request to the backend. Memory use therefore depends on body size. Configure `max_request_body_size` to bound it; without that setting, the complete body may be loaded into memory.

## Dynamic Go Middleware

### Request

```yaml
- name: dynamic_request
  config:
    code: |
      package dynamic

      import "net/http"

      func Middleware(next http.Handler) http.Handler {
          return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
              r.Header.Set("X-From-Dynamic", "true")
              next.ServeHTTP(w, r)
          })
      }
```

### Response

```yaml
- name: dynamic_response
  config:
    code: |
      package dynamic

      import "net/http"

      func Middleware(response *http.Response) error {
          response.Header.Set("X-From-Dynamic", "true")
          return nil
      }
```

The code is interpreted with Yaegi at configuration load time. A syntax, compilation, or signature error causes this configuration to fail.

Streaming behavior depends on the supplied code. A request middleware can consume or buffer `r.Body`; a response middleware can read or replace `response.Body`. Streaming is preserved only if the code does not consume the body before continuing or replace it with a buffered copy.

> A dynamic middleware executes code provided by the configuration. Therefore, treat the configuration file as privileged code.

## Streaming compatibility

Other than OpenAPI and user-provided dynamic code as described above, built-in middlewares do not read or buffer request or response bodies. Built-in request middlewares operate on headers, URLs, metadata, or access control; built-in response middlewares operate on headers or wrap the body. `logging` and `response_throttle` preserve streaming.

## Response Middlewares

### Add / Set / Modify

```yaml
- name: add_response_headers
  config:
    headers:
      X-Backend: application
```

Variants are:

- `add_response_headers`;
- `set_response_headers`;
- `modify_response_headers`;
- `remove_response_headers`.

### Location Prefixing

```yaml
- name: add_location_prefix
  config:
    prefix: "/private"
```

### Replace Location Host

```yaml
- name: set_location_host
  config:
    host: "public.example.com"
```

Relative URLs are not modified by `set_location_host`.

### Response affinity

```yaml
routes:
  - name: app
    selector:
      type: header
      config:
        name: "X-Gorp-Backend-Affinity"
    middlewares:
      - name: response_affinity
        config:
          header: "X-Gorp-Backend-Affinity"
          with_cookie: true
    backends:
      - name: app-1
        url: "http://127.0.0.1:8001"
      - name: app-2
        url: "http://127.0.0.1:8002"
```

If the backend has not already set the header, GORP creates an opaque marker for the selected backend. By default (`with_cookie: false`), it adds the marker to the header; the client must send it back in the header of subsequent requests. With `with_cookie: true`, GORP instead sends a cookie with the same name as `header`. The cookie is `HttpOnly`, `SameSite=Lax`, and scoped to `/`, so browsers send it automatically.

The header or cookie name is configurable with `header`; it defaults to `X-Gorp-Backend-Affinity`. If the backend response already contains the corresponding header or cookie, GORP preserves it. For cookie mode, configure a `cookie` selector with the same name. This middleware cannot change the routing of the current request because backend selection happens before its response is received.

```yaml
selector:
  type: cookie
  config:
    name: "X-Gorp-Backend-Affinity"
```

## Throttling response bandwidth

```yaml
- name: response_throttle
  config:
    bytes_per_second: 1024
```

Each backend response body is streamed at the configured number of bytes per second. Configure this middleware on a route.
