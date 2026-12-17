# Spider Proxy Next Documentation

| Document | Contents |
| --- | --- |
| [architecture.md](./architecture.md) | System layers, repository layout, design constraints and data flow |
| [protocol-v1.md](./protocol-v1.md) | Protocol V1 endpoints, request/response models, authentication and errors |
| [security.md](./security.md) | SSRF protection, DNS pinning, redirect validation, header filtering, auth limits |
| [scheduler.md](./scheduler.md) | Node health, scoring, strategies, session affinity, domain policies, retry |
| [configuration.md](./configuration.md) | Unified YAML configuration and cross-language normalisation contract |
| [deployment.md](./deployment.md) | AWS Lambda / API Gateway HTTP API deployment with Serverless Framework v4 |
| [sdk-python.md](./sdk-python.md) | Python sync/async SDK, HTTPX, Requests adapter and Scrapy integration |
| [sdk-node-bun.md](./sdk-node-bun.md) | Node.js and Bun TypeScript SDK |
| [sdk-rust.md](./sdk-rust.md) | Rust Tokio/Reqwest SDK and blocking API |
| [sdk-php.md](./sdk-php.md) | PHP 8.2+ Guzzle / PSR-18 SDK |
| [sdk-go.md](./sdk-go.md) | Go 1.26+ SDK |
| [supported-versions.md](./supported-versions.md) | Minimum supported language versions and upstream lifecycle dates |
| [scrapy.md](./scrapy.md) | Migrating and configuring Scrapy spiders |
| [migration.md](./migration.md) | Legacy Proxytourl migration and removal criteria |
| [troubleshooting.md](./troubleshooting.md) | Common errors and diagnostics |
| [development.md](./development.md) | Local workflow, tests, vectors, CI and releases |

Protocol specifications (single source of truth):

- `packages/protocol/openapi/openapi.yaml`
- `packages/protocol/schemas/`
- `packages/protocol/auth/signature.md`
- `packages/protocol/scheduler/{scoring,health-state,retry}.md`
- `packages/protocol/test-vectors/`
