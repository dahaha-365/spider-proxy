# Legacy Migration

## What changed

| Legacy | Protocol V1 |
| --- | --- |
| HTTP trigger with `Proxytourl` header | `POST {endpoint}/v1/proxy` JSON envelope |
| No authentication | SP-HMAC-SHA256 headers (timestamp window ±60 s) |
| FC3 / Serverless-devs `s.yaml` | AWS Lambda + API Gateway HTTP API via Serverless Framework v4 |
| Single function, random proxy selection in Scrapy middleware | Multi-region stateless gateway + SDK-local scheduler/health/retry |
| Old `sdk/python/scrapy/middlewares.py` (random proxy list, silent fallback to direct request on error) | `spider_proxy.scrapy.middleware.SpiderProxyMiddleware` using the Python SDK; never bypasses proxy |

The original implementation and old middleware are preserved under `legacy/` for
reference; they are not part of the runtime.

## Migration steps

1. Deploy the gateway for each enabled region (`docs/deployment.md`).
2. Create an SDK config (`config/spider-proxy.example.yaml`), nodes file from
   `pnpm deploy:collect`, and policies file. Set `SPIDER_PROXY_SECRET` (or your
   chosen `auth.secretEnv`) in the environment.
3. Replace direct gateway calls with an SDK:
   - Python: `SpiderProxy.from_file("spider-proxy.yaml")` and `proxy.get(url)`.
   - Scrapy: set `DOWNLOADER_MIDDLEWARES` and `SPIDER_PROXY_CONFIG`; old
     `request.meta["use_spider_proxy"]` still works as an opt-in/out switch.
   - Node/Bun, Rust, PHP: see the respective SDK docs.
4. If old callers must keep using `Proxytourl` during transition, keep
   `SP_LEGACY_ENABLED=true`. Legacy requests are translated to the unified
   request model and share the same SSRF/redirect/header/limit protections.
   Note: legacy requests are unauthenticated; disable them as soon as clients
   migrate.
5. Monitor legacy usage and errors, move callers to SDKs, then set
   `SP_LEGACY_ENABLED=false` (returns `410 LEGACY_DISABLED`).

## Legacy compatibility mode (temporary)

```http
GET https://<gateway-endpoint>/v1/proxy
Proxytourl: https://example.com/data
```

The adapter maps the request method, headers (dropping legacy proxy/platform
headers) and raw body bytes into the normalized request with gateway default
options (timeout 24 s, follow redirects, max 5 redirects, 4 MiB limits). GET/HEAD
with a non-empty body is rejected just like V1.

## Rollout schedule

| Version | Legacy | V1 |
| --- | --- | --- |
| v1.0 | enabled | enabled |
| v1.1 | enabled + usage accounting | recommended |
| v1.2 | deprecation warnings | default |
| v1.3 | configurable off | only recommended |
| v2.0 | removed | only supported |

Do not remove legacy on a fixed date. Remove only after: all known callers
migrated, 30 consecutive days with zero legacy requests, migration docs and SDKs
published, and rollback plan verified.

## Verification

- `bash scripts/test-all.sh` (gateway, four SDKs, contract and deployment tests).
- Legacy gateway integration tests in `apps/gateway/test/integration/gateway.test.ts`.
- Config fixture contract in `tests/fixtures/config/expected.json`.
