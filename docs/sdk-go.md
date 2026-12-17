# Go SDK

Module: `packages/sdk-go` (`github.com/dahaha-365/spider-proxy/packages/sdk-go`),
package `spiderproxy`. **Go 1.26+** (`go 1.26.0` in `go.mod`; Go 1.25 reached EOL
2026-08-19, supported lines are 1.26 and 1.27). Single dependency:
`gopkg.in/yaml.v3`; everything else uses the standard library (`net/http`,
`context`, crypto packages).

## Build and test

```bash
cd packages/sdk-go
go vet ./...
go test ./...
gofmt -l .

# Contract tests (separate module with replace to packages/sdk-go)
cd ../../tests/contract
for c in hmac scheduler retry errors config response; do go run "./$c"; done
```

If the local Go toolchain is older than 1.26, Go's automatic toolchain download
(`GOTOOLCHAIN=auto`, the default) installs `go1.26.x` because `go.mod` declares
`go 1.26.0`.

## Quick start

```go
package main

import (
    "context"
    "errors"
    "fmt"
    "log"

    sp "github.com/dahaha-365/spider-proxy/packages/sdk-go"
)

func main() {
    client, err := sp.SpiderProxyFromFile("config/spider-proxy.yaml", sp.Options{})
    if err != nil {
        log.Fatal(err)
    }
    defer client.Close()

    resp, err := client.Get(context.Background(), "https://example.com/api",
        sp.WithSessionKey("crawl-1"),
        sp.WithTimeoutMs(20000),
    )
    if err != nil {
        var proxyErr *sp.ProxyError
        if errors.As(err, &proxyErr) {
            log.Fatalf("proxy error %s (%s)", proxyErr.Code, proxyErr.Exception)
        }
        log.Fatal(err)
    }
    fmt.Println(resp.StatusCode, resp.Text())
    fmt.Println(resp.GetSetCookie())

    post, err := client.Post(context.Background(), "https://example.com/api",
        []byte(`{"keyword":"test"}`),
        sp.WithHeader("content-type", "application/json"),
    )
    _, _ = post, err

    nodes := client.Nodes()
    health := client.Health()
    stats := client.Stats()
    _, _, _ = nodes, health, stats
}
```

## API

- **Constructors**: `NewSpiderProxy(Options)` / `New(Options)`,
  `SpiderProxyFromFile(path, Options)`.
- **Options**: `ConfigFile`, `Config` (raw map), `Nodes`, `Policies`, `Strategy`,
  `TimeoutMs`, `MaxRetries`, `Strict`, `KeyID`, `Secret`, injectable `Logger`,
  `Transport`, `Metrics`, `HTTPClient`, `Clock`, `RNG`, `Sleeper`, `Env`.
- **Methods** (context-first): `Get`, `Head`, `Delete`, `Post`, `Put`, `Patch`,
  `Request(ctx, method, url, opts...)`, `Nodes()`, `Health()`, `Stats()`,
  `Config()`, `Resolved()`, `Close() error`. The client is safe for concurrent use.
- **Request options**: `WithRegion`, `WithStrategy`, `WithSessionKey`,
  `WithTimeout`, `WithTimeoutMs`, `WithMaxRetries`, `WithIdempotent`,
  `WithHeaders`, `WithHeader`, `WithBody`, `WithJSON`, `WithQuery`,
  `WithFollowRedirects`, `WithMaxRedirects`, `WithMaxResponseBytes`.
- **ProxyResponse**: `StatusCode`, `Headers` (`http.Header`, multiple
  `Set-Cookie` preserved), `Body`, `Text()`, `JSON(v)`, `GetSetCookie()`,
  `URL`, `RequestID`, `GatewayVersion`, `NodeID`, `ElapsedMs`.
- **Errors**: `*ProxyError` exposes `Code`, `Message`, `Exception`, `RequestID`,
  `Retryable`, `CanRetry`, `CanSwitchNode`, `HTTPStatus`, `NodeID`, `Cause`;
  sentinels for `errors.Is`: `ErrAuthentication`, `ErrInvalidRequest`,
  `ErrSecurity`, `ErrPayloadTooLarge`, `ErrUpstream`, `ErrRateLimited`,
  `ErrGateway`, `ErrNoHealthyNodes`, `ErrConfigError`, `ErrRequestAborted`,
  `ErrClientClosed`. Protocol codes map by `X-SP-Error-Code` with the same
  exception/HTTP/retry table as `packages/protocol/test-vectors/errors.json`.
- **Config**: `LoadConfigFile`, `NormalizeConfig`/`ResolveConfig`,
  `ToContractMap()`; normalised output matches
  `tests/fixtures/config/expected.json`. Secret resolution: `Options.Secret` →
  literal `auth.secret` → env named by `auth.secretEnv` (default
  `SPIDER_PROXY_SECRET`). Missing secret fails with `*ConfigError`.
- **Transport**: `Transport` interface + default `HTTPTransport` using
  `net/http` (no ambient proxy env; clean transport). Custom transports can be
  injected for tests or custom HTTP stacks.

## Behaviour

- Local scheduling (all strategies, health/circuit breaker, domain policies,
  session affinity, region/preferredRegions), retry rules with shared total
  deadline and backoff, and SP-HMAC-SHA256 signing are identical to the other
  SDKs and validated against the shared vectors/fixtures.
- Never bypasses the proxy: if no node is eligible, `ErrNoHealthyNodes`
  (code `NO_HEALTHY_NODES`) is returned.
- `client.concurrency.maxGlobal` / `maxPerNode` are parsed and exposed for
  parity; v1 does not enforce an internal semaphore (see `docs/scheduler.md`).
- A response without `X-SP-Error-Code` is always a target response; transport
  failures map to `GATEWAY_INTERNAL_ERROR` / retryable errors.
