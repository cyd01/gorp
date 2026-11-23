# GORP

`gorp` is a lightweight reverse proxy for HTTP and TCP, written in [Go](https://go.dev/).

## Features

- [Listeners](listeners.md)
  - [Mock listener](mock.md)
  - [x] **HTTP**
  - [x] **HTTPS**
  - [x] **HTTP** and **TLS** on the same port (`httpmulti` / `multi`)
  - [x] **HTTPS** with dynamic server certificate generation
  - [x] **HTTP/3**
  - [x] **TCP**
  - [x] **TCP** with **TLS**
  - [x] **HTTP proxy**
  - [x] **HTTP proxy** with TLS transport
  - [x] **HTTP proxy** with HTTPS MITM interception
  - [x] **Socks5 proxy**
  - [x] **Mock** and **mocksrv** HTTP listeners
- [Middlewares](middlewares.md)
  - [x] request and response headers
  - [x] response `Location` prefixing for `strip_prefix`
  - [x] response `Location` host replacement
  - [x] correlation IDs (**UUIDs**)
  - [x] logging and rate limiting
  - [x] Basic, token, digest, and OpenID Connect authentication
  - [x] dynamic Go request and response middleware
  - [x] OpenID Connect validation
  - [x] OpenAPI validation
  - [x] W3C distributed tracing
- [HTTP routing](routes.md), based on the request path or `Host` header
- SNI-based routing for TLS-enabled TCP listeners
- [Backend selectors](selectors.md)
  - [x] round robin, random, and first available
  - [x] cookie, header, source IP, and query parameter affinity
  - [x] least connections and power of two choices
- [Backend authentication](backends.md)
  - [x] Basic, token, and **AWS** authentication
  - [x] bounded retries for `GET` and `HEAD`
  - [x] active backend health checks
- [TLS](tls.md)
  - [x] **TLS** for upstream
  - [x] **TLS** for downstream
  - [x] private certificate authorities for downstream connections
  - [x] downstream client authentication (**mTLS**)
  - [x] upstream client authentication (**mTLS**)
  - [x] certificate revocation lists (**CRLs**)
  - [x] **OCSP** (Online Certificate Status Protocol)
  - [x] **TLS** for **TCP** endpoints
- [Directory fallback](directory.md)
- [Admin listener](admin.md)
- [Outbound proxy](proxy.md)
- TLS verification with a listener-specific upstream CA or insecure mode
- [x] Prometheus metrics for listeners and backends on the admin listener
- [x] Hot configuration reload

## Usage

```shell
$ gorp -h
Usage of ./gorp:
  -config string
        configuration file
  -config-dir string
        directory containing YAML configuration fragments
```

The configuration source file is read from the `-config` command-line option or from one of these environment variables:

- `CONFIG`
- `GORP_CONFIG`
- `PROXY_CONFIG`

The `-config-dir` option can also be set with `GORP_CONFIG_DIR` or
`PROXY_CONFIG_DIR`.

The configuration source can be:

- an HTTP or HTTPS URL
- a local file
- an environment variable name
- the configuration content itself

The configuration format can be either YAML or JSON. All examples in this
documentation use YAML.
Configuration decoding rejects unknown fields, and semantic validation checks
references and values before listeners start.

The configuration can also be split into multiple YAML files, in the same sub-directory. Just point the sub-directory with `-config-dir` parameter.

The top-level configuration structure is:

```yaml
admin: ...
directory: ...
listeners: ...
services: ...
routes: ...
```

`-config` and `-config-dir` are mutually exclusive. If neither is provided,
GORP checks the configuration environment variables described above and then
uses its default configuration source. A configuration directory is read in
lexicographic filename order; only `.yaml` and `.yml` files are loaded.

When the source is a local file or directory, changes trigger a reload. GORP
builds the new configuration before stopping the old servers; an invalid
configuration leaves the current instance running. Reload restarts listeners,
so it is not an atomic in-place update.

---
