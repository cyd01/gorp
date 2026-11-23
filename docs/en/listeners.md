# Listeners

A **listener** defines how GORP receives connections. The `type` field determines the protocol.

| Type | Usage |
|---|---|
| `http` | Classic HTTP/1.1 |
| `https` | HTTPS |
| `dynamic` | HTTPS with dynamically generated certificate via SNI |
| `http3` | HTTP/3 over QUIC |
| `httpmulti` / `multi` | Plain HTTP + TLS on the same port |
| `tcp` | Raw TCP, with optional TLS/SNI |
| `unix` | HTTP over Unix socket |
| `unix_tcp` | TCP over Unix socket |
| `proxy` | HTTP proxy |
| `proxy_tls` | HTTP proxy under TLS |
| `mitm` | HTTP proxy with CA-based HTTPS interception |
| `socks5` | SOCKS5 proxy |
| `mock` | simulated HTTP responses, without an upstream |
| `mocksrv` | simulated HTTP responses with routing and scenarios |

An unknown listener type is rejected during configuration validation.

## HTTP

```yaml
listeners:
  - name: http
    type: http
    address: ":8080"
```

The listener uses global HTTP routes.

### HTTP CONNECT

An HTTP listener also accepts `CONNECT`. The client does not freely choose the destination: GORP uses the backend of the selected route and opens the tunnel to it.

## Mock listener

The `mock` listener responds directly without an upstream and supports static
or dynamic response scenarios. See [Mock listener](mock.md) for configuration,
request overrides, TLS, and the admin API.

## HTTPS

```yaml
listeners:
  - name: https
    type: https
    address: ":8443"
    tls:
      cert_file: "/etc/gorp/tls/server.crt"
      key_file: "/etc/gorp/tls/server.key"
```

See [TLS and mTLS](tls.md).

## HTTP/3

```yaml
listeners:
  - name: http3
    type: http3
    address: ":8443"
    tls:
      cert_file: "/etc/gorp/tls/server.crt"
      key_file: "/etc/gorp/tls/server.key"
```

The HTTP/3 listener uses QUIC. The port must therefore be accessible via UDP.

## Unix domain sockets

Use `unix` for HTTP over a Unix socket. The `address` is the socket path:

```yaml
listeners:
  - name: local-http
    type: unix
    address: "/run/gorp/http.sock"
```

The HTTP listener uses the same routes and middlewares as a TCP HTTP listener.
GORP removes its socket file during shutdown and cleans up a stale socket at
startup; it does not overwrite an active socket or a regular file. Filesystem
permissions control which local users can connect.

Use `unix_tcp` for a raw TCP stream over a Unix socket; its backend and
optional TLS/SNI routing work like a `tcp` listener. See
[TCP, TLS, and SNI](tcp.md).

## HTTP multi-protocol

`httpmulti` (or `multi`) allows sharing a port between plain HTTP and TLS. GORP looks at the start of the connection to determine if it begins with a TLS handshake.

```yaml
listeners:
  - name: multi
    type: httpmulti
    address: ":8080"
    tls:
      cert_file: "/etc/gorp/tls/server.crt"
      key_file: "/etc/gorp/tls/server.key"
```

This mode accepts HTTP/1.1, HTTP/2 in plain text and, when TLS is used, HTTP/1.1 and HTTP/2 negotiated via TLS. It can be useful when the same port must accept multiple forms of HTTP traffic.

## Dynamic HTTPS

The `dynamic` type uses a **CA** to generate a certificate on the fly corresponding to the requested SNI:

```yaml
listeners:
  - name: intercept
    type: dynamic
    address: ":8443"
    tls:
      cert_file: "/etc/gorp/ca/ca.crt"
      key_file: "/etc/gorp/ca/ca.key"
      key_passphrase: "change-me"
```

Here `cert_file` and `key_file` designate the signing CA, not a classic server certificate. Clients must trust this CA.

A generated certificate is associated with the SNI name. The cache keeps up to 1024 certificates and each generated certificate is valid for 24 hours.

`ca_file` can additionally be used to enforce a client certificate. The `dynamic` path does not configure CRL/OCSP for these client certificates.

## MITM proxy

The `mitm` listener is an HTTP proxy that intercepts HTTPS `CONNECT` tunnels.
It generates certificates on demand from the configured CA, decrypts requests,
applies the listener middlewares, and forwards them to their HTTPS destinations.
Clients must explicitly trust this CA. As with `dynamic`, `cert_file` and
`key_file` refer to the signing CA rather than a server certificate. Decrypted
requests use HTTP/1.1.

```yaml
listeners:
  - name: intercept
    type: mitm
    address: ":3128"
    tls:
      cert_file: "/etc/gorp/ca/ca.crt"
      key_file: "/etc/gorp/ca/ca.key"
      key_passphrase: "change-me"
    middlewares:
      - name: add_request_headers
        config:
          headers:
            X-Intercepted-By: gorp
```

The proxy can also be protected with `users` and use an upstream proxy
configuration with `proxy`. Middlewares apply to ordinary HTTP requests and
decrypted HTTPS requests; CONNECT tunnels are therefore not opaque TCP streams.

## HTTP limits and timeouts

HTTP listeners support per-listener timeouts, an active-request limit, and a
request-body size limit. `max_request_body_size` also applies to ordinary HTTP
requests handled by `proxy`, `proxy_tls`, and `mitm` listeners, but not to
opaque `CONNECT` tunnels.

```yaml
listeners:
  - name: public
    type: https
    address: ":443"
    read_header_timeout: "5s"
    write_timeout: "60s"
    idle_timeout: "120s"
    max_connections: 500
    max_request_body_size: 10485760
    trusted_proxies:
      - "10.0.0.0/8"
```

- `read_header_timeout`, `write_timeout`, and `idle_timeout` configure the
  corresponding HTTP server timeouts.
- `max_connections` limits concurrently handled HTTP requests for this
  listener. A value of `0` disables this limit. For TCP listeners, it limits
  accepted TCP connections instead.
- `max_request_body_size` is the maximum request body size in bytes. A known
  `Content-Length` above the limit is rejected immediately with
  `413 Request Entity Too Large`. Bodies with unknown length are limited while
  streaming, without buffering; a detected overflow interrupts the transfer
  and returns `413`. The upstream may already have received part of the body,
  and an upstream response that has already started cannot be replaced.
- `trusted_proxies` is an optional list of proxy CIDRs for HTTP listeners.
  Forwarded client addresses are used only when the immediate network peer is
  inside one of these CIDRs. GORP prefers RFC `Forwarded`; it uses
  `X-Forwarded-For` only when `Forwarded` is absent. It walks the selected chain
  from right to left until the first untrusted address. Invalid chains fall
  back to the immediate peer. Without a trusted proxy, forwarding headers are
  ignored. Incoming `Forwarded` is removed, and incoming `X-Forwarded-For` is
  removed or normalized before proxying. Configure only load balancers that
  set or append forwarding headers reliably; do not trust networks that also
  contain untrusted clients. This setting is supported for IP-based HTTP
  listeners, not Unix sockets. The resolved client IP is used by
  `ip_whitelist`, `rate_limit`, and the `ip` backend selector.

## TCP and proxy tunnel stream limits

`max_stream_bytes` limits the total bytes transferred in both directions for
each `tcp`/`unix_tcp` connection or `CONNECT`/SOCKS5 tunnel. GORP closes the
stream when the limit is reached. The limit is disabled by default; `0` also
disables it. It is supported for `tcp`, `unix_tcp`, `proxy`, `proxy_tls`, and
`socks5` listeners.

```yaml
listeners:
  - name: mqtt
    type: tcp
    address: ":1883"
    max_stream_bytes: 10485760
    backends:
      - name: broker
        url: "tcp://127.0.0.1:1883"
```
