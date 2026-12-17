# Spider Proxy Next — Agent Instructions

## Project Goal

Build a multi-region serverless HTTP proxy system for crawler workloads.

The project provides five independent SDKs:
- Python
- Node.js / Bun
- Rust
- PHP
- Go

The gateway runs on AWS Lambda using Node.js.

Deployment is managed by Serverless Framework v4.

## Architecture Constraints

1. Keep the Gateway stateless.
2. Keep scheduling inside SDKs.
3. Do not introduce a mandatory database.
4. Do not introduce Redis.
5. Do not introduce a permanent scheduler service.
6. Use Protocol V1 as the single source of truth.
7. Preserve Legacy protocol during migration.
8. All SDKs must implement identical observable behavior.
9. Never silently bypass the proxy.
10. All target URLs must pass SSRF validation.

## Protocol

The canonical specification is:

```
packages/protocol/openapi/openapi.yaml
```

Shared JSON test vectors are mandatory.

Never independently redefine:
- HMAC canonicalization
- Error codes
- Retry rules
- Scheduler scoring
- Node health transitions
- Request serialization

## Development Rules

1. Inspect the existing repository before modifying files.
2. Preserve original code until migration tests pass. (Original code lives under `legacy/`.)
3. Work in small independently testable phases.
4. Do not create placeholder implementations marked as complete.
5. Every public SDK method requires tests.
6. Every security-sensitive method requires negative tests.
7. Do not log credentials, cookies or sensitive headers.
8. Keep all generated files reproducible.
9. Lock dependencies.
10. Update documentation alongside implementation.
11. SDK minimum language versions must equal the oldest upstream-supported release in `supported-versions.json`; run `node scripts/check-supported-versions.mjs`.

## SDK Requirements

Python:
- Sync and Async
- HTTPX
- Requests adapter
- Scrapy integration

Node.js / Bun:
- TypeScript
- ESM
- Native Fetch
- Node.js and Bun compatibility

Rust:
- Async Tokio
- Reqwest
- Optional Blocking API

PHP:
- PHP 8.2+ (re-check upstream support; 8.2 security EOL 2026-12-31)
- Guzzle
- PSR-18 / PSR-7
- Composer

Go:
- Go 1.26+ (oldest upstream-supported release)
- Standard library net/http + context
- Injectable Transport, structured logger, shared vectors in tests

## Deployment

Use Serverless Framework v4.

Provider:
- AWS
- Lambda
- Node.js 24.x
- ARM64

Deploy independently to every enabled region.

Never deploy production automatically from pull requests.

## Acceptance

All protocol tests, SDK tests, security tests,
integration tests and multi-region smoke tests
must pass before production release.
