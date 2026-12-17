# Troubleshooting

| Symptom / error | Likely cause | Resolution |
| --- | --- | --- |
| 401 `AUTH_FAILED` | missing/malformed auth headers, unknown key id, bad signature or body hash | check `X-SP-*` headers, secret from env, JSON body sent byte-for-byte as signed; clock skew |
| 401 `AUTH_TIMESTAMP_EXPIRED` | timestamp outside ±60 s | sync system/container clock; ensure Unix seconds not ms |
| 400 `INVALID_REQUEST` | schema violation (missing/extra fields, bad base64, GET body, invalid JSON) | compare payload with `packages/protocol/schemas/request.schema.json`; all fields required |
| 400 `INVALID_URL` | non-http(s), malformed URL, embedded credentials | use absolute http/https URLs without user info |
| 403 `SSRF_BLOCKED` | private/loopback/link-local/metadata host, blocked hostname, disallowed port, DNS answer to private IP | target must be public HTTP/HTTPS on allowed ports (default 80/443); add ports to `SP_ALLOWED_PORTS` if intentional |
| 405 `UNSUPPORTED_METHOD` | method not in GET/HEAD/POST/PUT/PATCH/DELETE/OPTIONS, or non-POST on `/v1/proxy` (except legacy) | use supported method |
| 410 `LEGACY_DISABLED` | `Proxytourl` request while `SP_LEGACY_ENABLED=false` | migrate to Protocol V1 SDK or re-enable legacy during transition |
| 413 `REQUEST_TOO_LARGE` | body over 4 MiB (or config limit) | reduce payload; streaming/large uploads not supported in v1 |
| 502 `RESPONSE_TOO_LARGE` | target response over `maxResponseBytes` / 4 MiB | tune `maxResponseBytes`, fetch smaller ranges, or use a different download design |
| 502 `TARGET_DNS_FAILED` | target domain does not resolve | verify target domain/DNS; retryable |
| 502 `TARGET_CONNECT_FAILED` | connection refused/reset/unreachable | retryable; check target availability |
| 502 `TARGET_TLS_FAILED` | certificate/handshake failure | target certificate issue; not retryable |
| 504 `TARGET_TIMEOUT` | target exceeded `timeoutMs` or gateway 24 s cap | raise `timeoutMs` up to 24000, reduce target latency; retryable |
| 502 `TARGET_REDIRECT_BLOCKED` | too many redirects or redirect to blocked target | use final URL directly; avoid redirects to private/metadata hosts |
| 502 `TARGET_RESPONSE_ERROR` | target connection broke while reading body | retryable |
| `NoHealthyNodesError` (SDK) | all nodes disabled, filtered by region/policy, or circuit-open | inspect `health()`; wait for cooldown; check region/policy filters. SDKs never bypass the proxy |
| `ConfigError` / `Invalid request` at startup | missing `auth.keyId`, bad YAML, missing secret env, duplicate node ids | validate YAML against `docs/configuration.md`; export the env var named by `auth.secretEnv` |
| SDK `AuthenticationError` | gateway rejected credentials | same as AUTH_FAILED; check key id/secret and config |
| Redirects not followed | `followRedirects` false or target returns 3xx | SDK receives the 3xx target response unless options enable following |
| Scrapy requests not proxied | `SPIDER_PROXY_ENABLED` false or meta `use_spider_proxy` false; missing middleware/config | configure middleware and `SPIDER_PROXY_CONFIG`; meta flag is an explicit override |
| Legacy clients get direct fallback | old middleware caught errors and retried without proxy | replace with new middleware; never bypass the proxy |

## Local debugging

- Gateway unit/integration tests: `pnpm --filter @spider-proxy/gateway test`.
- Run only a subset: `pnpm --filter @spider-proxy/gateway exec vitest run test/security`.
- Deployment config check: `pnpm deploy:validate`.
- Protocol vectors: `node scripts/validate-protocol.mjs` and `pnpm protocol:validate`.
- Node env parsing sanity: `pnpm --filter @spider-proxy/gateway exec vitest run test/unit/config-env.test.ts`.
- When probing the deployed API manually, remember `/health` and `/v1/capabilities` need no auth; `/v1/proxy` requires
  a correctly signed request (use `pnpm deploy:smoke` with `SP_AUTH_KEY_ID`/`SP_AUTH_SECRET`).
