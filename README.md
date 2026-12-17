# Spider Proxy Next

Multi-region serverless HTTP proxy for crawler workloads, with four independent SDKs.

- **Gateway** (`apps/gateway`): stateless AWS Lambda (Node.js 24, arm64) implementing Protocol V1 — authentication, request validation, SSRF-safe forwarding, response normalization, temporary legacy compatibility.
- **Protocol** (`packages/protocol`): OpenAPI 3.1, JSON Schemas, HMAC specification, scheduler/retry/health specifications and shared cross-language test vectors.
- **SDKs**: Python (`packages/sdk-python`), Node.js/Bun (`packages/sdk-js`), Rust (`packages/sdk-rust`), PHP (`packages/sdk-php`), Go (`packages/sdk-go`). Each SDK performs local node selection, health tracking, domain policies, retry, session affinity and HMAC signing. No central database or scheduler service.
- **Deployment** (`deployment`): Serverless Framework v4 AWS configuration, multi-region scripts and smoke tests.
- **Legacy** (`legacy`): original single-function implementation and old Scrapy middleware, preserved for migration reference.

## Quick start

```bash
pnpm install
pnpm --filter @spider-proxy/gateway test
pnpm --filter @spider-proxy/gateway build
```

Supported minimum language versions follow each language's active support lifecycle — see [`docs/supported-versions.md`](docs/supported-versions.md) and `supported-versions.json`.

See `docs/README.md` for the documentation index, `docs/migration.md` for Legacy migration, and `docs/development.md` for local workflows.
