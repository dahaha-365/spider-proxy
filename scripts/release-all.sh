#!/usr/bin/env bash
# Verifies version alignment across ecosystems and either prints (default) or
# executes the publish commands (--publish). Must be run from a clean git tree.
set -euo pipefail
cd "$(dirname "$0")/.."

PUBLISH=0
if [ "${1:-}" = "--publish" ]; then
  PUBLISH=1
fi

echo "==> Checking version alignment"
node <<'NODE'
const fs = require("node:fs");
const semver = (v) => /^\d+\.\d+\.\d+$/.test(v);
const read = (p) => fs.readFileSync(p, "utf8");
const versions = {
  root: JSON.parse(read("package.json")).version ?? "n/a",
  "sdk-js": JSON.parse(read("packages/sdk-js/package.json")).version,
  "sdk-python": (read("packages/sdk-python/pyproject.toml").match(/^version\s*=\s*"([^"]+)"/m) || [])[1],
  "sdk-rust": (read("packages/sdk-rust/Cargo.toml").match(/^version\s*=\s*"([^"]+)"/m) || [])[1],
  "sdk-php": JSON.parse(read("packages/sdk-php/composer.json")).version ?? "1.0.0",
};
console.log(versions);
const sdkVersions = [versions["sdk-js"], versions["sdk-python"], versions["sdk-rust"], versions["sdk-php"]];
if (new Set(sdkVersions).size !== 1 || !semver(sdkVersions[0])) {
  console.error("SDK versions are not aligned or not semver:", sdkVersions);
  process.exit(1);
}
NODE

if [ "$PUBLISH" -eq 1 ]; then
  if [ -n "$(git status --porcelain)" ]; then
    echo "ERROR: working tree is not clean. Commit or stash changes before publishing." >&2
    exit 1
  fi
  echo "==> Publishing npm package @spider-proxy/sdk"
  pnpm --filter @spider-proxy/sdk build
  pnpm --filter @spider-proxy/sdk publish --no-git-checks --access public
  echo "==> Publishing Python package spider-proxy"
  command -v uv >/dev/null || { echo "uv is required to publish Python"; exit 1; }
  uv build --package spider-proxy
  uv publish
  echo "==> Publishing Rust crate spider-proxy"
  command -v cargo >/dev/null || { echo "cargo is required to publish Rust"; exit 1; }
  cargo publish -p spider-proxy
  echo "==> PHP package dahaha/spider-proxy"
  echo "    Composer packages are published via a git tag on Packagist (webhook). Push tag: git tag sdk-php-v${VERSION:-1.0.0} && git push --tags"
else
  echo ""
  echo "Dry run (pass --publish to execute). Planned commands:"
  echo "  pnpm --filter @spider-proxy/sdk build"
  echo "  pnpm --filter @spider-proxy/sdk publish --no-git-checks --access public"
  echo "  uv build --package spider-proxy && uv publish"
  echo "  cargo publish -p spider-proxy"
  echo "  git tag v<version> && git push --tags   # publishes Go module and triggers Packagist for PHP"
fi
