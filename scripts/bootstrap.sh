#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

echo "==> Node / pnpm"
command -v node >/dev/null || { echo "node 24+ is required"; exit 1; }
command -v pnpm >/dev/null || { echo "pnpm is required"; exit 1; }
pnpm install

echo "==> Python (uv workspace)"
if command -v uv >/dev/null; then
  uv sync --all-packages --all-extras
else
  echo "WARN: uv not found; skipping Python workspace sync"
fi

echo "==> Rust (cargo workspace)"
if command -v cargo >/dev/null; then
  cargo fetch
else
  echo "WARN: cargo not found; skipping Rust dependency fetch"
fi

echo "==> Go (module)"
if command -v go >/dev/null; then
  (cd packages/sdk-go && go mod download)
else
  echo "WARN: go not found; skipping Go module download"
fi

echo "==> PHP (composer package)"
if command -v php >/dev/null && command -v composer >/dev/null; then
  composer install --working-dir=packages/sdk-php
else
  echo "WARN: php/composer not found; skipping PHP dependencies"
fi

if [ ! -f .env ]; then
  echo "==> Tip: cp .env.example .env and set SP_AUTH_KEY_ID / SP_AUTH_SECRET before local smoke tests"
fi

echo "Bootstrap complete. Run: bash scripts/test-all.sh"
