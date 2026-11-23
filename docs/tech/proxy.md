# Outbound Proxy

This section describes how to configure an outbound proxy for backend
connections.

## Configuration

```yaml
routes:
  - name: simple
    prefix: "/"
    backends:
      - name: simple_backend1
        url: "http://www.example.com:8001"
        proxy:
          url: http://proxy.example.com:8080
          username: proxyuser
          password: proxypassword
```

The proxy URL can use the `http`, `https`, or `socks5` scheme.

## Listener proxy cascading

The `proxy`, `proxy_tls`, and `mitm` listeners can themselves forward traffic
through an upstream proxy using the same syntax:

```yaml
listeners:
  - name: outbound-proxy
    type: proxy
    address: ":3128"
    proxy:
      url: http://proxy.example.com:8080
      username: proxyuser
      password: proxypassword
      hosts:
        - "*.example.com"
      no_proxy:
        - "direct.example.com"
```

The upstream URL may use `http`, `https`, or `socks5`. HTTP requests are sent
through the upstream proxy, and `CONNECT` requests create a tunnel through it.
`hosts` is an optional list of glob patterns for destination hostnames. When
present, only matching hostnames use the upstream proxy. `no_proxy` is an
optional list of patterns that always bypasses the upstream proxy, even when a
hostname also appears in `hosts`. Patterns are case-insensitive and support
`*`, `?`, and character classes. With no `hosts` patterns, all destinations
use the upstream proxy unless they match `no_proxy`. The same `proxy` block
can be added to a `proxy_tls` or `mitm` listener.

## Listener upstream TLS trust

Proxy listeners accept a separate `upstream_tls` configuration, independent
from their downstream `tls` configuration:

```yaml
listeners:
  - name: intercept
    type: mitm
    address: ":3130"
    tls:
      cert_file: mitm-ca.crt
      key_file: mitm-ca.key
    upstream_tls:
      ca_file: upstream-ca-bundle.crt
      insecure: false
```

`upstream_tls.ca_file` is a PEM trust store used instead of the system trust
store for TLS connections established by the proxy. This includes HTTPS
destinations after MITM decryption and HTTPS cascading proxies. Without
`ca_file`, system trust is used. Setting `insecure: true` disables certificate
chain and hostname verification and should be restricted to controlled
testing. Opaque CONNECT tunnels on `proxy` and `proxy_tls` do not establish an
upstream TLS session themselves and are relayed without inspection.

For ordinary HTTP requests, `proxy` and `proxy_tls` support the listener's
`max_request_body_size` limit. `max_stream_bytes` limits aggregate traffic in
both directions for each `CONNECT` or SOCKS5 tunnel and closes the tunnel when
the limit is reached. Both limits are disabled by default.

---
