# Listeners

This section describes the listener types supported by the reverse proxy. A
listener defines how the proxy accepts incoming connections.

## HTTP and HTTPS Listeners

HTTP listeners also support HTTP/1.1 `CONNECT` requests. The route selects a
configured backend and opens a TCP tunnel to its host and port. This is a
reverse-proxy tunnel: the client cannot choose an arbitrary destination.

A listener definition includes a name, type, address, and optional TLS,
connection limits, or middleware settings.

The `mock` HTTP listener supports static and Yaegi-generated scenarios. See
the [mock and mocksrv listeners](mock.md) documentation for their
configuration and request lifecycle.

### Listener concurrency limit

Use `max_connections` to cap concurrent work on a listener. For HTTP
listeners, it limits active requests handled by the HTTP handler; for TCP
listeners, it limits accepted TCP connections. A value of `0` means there is
no limit.

```yaml
listeners:
  - name: public
    type: http
    address: ":8080"
    max_connections: 200
```

This limit applies to the listener itself, independently of any per-backend
`max_connections` limits.

### Listener timeouts

For HTTP and HTTPS listeners, the following per-listener timeout fields are
supported:

- `read_header_timeout`
- `write_timeout`
- `idle_timeout`

If they are not provided, Go's default `http.Server` behavior is used: a zero
value means "no timeout". In practice, that means the effective default is:

- `read_header_timeout = 0` (disabled)
- `write_timeout = 0` (disabled)
- `idle_timeout = 0` (disabled)

Setting one of them to `0` is therefore equivalent to "disable the timeout" for
that listener phase.

```yaml
listeners:
  - name: public
    type: http
    address: ":8080"
    read_header_timeout: "5s"
    write_timeout: "30s"
    idle_timeout: "60s"
```

### Payload size limit

Use `max_request_body_size` to limit request bodies in bytes. A known
`Content-Length` above the limit is rejected immediately. Bodies with unknown
length are limited as they stream, without buffering; exceeding the limit
interrupts the transfer and returns HTTP 413 when detected before the upstream
response starts. The upstream may already have received part of the body. A
value of `0` disables this protection. This also applies to ordinary HTTP
requests on `proxy`, `proxy_tls`, and `mitm` listeners. For `proxy` and
`proxy_tls`, it does not apply to opaque `CONNECT` tunnels; for `mitm` it
applies to the decrypted HTTP requests inside the tunnel.

```yaml
listeners:
  - name: public
    type: http
    address: ":8080"
    max_request_body_size: 10485760
```

### Basic HTTP

A standard HTTP listener.

```yaml
listeners:
  - name: http
    type: http
    address: ":8080"
```

### Unix domain socket

Use `type: unix` to serve HTTP over a Unix domain socket instead of a TCP port.
The `address` is the socket file path. The listener uses the same routes,
middlewares, and HTTP limits as a regular HTTP listener, and removes its socket
file during graceful shutdown. A stale socket file is cleaned up on startup;
an active socket or a non-socket file at that path is not overwritten.

```yaml
listeners:
  - name: local-http
    type: unix
    address: /run/gorp/http.sock
```

Clients must have filesystem permission to access the socket. Unix domain
sockets are available on Unix-like operating systems and are not encrypted by
the transport; use filesystem permissions to control access.
### HTTPS with TLS

An HTTPS listener with certificate configuration.

```yaml
listeners:
  - name: https
    type: https
    address: ":1443"
    tls:
      cert_file: server.crt
      key_file: server.key
```

See [TLS](tls.md) for complete TLS configuration.

### HTTP multi-protocol listener

The `httpmulti` (alias `multi`) listener accepts cleartext HTTP and TLS on the
same TCP port. It detects a TLS handshake from the initial connection bytes and
serves both protocols with the same HTTP handler and routes.

```yaml
listeners:
  - name: mixed
    type: httpmulti
    address: ":8080"
    tls:
      cert_file: server.crt
      key_file: server.key
```

### Dynamic HTTPS

The `dynamic` listener generates a short-lived certificate for each TLS **SNI** hostname and signs it with the configured **CA**. Clients must trust this **CA**.
The **CA** private key can be an encrypted legacy PEM key; set its passphrase with `key_passphrase`.

```yaml
listeners:
  - name: dynamic-https
    type: dynamic
    address: ":1445"
    tls:
      cert_file: ca.crt
      key_file: ca.key
      key_passphrase: "change-me"
```

SNI is required. The certificate is cached per hostname and expires after 24 hours. Only the 1024 last generated certificates are cached. `cert_file` and `key_file` are the signing CA certificate and private key, not an end-entity server certificate and key.

### HTTP/3

An HTTP/3 listener.

```yaml
listeners:
  - name: http3
    type: http3
    address: ":8443"
    tls:
      cert_file: server.crt
      key_file: server.key
```

An HTTP/3 listener must have a [TLS](tls.md) configuration.

## TCP Listeners

Plain TCP listeners do not use route definitions and select from backends
defined directly in the listener configuration. TLS-enabled TCP listeners can
add SNI-based routes.

TCP listeners are intended for non-HTTP traffic.

### TCP over a Unix domain socket

Use `type: unix_tcp` to accept raw TCP streams over a Unix domain socket. It
supports the same backend pools, initial byte checks, and optional downstream
TLS/SNI routing as `type: tcp`.

```yaml
listeners:
  - name: local-database
    type: unix_tcp
    address: /run/gorp/database.sock
    backends:
      - name: database
        url: "tcp://127.0.0.1:5432"
```

The socket file is removed during shutdown. Stale sockets are cleaned up on
startup, while active sockets and non-socket files are left untouched.

For `tcp` and `unix_tcp` listeners, `max_stream_bytes` limits aggregate bytes
transferred in both directions per connection. Reaching the limit closes the
stream. The same setting limits each `CONNECT` or SOCKS5 tunnel on
`proxy`/`proxy_tls` and `socks5` listeners. The limit is disabled when omitted
or set to `0`.

### Basic TCP

A standard TCP listener.

```yaml
listeners:
  - name: tcp
    type: tcp
    address: ":9080"
    backends:
      - name: simple_backend1
        url: "tcp://127.0.0.1:8001"
```

### TCP with downstream TLS

A TCP listener wrapped in TLS. When TLS is enabled, connections can be routed
by the SNI hostname requested by the client.

```yaml
listeners:
  - name: tcp_secure
    type: tcp
    address: ":9443"
    tls:
      cert_file: server.crt
      key_file: server.key
    backends:
      - name: simple_backend1
        url: "tcp://127.0.0.1:8001"
```

For more information about downstream TLS, see [TLS](tls.md).

#### Route TLS connections by SNI

Add `routes` to a TLS-enabled TCP listener. Each route contains one or more
host patterns and its own backend pool. Patterns support the same wildcards as
HTTP host routes. The listener-level `backends` remain the fallback pool when
the SNI hostname does not match a route.

```yaml
listeners:
  - name: tcp_secure
    type: tcp
    address: ":9443"
    tls:
      cert_file: server.crt
      key_file: server.key
    routes:
      - name: database
        hosts:
          - "db.example.com"
          - "*.db.example.com"
        tls:
          cert_file: example.crt
          key_file: example.key
        backends:
          - name: database_backend
            url: "tcp://127.0.0.1:5432"
      - name: cache
        hosts:
          - "cache.example.com"
        backends:
          - name: cache_backend
            url: "tcp://127.0.0.1:6379"
    backends:
      - name: default_backend
        url: "tcp://127.0.0.1:9000"
```

SNI routing is available only for TLS-enabled TCP listeners. SSL key and certificate are defined at listener level, but can be eventually overwritten at route level.  
Plain TCP listeners continue to select a backend from their listener-level pool.

#### Validate initial TCP bytes

TCP listeners can optionally validate the beginning of the application stream
before opening the backend tunnel. This works for plain TCP and for TLS-enabled
TCP listeners; with TLS, validation is performed after the downstream TLS
handshake on decrypted bytes. A failed check closes the connection.

`initial_bytes` is a position-based list. Each item describes one byte: use a
number for one accepted value, a one-byte character such as `"M"`, `*` for any
value, or a list for several accepted values. The list length determines how
many initial bytes are read.
The bytes are replayed to the backend, so stream protocols are not affected.

```yaml
listeners:
  - name: mqtt
    type: tcp
    address: ":1883"
    initial_bytes:
      - 16
      - "*"
      - [3, 4, 5]
    backends:
      - name: mqtt_backend
        url: "tcp://127.0.0.1:1884"
```

This example checks the first byte, ignores the second byte, and accepts only
`3`, `4`, or `5` at the third position.

### TCP with upstream TLS

```yaml
listeners:
  - name: tcp_secure
    type: tcp
    address: ":9080"
    backends:
      - name: simple_backend1
        url: "tcp://127.0.0.1:8001"
        force_tls: true
```

For more information about upstream TLS, see [TLS](tls.md).

## Forward proxies

### HTTP forward proxy

A `proxy` listener forwards HTTP requests sent with absolute URLs and supports
arbitrary HTTP `CONNECT` tunnels. It does not use the configured routes or
backends.

```yaml
listeners:
  - name: outbound-proxy
    type: proxy
    address: ":8080"
```

Configure clients with `http://127.0.0.1:8080` as their HTTP proxy. This is an
open proxy, so it should only be exposed to trusted networks or protected by
network access controls.

All forward proxies can log incoming connections:

```yaml
listeners:
  - name: outbound-proxy
    type: proxy
    address: ":8080"
    log: true
```

### TLS forward proxy

A `proxy_tls` listener provides the same forward-proxy behavior over TLS. The
client must trust the configured certificate (or its issuing CA).

```yaml
listeners:
  - name: outbound-proxy-tls
    type: proxy_tls
    address: ":3129"
    tls:
      cert_file: proxy.crt
      key_file: proxy.key
```

Configure clients with `https://127.0.0.1:3129` as their proxy URL.

### HTTPS MITM proxy

The `mitm` listener decrypts HTTPS `CONNECT` tunnels using short-lived
certificates signed by the configured CA, then applies its listener middlewares
to the decrypted HTTP/1.1 requests before forwarding them to the HTTPS
destination. Clients must trust this CA. Its `tls.cert_file` and `tls.key_file`
are the signing CA, as with `dynamic`; the CA private key passphrase is
supported.

```yaml
listeners:
  - name: intercept
    type: mitm
    address: ":3130"
    tls:
      cert_file: ca.crt
      key_file: ca.key
      key_passphrase: "change-me"
    middlewares:
      - name: add_request_headers
        config:
          headers:
            X-Intercepted-By: gorp
```

The MITM cache holds up to 1024 generated host certificates, each valid for
24 hours. CONNECT requests establish the tunnel before the HTTP middlewares
run; those middlewares apply to decrypted requests inside it. Only install the
CA on clients authorized for inspection.

The `proxy` and `proxy_tls` listeners can require HTTP Basic authentication.
When `users` is set, both regular proxy requests and `CONNECT` requests must
include credentials. The value can be a list as shown below (a regular YAML
mapping is also accepted).

```yaml
listeners:
  - name: outbound-proxy-tls-with-auth
    type: proxy_tls
    address: ":3129"
    users:
      - alice: secret
      - bob: another-secret
```

`mitm` also accepts `users` for Basic proxy authentication and listener
middlewares for decrypted requests.

### SOCKS5 proxy

A `socks5` listener accepts SOCKS5 `CONNECT` requests and tunnels them to the
requested destination. It does not use configured routes or backends. Without
`users`, it accepts connections without authentication. When `users` is set,
it requires SOCKS5 username/password authentication.

```yaml
listeners:
  - name: socks5
    type: socks5
    address: ":1080"
    log: true
    users:
      - alice: secret
      - bob: another-secret
```

Configure clients with `socks5://127.0.0.1:1080` as their proxy URL. This is an
open proxy and should only be exposed to trusted networks.

## Admin Listener

The [`admin`](admin.md) listener can also be enabled.

```yaml
admin:
  enabled: true
  address: ":9090"
```

The admin listener supports [TLS](tls.md) configuration like the other
listeners. It also supports request middlewares for authentication and
access control.

---
