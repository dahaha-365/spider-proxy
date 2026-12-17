# Protocol V1

Canonical definition: `packages/protocol/openapi/openapi.yaml`, JSON Schemas in
`packages/protocol/schemas/`, authentication in `packages/protocol/auth/signature.md`,
scheduler rules in `packages/protocol/scheduler/` and shared vectors in
`packages/protocol/test-vectors/`.

## Endpoints

| Method | Path | Purpose |
| --- | --- | --- |
| POST | `/v1/proxy` | Execute a proxy request (HMAC authenticated) |
| GET | `/health` | Gateway health check (no target probing) |
| GET | `/v1/capabilities` | Protocol limits and feature flags |

There is no public node-management API. Node management belongs to SDK configuration and deployment tooling.

## Request body

All fields are required; unknown fields are rejected with `INVALID_REQUEST`.

```json
{
  "url": "https://example.com/api",
  "method": "POST",
  "headers": { "content-type": "application/json" },
  "body": { "encoding": "base64", "data": "eyJrZXl3b3JkIjoidGVzdCJ9" },
  "options": {
    "timeoutMs": 20000,
    "followRedirects": true,
    "maxRedirects": 5,
    "maxResponseBytes": 4194304
  }
}
```

- `url`: absolute http/https URL, max 8192 chars, no embedded credentials.
- `method`: `GET HEAD POST PUT PATCH DELETE OPTIONS`. Lowercase input is normalised to uppercase; other methods return `UNSUPPORTED_METHOD`.
- `headers`: object of string values. Transport headers (`Host`, `Content-Length`, hop-by-hop headers), legacy `Proxytourl` and all gateway auth headers (`X-SP-*`) are stripped before reaching the target. The gateway never adds or overrides a business User-Agent.
- `body`: `null` or strict standard base64 bytes. GET/HEAD requests must not carry a non-empty body.
- `options`: `timeoutMs` 1000–24000, `followRedirects` bool, `maxRedirects` 0–5, `maxResponseBytes` 1–4194304. Values above the gateway's configured limits are clamped down.

## Authentication

SP-HMAC-SHA256 headers: `X-SP-Version: 1`, `X-SP-Key-Id`, `X-SP-Timestamp`
(Unix seconds), `X-SP-Nonce` (32–128 chars), `X-SP-Content-SHA256`,
`X-SP-Signature` (base64url, no padding). Canonical request and signing rules are
defined in `packages/protocol/auth/signature.md` and covered by
`test-vectors/hmac.json`. Timestamp skew default: ±60 s. Authentication is
verified before any DNS resolution or target request.

## Success responses

On success the gateway returns the target website's HTTP status, filtered
headers and raw body — it does not wrap them in JSON:

```
HTTP/1.1 200 OK
Content-Type: application/json
X-SP-Request-Id: req_abc123
X-SP-Gateway-Version: 1.0.0

{"result":"ok"}
```

- Any target status code (200, 201, 301, 404, 429, 503, ...) is passed through.
- Multiple `Set-Cookie` headers are preserved separately (Lambda `cookies` array; SDKs expose multi-value headers).
- Binary responses use the Lambda base64 mechanism; SDKs return decoded bytes.
- `X-SP-*` headers from the target are stripped so a target cannot spoof gateway error headers.

## Gateway errors

Gateway errors are JSON envelopes with the `X-SP-Error-Code` header:

```json
{
  "error": {
    "code": "TARGET_TIMEOUT",
    "message": "Target request timed out",
    "requestId": "req_abc123",
    "retryable": true
  }
}
```

SDKs MUST detect gateway errors via `X-SP-Error-Code`, never by HTTP status alone,
because a target may legitimately return 4xx/5xx.

| Code | HTTP | Retryable | Switch node | SDK exception |
| --- | --- | --- | --- | --- |
| AUTH_FAILED | 401 | no | no | AuthenticationError |
| AUTH_TIMESTAMP_EXPIRED | 401 | no | no | AuthenticationError |
| INVALID_REQUEST | 400 | no | no | InvalidRequestError |
| INVALID_URL | 400 | no | no | InvalidRequestError |
| SSRF_BLOCKED | 403 | no | no | SecurityError |
| UNSUPPORTED_METHOD | 405 | no | no | InvalidRequestError |
| REQUEST_TOO_LARGE | 413 | no | no | PayloadTooLargeError |
| RESPONSE_TOO_LARGE | 502 | no | no | PayloadTooLargeError |
| TARGET_DNS_FAILED | 502 | yes | yes | UpstreamError |
| TARGET_CONNECT_FAILED | 502 | yes | yes | UpstreamError |
| TARGET_TLS_FAILED | 502 | no | yes | UpstreamError |
| TARGET_TIMEOUT | 504 | yes | yes | UpstreamError |
| TARGET_REDIRECT_BLOCKED | 502 | no | no | SecurityError |
| TARGET_RESPONSE_ERROR | 502 | yes | yes | UpstreamError |
| RATE_LIMITED | 429 | yes | yes | RateLimitedError |
| GATEWAY_INTERNAL_ERROR | 500 | yes | yes | GatewayError |
| LEGACY_DISABLED | 410 | no | no | InvalidRequestError |

The authoritative machine-readable table is `test-vectors/errors.json`.

## Legacy protocol

Requests carrying the `Proxytourl` header are routed to the legacy adapter when
`SP_LEGACY_ENABLED=true` (default). Legacy requests are not HMAC-signed. When
`SP_LEGACY_ENABLED=false` the gateway returns `410 LEGACY_DISABLED`. See
`migration.md`.

## SDK-local error codes

These codes are never emitted by the gateway. SDKs use them for local
conditions and map them to the corresponding exception classes:

| Local code / condition | Exception | Notes |
| --- | --- | --- |
| NO_HEALTHY_NODES | NoHealthyNodesError | No eligible node after filtering; no bypass |
| CONFIG_ERROR | ConfigError | Invalid YAML/config/options; Rust also uses ConfigError when `ProxyResponse::json` decoding fails |
| REQUEST_ABORTED | AbortError (Node/Bun) | Caller-provided AbortSignal aborted the request |
| GATEWAY_UNREACHABLE | GatewayError | PHP synthetic transport code when the gateway cannot be reached |
| GATEWAY_TIMEOUT | GatewayError | PHP synthetic transport code when the gateway call times out outside a gateway envelope |

Transport failures to the gateway itself are retryable; gateway validation
errors from the shared table (AUTH_FAILED, INVALID_REQUEST, SSRF_BLOCKED,
REQUEST_TOO_LARGE, RESPONSE_TOO_LARGE, TARGET_REDIRECT_BLOCKED,
LEGACY_DISABLED, etc.) are never retried and do not affect node health.
