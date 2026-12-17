# Protocol V1 — HMAC Authentication

All Protocol V1 requests to `POST /v1/proxy` MUST be signed with SP-HMAC-SHA256.
HTTPS is mandatory in production.

## Headers

| Header | Value |
| --- | --- |
| `X-SP-Version` | `1` |
| `X-SP-Key-Id` | key identifier, e.g. `personal-01` |
| `X-SP-Timestamp` | Unix time in **seconds** (decimal integer) |
| `X-SP-Nonce` | random string, 32–128 chars, at least 128 bits of entropy |
| `X-SP-Content-SHA256` | lowercase hex SHA-256 of the **raw request body bytes** |
| `X-SP-Signature` | base64url (no `=` padding) HMAC-SHA256 of the canonical request |

## Canonical request

Exactly six lines joined with `\n` (LF), with **no trailing newline**:

```
SP1
<METHOD>
<PATH>
<TIMESTAMP>
<NONCE>
<CONTENT_SHA256>
```

- `METHOD` is the uppercase HTTP method of the call to the gateway (`POST`).
- `PATH` is the request path (`/v1/proxy`), no query string.
- `TIMESTAMP` is the exact `X-SP-Timestamp` header string.
- `NONCE` is the exact `X-SP-Nonce` header string.
- `CONTENT_SHA256` is the lowercase hex SHA-256 of the serialized JSON body bytes
  that are actually sent (compact JSON, UTF-8, no re-serialization after signing).

## Signature

```
signature = base64url_no_padding( HMAC_SHA256( key = UTF8(secret), message = UTF8(canonical) ) )
```

Base64url uses `-` and `_` instead of `+` and `/`, and removes all `=` padding.

## Gateway verification

1. All six headers must be present and non-empty; `X-SP-Version` must equal `1`.
2. Key id must resolve to a configured secret. Unknown key id or bad signature →
   `AUTH_FAILED` (HTTP 401, not retryable).
3. Timestamp must be within ±60 seconds (configurable skew) of gateway time.
   Outside the window → `AUTH_TIMESTAMP_EXPIRED` (HTTP 401, not retryable).
4. Nonce length must be 32–128 characters → otherwise `AUTH_FAILED`.
5. Content-SHA256 must match the SHA-256 of the raw request body bytes →
   otherwise `AUTH_FAILED`.
6. The signature is compared in constant time. Mismatch → `AUTH_FAILED`.
7. Authentication is checked **before** any DNS resolution or target request.

## Replay note

The protocol is stateless, so the gateway cannot guarantee globally unique nonces
across Lambda instances. The short timestamp window provides basic protection.
Strict one-time nonce enforcement would require a shared store (e.g. DynamoDB TTL)
and is an optional security enhancement, not part of the stateless default.

## Test vectors

`packages/protocol/test-vectors/hmac.json` is authoritative. Every SDK and the
gateway MUST verify its signer/verifier against that file directly.
