# HTTP and SOCKS5 Proxy

GORP can also function as an **outgoing proxy** in addition to its role as a reverse proxy.

## HTTP Proxy

```yaml
listeners:
  - name: proxy
    type: proxy
    address: ":3128"
```

For an HTTP request, the client must send an absolute URL:

```bash
curl -x http://127.0.0.1:3128 http://example.com/
```

For HTTPS, the client generally uses `CONNECT`:

```bash
curl -x http://127.0.0.1:3128 https://example.com/
```

The proxy then creates a TCP tunnel to the requested destination.

## MITM proxy

The `mitm` type decrypts HTTPS tunnels instead of relaying them as opaque TCP
tunnels. Configure the signing CA under `tls`; clients must trust it. Listener
middlewares run on every forwarded HTTP request, including decrypted HTTPS
requests. Decrypted connections use HTTP/1.1. The client must provide SNI;
GORP generates a certificate per hostname, valid for 24 hours, and caches at
most 1,024 certificates per listener.

```yaml
listeners:
  - name: inspect-proxy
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

Middlewares apply to requests inside the tunnel, not to the CONNECT request
itself. Install the CA only on clients authorized for inspection.

## TLS to upstream destinations

TLS connections established upstream by `proxy`, `proxy_tls`, and `mitm`
listeners use the system trust store by default. This includes HTTPS requests
decrypted by `mitm` and connections to cascading HTTPS proxies; opaque CONNECT
tunnels on `proxy` and `proxy_tls` are relayed without TLS inspection. To use a
listener-specific trust store instead, configure `upstream_tls.ca_file`:

```yaml
listeners:
  - name: inspect-proxy
    type: mitm
    address: ":3128"
    tls:
      cert_file: "/etc/gorp/mitm/ca.crt"
      key_file: "/etc/gorp/mitm/ca.key"
    upstream_tls:
      ca_file: "/etc/gorp/upstream/private-ca-bundle.crt"
```

The configured PEM file becomes the only trust store for upstream TLS
connections, including connections to an HTTPS cascading proxy. Setting
`insecure: true` disables upstream certificate-chain and hostname verification;
use it only for testing or in a controlled environment. For example:
`upstream_tls: { insecure: true }`.

`max_request_body_size` limits request bodies for HTTP requests received by
`proxy`, `proxy_tls`, and `mitm`. To limit traffic in opaque `CONNECT` tunnels
(`proxy` and `proxy_tls`) or SOCKS5 tunnels, use `max_stream_bytes`: bytes in
both directions are counted per tunnel, and the connection is closed when the
limit is reached. Omitting the setting or setting it to `0` disables the limit.

## Authenticating the Proxy

```yaml
listeners:
  - name: proxy
    type: proxy
    address: ":3128"
    users:
      alice: "secret"
      bob: "password"
```

Users can also be written as a YAML list:

```yaml
users:
  - alice: "secret"
  - bob: "password"
```

The client must use `Proxy-Authorization: Basic ...`.

## Logging the Proxy

```yaml
listeners:
  - name: proxy
    type: proxy
    address: ":3128"
    log: true
```

## HTTP Proxy under TLS

```yaml
listeners:
  - name: secure-proxy
    type: proxy_tls
    address: ":3129"
    tls:
      cert_file: proxy.crt
      key_file: proxy.key
    users:
      alice: "secret"
```

`proxy_tls` encrypts the transport between the client and the proxy. The proxy itself does not terminate client authentication via certificate in this mode: the TLS configuration of this listener uses the server certificate and key.

## Cascading Proxy

An HTTP proxy can forward its connections to another proxy:

```yaml
listeners:
  - name: proxy
    type: proxy
    address: ":3128"
    proxy:
      url: "http://proxy-upstream.internal:8080"
      username: proxyuser
      password: change-me
      hosts:
        - "*.example.com"
        - "*.internal"
      no_proxy:
        - "direct.example.com"
```

The upstream proxy can use `http`, `https`, or `socks5`.

`hosts` and `no_proxy` are glob-pattern lists matched against the destination
hostname (without its port), case-insensitively. `hosts` selects destinations
to send through the upstream proxy; `no_proxy` takes precedence and sends
matching hostnames directly to their destination. If `hosts` is absent or
empty, all destinations use the upstream proxy except those in `no_proxy`. The
`*`, `?`, and character classes such as `[a-z]` are supported. The same rules
apply to HTTP requests and `CONNECT` tunnels, and are also available for
`proxy_tls` and `mitm`.

## SOCKS5

```yaml
listeners:
  - name: socks
    type: socks5
    address: ":1080"
```

The listener supports SOCKS5 `CONNECT` requests to IPv4, IPv6, and DNS
hostnames. Test it with:

```bash
curl --socks5-hostname 127.0.0.1:1080 https://example.com/
```

Without configured `users`, clients can connect without authentication. To
require SOCKS5 username/password authentication:

```yaml
listeners:
  - name: socks
    type: socks5
    address: ":1080"
    users:
      - alice: "change-me"
```

Do not expose an unauthenticated forward proxy to untrusted networks. Restrict
access with network controls and configure proxy users where appropriate.