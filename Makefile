.PHONY: install build test test-gateway test-sdk-js test-sdk-python test-sdk-rust test-sdk-go test-sdk-php test-protocol test-versions test-all deploy-validate clean

install:
	corepack enable
	pnpm install --frozen-lockfile=false
	uv sync --all-packages --all-extras
	cargo fetch
	cd packages/sdk-go && go mod download

build:
	pnpm --filter @spider-proxy/gateway build
	pnpm --filter @spider-proxy/sdk build

test: build
	pnpm --filter @spider-proxy/gateway test
	pnpm --filter @spider-proxy/sdk test

test-gateway:
	pnpm --filter @spider-proxy/gateway test

test-sdk-js:
	pnpm --filter @spider-proxy/sdk test

test-sdk-python:
	uv run pytest packages/sdk-python/tests

test-sdk-rust:
	cargo test --workspace --all-features

test-sdk-go:
	cd packages/sdk-go && go vet ./... && go test ./...
	test -z "$$(gofmt -l packages/sdk-go tests/contract)"
	cd tests/contract && for c in hmac scheduler retry errors config response; do go run "./$$c"; done

test-sdk-php:
	composer --working-dir=packages/sdk-php test

test-protocol:
	pnpm protocol:validate

test-versions:
	node scripts/check-supported-versions.mjs

test-all:
	bash scripts/test-all.sh

deploy-validate:
	pnpm deploy:validate

clean:
	rm -rf apps/gateway/dist packages/sdk-js/dist deployment/.build deployment/.esbuild
