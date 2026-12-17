# Architecture

Spider Proxy Next separates three layers that must not leak into each other:

1. **Gateway** (`apps/gateway`) — stateless AWS Lambda (Node.js 24, arm64) behind API Gateway HTTP API. It authenticates Protocol V1 requests, validates and normalises them, forwards them with SSRF-safe pinned connections, and normalises responses. It never schedules nodes, never retries target requests, and never stores state between invocations.
2. **SDKs** (`packages/sdk-*`) — Python, Node.js/Bun, Rust, PHP, Go. Each SDK owns node selection, health tracking, circuit breaking, domain policies, session affinity, retries (with deadline and idempotency rules) and HMAC signing. State is local in memory; there is no central database, Redis or scheduler service.
3. **Deployment** (`deployment/`) — Serverless Framework v4 definitions, region/environment configuration, multi-region deploy/remove/collect/smoke scripts and GitHub Actions workflows.

## Repository layout

```
apps/gateway/            Protocol V1 gateway (TypeScript, undici, zod)
packages/protocol/       OpenAPI 3.1, JSON Schemas, specs, shared test vectors
packages/sdk-python/     Python SDK (uv workspace member)
packages/sdk-js/         Node.js / Bun SDK (pnpm workspace member)
packages/sdk-rust/       Rust SDK (Cargo workspace member)
packages/sdk-php/        PHP SDK (Composer package)
packages/sdk-go/         Go SDK (Go module, go 1.26+)
supported-versions.json  Minimum supported language versions (active lifecycle floor)
deployment/              Serverless Framework v4 + multi-region scripts
config/                  Example spider-proxy / nodes / policies YAML
tests/contract/          Per-language contract tests reading shared vectors
tests/fixtures/          Config interpretation fixtures
tests/integration/       Deployment script integration tests
scripts/                 bootstrap / test-all / release-all / license checks
legacy/                  Original cloud-function code preserved for migration
docs/                    Documentation
```

## Request flow (Protocol V1)

```
Crawler/SDK
  │  select node (local scheduler) + sign request (SP-HMAC-SHA256)
  ▼
POST {endpoint}/v1/proxy   (API Gateway HTTP API, payload 2.0)
  ▼
Lambda proxy handler
  ├─ parse HTTP API event, assign request id
  ├─ route: legacy Proxytourl?  ── yes ─▶ legacy adapter (requires SP_LEGACY_ENABLED)
  │          no ▼
  ├─ verify HMAC + timestamp window (before any DNS/target work)
  ├─ validate/normalise request JSON (zod), limits, base64 body
  ├─ ProxyEngine
  │    ├─ URL validation (scheme, credentials, host, port allow-list)
  │    ├─ DNS resolve + validate every address (IP classifier)
  │    ├─ pinned connection (undici lookup override) 
  │    ├─ redirect guard (re-validate/re-resolve each hop, max 5)
  │    └─ streamed body read with maxResponseBytes cutoff
  └─ response normaliser (target status passthrough, headers filtered,
       Set-Cookie array, binary via base64, X-SP-* metadata headers)
  ▼
SDK receives target response OR gateway error (X-SP-Error-Code) → retry/health update
```

## Key constraints

- One SDK may manage many regional nodes; each region has an independent gateway endpoint.
- Gateway invocations are stateless; no node selection state is written to the gateway.
- SDK retries are not duplicated inside the gateway. The gateway performs exactly one target request chain (including redirects) per invocation.
- Failing over directly to the target website (bypassing the proxy) is forbidden. When no node is eligible the SDK raises `NoHealthyNodesError`; when a node fails the SDK retries through another node only within the review of retry rules.
- Legacy protocol requests live only in the compatibility adapter (`protocols/legacy-adapter.ts`) and are not referenced by Protocol V1 code paths.
- The gateway buffers full request and response bodies (4 MiB limits). This is suitable for crawler API responses, not for large downloads; large-file support would require a separate S3 staging or response-streaming design.

## Boundaries

| Boundary | Effect |
| --- | --- |
| API Gateway HTTP API Lambda integration timeout | 30 s hard cap; Lambda timeout is 28 s and target timeout max 24 s |
| Lambda sync payload | 4 MiB request/response body limits (base64 adds ~33%) |
| Stateless HMAC | Short timestamp window only; no global nonce uniqueness |
| Multi-region cost | Data transfer, API Gateway and cross-region traffic are separate from Lambda cost |
| Response buffering | Gateway-buffered responses; SDK streaming APIs consume the buffered HTTP response, not end-to-end zero-buffer streaming |
