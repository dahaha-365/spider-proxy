#!/usr/bin/env bash
# Runs every test suite available on this machine. Bash 3.2 compatible.
set -u
cd "$(dirname "$0")/.."

PASS=0
FAIL=0
SKIP=0
FAILED_NAMES=""
SKIPPED_NAMES=""

run_step() {
  name="$1"
  shift
  echo ""
  echo "==> $name"
  if "$@"; then
    echo "PASS: $name"
    PASS=$((PASS + 1))
  else
    echo "FAIL: $name"
    FAIL=$((FAIL + 1))
    FAILED_NAMES="$FAILED_NAMES $name"
  fi
}

skip_step() {
  echo ""
  echo "SKIP: $1 ($2)"
  SKIP=$((SKIP + 1))
  SKIPPED_NAMES="$SKIPPED_NAMES $1"
}

run_step "protocol-validate-script" node scripts/validate-protocol.mjs
run_step "supported-versions-check" node scripts/check-supported-versions.mjs
if [ -x node_modules/.bin/redocly ]; then
  run_step "protocol-openapi-lint" pnpm protocol:validate
else
  skip_step "protocol-openapi-lint" "redocly not installed"
fi
run_step "gateway-test" pnpm --filter @spider-proxy/gateway test
run_step "gateway-build" pnpm --filter @spider-proxy/gateway build

if [ -f packages/sdk-js/package.json ]; then
  run_step "sdk-js-build" pnpm --filter @spider-proxy/sdk build
  run_step "sdk-js-test-node" pnpm --filter @spider-proxy/sdk test
  if command -v bun >/dev/null; then
    run_step "sdk-js-test-bun" bun packages/sdk-js/tests/run.ts
  else
    skip_step "sdk-js-test-bun" "bun not installed"
  fi
  if [ -x node_modules/.bin/tsx ]; then
    for lang_case in hmac scheduler retry errors config response; do
      contract_file="tests/contract/$lang_case/test-js.ts"
      if [ -f "$contract_file" ]; then
        run_step "contract-js-$lang_case" pnpm exec tsx "$contract_file"
      fi
    done
  fi
else
  skip_step "sdk-js" "packages/sdk-js not present"
fi

if [ -f packages/sdk-python/pyproject.toml ]; then
  if command -v uv >/dev/null; then
    run_step "sdk-python-sync" uv sync --all-packages --all-extras
    PYTEST_ARGS="packages/sdk-python/tests"
    for lang_case in hmac scheduler retry errors config response; do
      contract_file="tests/contract/$lang_case/test-python.py"
      if [ -f "$contract_file" ]; then
        PYTEST_ARGS="$PYTEST_ARGS $contract_file"
      fi
    done
    run_step "sdk-python-test" uv run pytest $PYTEST_ARGS
  else
    skip_step "sdk-python" "uv not installed"
  fi
else
  skip_step "sdk-python" "packages/sdk-python not present"
fi

if [ -f packages/sdk-rust/Cargo.toml ]; then
  if command -v cargo >/dev/null; then
    run_step "sdk-rust-test" cargo test --workspace --all-features
  else
    skip_step "sdk-rust-test" "cargo not installed"
  fi
else
  skip_step "sdk-rust" "packages/sdk-rust not present"
fi

if [ -f packages/sdk-go/go.mod ]; then
  if command -v go >/dev/null; then
    run_step "sdk-go-test" bash -c 'cd packages/sdk-go && go vet ./... && go test ./...'
    if [ -f tests/contract/go.mod ]; then
      run_step "contract-go" bash -c 'cd tests/contract && for c in hmac scheduler retry errors config response; do go run "./$c"; done'
    fi
  else
    skip_step "sdk-go-test" "go not installed"
  fi
else
  skip_step "sdk-go" "packages/sdk-go not present"
fi

if [ -f packages/sdk-php/composer.json ]; then
  if command -v php >/dev/null && command -v composer >/dev/null; then
    run_step "sdk-php-install" composer install --working-dir=packages/sdk-php --no-interaction --prefer-dist
    run_step "sdk-php-test" composer --working-dir=packages/sdk-php test
  else
    skip_step "sdk-php-test" "php/composer not installed"
  fi
else
  skip_step "sdk-php" "packages/sdk-php not present"
fi

if [ -f tests/integration/deployment-scripts.test.ts ] && [ -x node_modules/.bin/tsx ]; then
  run_step "deployment-script-tests" pnpm exec tsx --test tests/integration/deployment-scripts.test.ts
fi
run_step "deployment-config-validate" pnpm deploy:validate

echo ""
echo "=============================================="
echo "Test summary: $PASS passed, $FAIL failed, $SKIP skipped"
if [ -n "$FAILED_NAMES" ]; then echo "Failed:$FAILED_NAMES"; fi
if [ -n "$SKIPPED_NAMES" ]; then echo "Skipped:$SKIPPED_NAMES"; fi
echo "=============================================="
if [ "$FAIL" -gt 0 ]; then exit 1; fi
exit 0
