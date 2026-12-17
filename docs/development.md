# Development

## Prerequisites

- Node.js 24+, pnpm 11
- Python 3.11+ with `uv`
- Go 1.26+ (minimum upstream-supported Go release; local older Go auto-downloads 1.26 via go.mod)
- Rust 1.100+ (edition 2024; upstream only supports the latest stable release — 1.100 at the snapshot date)
- PHP 8.2+ and Composer (PHP tests skip cleanly when unavailable)

## Bootstrap

```bash
bash scripts/bootstrap.sh
# or manually:
pnpm install
uv sync --all-packages --all-extras
cargo fetch
(cd packages/sdk-go && go mod download)
composer install --working-dir=packages/sdk-php
cp .env.example .env   # edit secrets locally; never commit .env
```

## Run tests

```bash
bash scripts/test-all.sh                 # everything available locally
pnpm --filter @spider-proxy/gateway test
pnpm --filter @spider-proxy/gateway build
pnpm --filter @spider-proxy/sdk test
bun packages/sdk-js/tests/run.ts
uv run pytest packages/sdk-python/tests
cargo test --workspace --all-features
(cd packages/sdk-go && go vet ./... && go test ./...)
(cd tests/contract && for c in hmac scheduler retry errors config response; do go run "./$c"; done)
composer --working-dir=packages/sdk-php test
node scripts/check-supported-versions.mjs
pnpm deploy:validate
node scripts/validate-protocol.mjs
pnpm protocol:validate
```

## Changing protocol behaviour

1. Update the spec docs (`packages/protocol/auth/signature.md`,
   `packages/protocol/scheduler/*.md`) and OpenAPI/JSON Schemas.
2. Update shared vectors in `packages/protocol/test-vectors/`. Vectors are read
   directly by every SDK test and contract test; never copy them.
3. Implement in the gateway and all four SDKs.
4. Run `node scripts/validate-protocol.mjs`, `pnpm protocol:validate`, gateway
   tests, all SDK tests and contract tests.

## Repository conventions

- Gateway, JS SDK and deployment are managed by pnpm workspace; Python by uv
  workspace; Rust by Cargo workspace; PHP as an independent Composer package.
- Do not add a mandatory database, Redis, or scheduler service. Gateway stays
  stateless; scheduling stays in SDKs.
- Never silently bypass the proxy. Never allow an unvalidated target URL.
- Secrets are never logged or committed. `.env` is ignored; `.env.example` documents names.
- Legacy code stays under `legacy/` until migration tests and deprecation criteria pass.

## Release process

`scripts/release-all.sh` checks version alignment across ecosystems and either
prints the planned publish commands (default) or executes them with
`--publish` from a clean tree. `scripts/check-licenses.sh` inventories dependency
licenses where tooling is available. CI workflows live in `.github/workflows/`.

## Supported language versions

See [`docs/supported-versions.md`](./supported-versions.md). The machine-readable
floor lives in `supported-versions.json`; `node scripts/check-supported-versions.mjs`
verifies Python, Node/Bun, PHP, Go and Rust manifests against it. Update the JSON,
manifests, CI matrices and docs together whenever a language drops a release.

## Known verification gaps

- AWS deployment commands (`serverless deploy`, live smoke tests) require an AWS
  account, Serverless Framework v4 credentials/license and real gateway secrets;
  they are not executed in local development.
- PHP tests require a PHP runtime and Composer (or Docker). When the host has no
  PHP, `scripts/test-all.sh` skips them; they were verified with Docker images
  `php:8.2-cli` and `php:8.3-cli` (composer install with `composer:2`, then
  `./vendor/bin/phpunit`: 109 tests, 1584 assertions on both versions) and run in
  CI via `sdk-php.yml`.
