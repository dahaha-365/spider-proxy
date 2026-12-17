# Supported Language Versions

Policy: each SDK's declared minimum version equals the **oldest language
release that still receives upstream support** as of the date below. The
machine-readable source of truth is [`supported-versions.json`](../supported-versions.json)
and `node scripts/check-supported-versions.mjs` (run by `scripts/test-all.sh`)
fails if a manifest drifts from it.

Snapshot date: **2026-12-17**

| Language / runtime | SDK minimum | Current upstream support (as of snapshot) | Where enforced |
| --- | --- | --- | --- |
| Python | **3.11** | 3.10 EOL 2026-10-01; 3.11 security until 2027-10-31 | `requires-python = ">=3.11"`; CI Python 3.11 + 3.14; verified 3.11.15 (109 tests) and 3.14 |
| Node.js | **22** | Node 20 EOL 2026-04-30; Node 22 maintenance until 2027-04-30 | `packages/sdk-js engines.node >=22`; CI Node 22 + 24; verified 22.24.0 and 24.17.0 |
| Bun | **1.1.0** | Bun 1.x is the active major line; Bun 1.0.x folds multiple `Set-Cookie` values into one, breaking Protocol V1 cookie semantics | `packages/sdk-js engines.bun >=1.1.0`; CI Bun 1.1.0 + latest; verified on 1.1.0 and 1.4.x |
| PHP | **8.2** | 8.1 EOL 2025-12-31; 8.2 security support through 2026-12-31 | `composer require php ^8.2`; CI PHP 8.2 + 8.3; verified on 8.2.36 and 8.3 (109 tests, 1584 assertions) |
| Go | **1.26** | Go supports the current two releases: 1.26 and 1.27 (1.25 EOL 2026-08-19) | `packages/sdk-go/go.mod go 1.26.0`; CI Go 1.26.x + 1.27.x; verified on go1.26.0 (63 tests + 252 subtests, 6 contract runs) |
| Rust | **1.100** | Rust supports only the latest stable release: 1.100 (1.99 EOL 2026-11-12) | `packages/sdk-rust Cargo.toml rust-version = "1.100"`; CI Rust 1.100.0 + stable; verified 1.100.1 (41 tests) |

## Notes

- **PHP 8.2** is still security-supported on the snapshot date, but upstream
  security support ends on 2026-12-31. On 2027-01-01 raise the PHP minimum to
  **8.3** in `supported-versions.json`, `packages/sdk-php/composer.json`, and
  the CI matrix. PHP 8.3–8.6 are compatible with the current code and
  dependencies.
- **Go 1.26** and **1.27** are the only supported Go toolchains. The local
  toolchain used during development (1.25.6) triggers Go's automatic toolchain
  download when running the module because `go 1.26.0` is declared.
- **Rust 1.100** is the only upstream-supported Rust release under Rust's
  6-week policy; `rust-version = "1.100"` is the declared minimum and CI also
  tests `stable`. Older toolchains are EOL and not supported.
- **Node.js 22** is the minimum supported LTS (still in maintenance); Node 24 is
  the deployed Lambda runtime (`nodejs24.x`) per deployment configuration.
  SDK CI runs on both 22 and 24.
- **Python 3.11** is the minimum CPython after 3.10 reached EOL. The SDK avoids
  newer-only syntax so it runs on 3.11 through current releases.
- **Bun**: all 1.x releases are on the active line, but 1.0.x has a runtime defect
  that folds multiple `Set-Cookie` headers into a single comma-joined value,
  which cannot preserve Protocol V1 multi-value cookie semantics. The minimum
  supported Bun is therefore **1.1.0** (first 1.x release that preserves
  multiple `Set-Cookie` values); verified locally and in CI with 1.1.0 and the
  latest 1.x (1.4.x).
- The gateway runtime is pinned separately to AWS Lambda `nodejs24.x` as a
  deployment platform choice (see `docs/deployment.md`).
- Review this table whenever a language drops a release (at least quarterly and
  before every minor SDK release); update `supported-versions.json`, manifests,
  CI matrices, and this document together.

## Verification

```bash
node scripts/check-supported-versions.mjs
```
