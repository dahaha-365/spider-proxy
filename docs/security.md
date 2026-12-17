# Security

## SSRF protection

The gateway assumes every target URL is hostile until validated:

1. **URL validation** (`security/url-validator.ts`): only `http`/`https`; no URL
   credentials; max length 8192; no control characters or whitespace; hostname
   normalised (lowercase, brackets/trailing dots stripped); blocked hostnames
   (`localhost`, `*.localhost`, `*.local`, `*.internal`, `*.home.arpa`,
   `metadata.google.internal`, `metadata.goog`, `metadata`, `instance-data*`,
   `metadata.azure.com`); port allow-list (default `80,443`, env `SP_ALLOWED_PORTS`).
2. **IP classification** (`security/ip-classifier.ts`): blocks IPv4 private,
   loopback, link-local (including 169.254.169.254), CGNAT (includes
   100.100.100.200), documentation/benchmark ranges, multicast, reserved,
   168.63.129.16; IPv6 loopback/unspecified, ULA (includes fd00:ec2::254), link-local,
   site-local, multicast, documentation, Teredo/6bone, NAT64/6to4 addresses
   whose embedded IPv4 is blocked, IPv4-mapped/compatible addresses. Invalid IP
   strings fail closed.
3. **DNS resolution** (`security/dns-resolver.ts`): every resolved address is
   validated; a mixed public/private answer is rejected entirely. Empty or
   failed resolution → `TARGET_DNS_FAILED`.
4. **DNS pinning** (`security/pinned-connection.ts`): the connection uses a custom
   `lookup` that only returns the pre-validated address list. The original
   hostname is still used for the HTTP Host header and TLS SNI/certificate
   verification, so DNS rebinding between validation and connect cannot redirect
   the socket. No system DNS lookup happens at connect time.
5. **Redirect guard** (`security/redirect-guard.ts`): each redirect hop is
   re-validated and re-resolved; maximum `maxRedirects` (≤5); relative
   `Location` resolved against the current URL; 303 (and 301/302 for POST)
   rewrite to GET and drop body headers; 307/308 preserve method and body;
   cross-origin redirects drop `Authorization`, `Cookie`, `Proxy-Authorization`.
   Any blocked redirect → `TARGET_REDIRECT_BLOCKED`.
6. **Body limits** (`transport/undici-client.ts`): response streams are counted
   and aborted at `maxResponseBytes` (≤4 MiB) → `RESPONSE_TOO_LARGE`.

Unit, security and integration tests in `apps/gateway/test/` exercise these rules,
including auth-failure-no-target-request, private DNS answers, mixed answers,
metadata redirects, loop redirects and IPv4/IPv6 edge cases.

## Header handling

- Hop-by-hop headers are removed in both directions: `Connection`, `Keep-Alive`,
  `Proxy-Authenticate`, `Proxy-Authorization`, `TE`, `Trailer`,
  `Transfer-Encoding`, `Upgrade`, plus any header named in `Connection`.
- Request side also removes `Host`, `Content-Length`, `Proxytourl`,
  `X-Forwarded-For`, `X-Real-IP`, `Via`, `X-Amzn-Trace-Id`,
  `CF-Connecting-IP`, `X-Appengine-*` and all `X-SP-*` authentication headers.
- Response side removes `Content-Length` and all `X-SP-*` target headers, and
  keeps multiple `Set-Cookie` values separately (never comma-joined).
- The gateway never logs credentials, cookies, request bodies or sensitive headers.

## Authentication limits

- HMAC-SHA256 uses constant-time signature comparison.
- Timestamp window ±60 s by default (`SP_TIMESTAMP_SKEW_SECONDS`).
- Replay protection is basic: because the gateway is stateless, nonces are not
  stored and cannot be guaranteed globally unique across Lambda instances.
  Strict one-time nonce enforcement would require a shared store (e.g. DynamoDB
  TTL) as an optional enhancement; do not assume stateless mode is fully
  replay-proof.
- HTTPS is mandatory for production endpoints. Do not expose plain HTTP API
  stages publicly.

## Secrets

- Gateway auth keys are injected via environment variables `SP_AUTH_KEY_ID` /
  `SP_AUTH_SECRET` (optionally rotation map `SP_AUTH_KEYS` as JSON). Never commit
  real values. Use AWS Secrets Manager / SSM SecureString or GitHub Environment
  secrets for deployments. If secrets are missing, the gateway fails closed
  (`AUTH_FAILED`).
- SDK secrets are resolved from the environment variable named by
  `auth.secretEnv` (default `SPIDER_PROXY_SECRET`).

## Legacy protocol warning

Legacy `Proxytourl` requests are unauthenticated to preserve old clients. Keep
legacy enabled only during migration and disable it (`SP_LEGACY_ENABLED=false`)
once callers have migrated. See `migration.md`.
