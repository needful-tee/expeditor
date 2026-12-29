# Expeditor Configuration Reference

## `[webhook]` Section

This section configures the HTTP webhook: the server that receives event notifications from third parties.

It is entirely optional. By default, the server accepts HTTP/1.1 requests without TLS.

> [!NOTE]
> The HTTP webhook is not implemented yet. Expeditor reads this section and rejects unknown keys in it, but it doesn't validate or use the values.

`address` - local TCP address to receive HTTP requests

- Optional
- Default: `":13737"`
- Examples:
  - `"localhost:13737"`
  - `"127.0.0.1:13737"` (IPv4)
  - `"[::1]:13737"` (IPv6, must be enclosed in square brackets)
  - `"0.0.0.0:13737"`, `"[::]:13737"`, or `":13737"` (all network interfaces)

### TLS

Specify **both** of these to serve HTTPS instead of HTTP. The server then accepts HTTP/1.1 and HTTP/2 requests.

Expeditor supports only TLS version 1.3.

`tls_cert_file` - relative or absolute path to the server certificate

- Required if-and-only-if `tls_key_file` is specified
- The file must be PEM-encoded
- May include intermediate certificates; should chain to a root CA that the clients trust  
  (a self-signed certificate loads, but clients that don't recognize it will refuse to connect)

`tls_key_file` - relative or absolute path to the server private key

- Required if-and-only-if `tls_cert_file` is specified
- The file must be PEM-encoded and unencrypted

### HTTP/2 Without TLS

> [!CAUTION]
> Connections without TLS are not encrypted, and clients can't authenticate the server!
>
> Use this setting only behind a trusted [reverse proxy that terminates TLS](https://en.wikipedia.org/wiki/TLS_termination_proxy), such as [ngrok](https://ngrok.com/docs/share-localhost/quickstart) or [Cloudflare Tunnel](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/).

`h2c` (boolean) - accept HTTP/2 over cleartext TCP, i.e. without TLS, in addition to HTTP/1.1

- Optional
- Default: `false`
- Options: `true`, `false`
- Mutually exclusive with `tls_cert_file` and `tls_key_file`
- Supports only clients that start the connection with HTTP/2 (["prior knowledge"](https://datatracker.ietf.org/doc/html/rfc9113#section-3.3)), which is what reverse proxies and load balancers do
- Clients that ask to upgrade an HTTP/1.1 connection (the deprecated [`Upgrade: h2c` header](https://datatracker.ietf.org/doc/html/rfc7540#section-3.2)) are served over HTTP/1.1

### Summary

| Configuration | HTTP/1.1 without TLS | HTTP/2 without TLS | HTTP/1.1 and HTTP/2 with TLS |
| --- | --- | --- | --- |
| Default | ✅ | ❌ | ❌ |
| `tls_cert_file` + `tls_key_file` | ❌ | ❌ | ✅ (TLS 1.3 only) |
| `h2c = true` | ✅ | ✅ | ❌ |
