# Spider Proxy Go SDK

Go client for Spider Proxy Protocol V1 (SP-HMAC-SHA256, `POST /v1/proxy`).
Scheduling, passive health tracking, retry decisions and request signing all
run locally inside the SDK; the gateway stays stateless.

- Module: `github.com/dahaha-365/spider-proxy/packages/sdk-go`
- Minimum Go version: **1.26** (`go 1.26.0` in `go.mod`)
- Single dependency: `gopkg.in/yaml.v3` for YAML configuration parsing
  (standard library for everything else)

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

	resp, err := client.Get(context.Background(), "https://example.com/page",
		sp.WithSessionKey("session-1"),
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
}
```

Inline configuration:

```go
east := "us-east-1"
west := "us-west-2"
client, err := sp.NewSpiderProxy(sp.Options{
	Nodes: []sp.ProxyNode{
		{ID: "us-east-1", Region: &east, Endpoint: "https://gateway-a.example", Enabled: true, Weight: 100},
		{ID: "us-west-2", Region: &west, Endpoint: "https://gateway-b.example", Enabled: true, Weight: 100},
	},
	KeyID:      "personal-01",
	Secret:     os.Getenv("SPIDER_PROXY_SECRET"),
	Policies:   &sp.PoliciesConfig{Version: 1, Policies: []sp.PolicyEntry{{Domain: "example.com", Match: "suffix"}}},
})
```

The client is safe for concurrent use. Every public method is covered by tests
under this package, and the shared protocol vectors are exercised directly from
`packages/protocol/test-vectors/` and `tests/fixtures/config/`.

## Configuration

Configuration sources, in order:

1. `Options.ConfigFile`: YAML config file; `nodesFile` and `policiesFile` are
   resolved relative to the config file directory.
2. `Options.Config`: raw configuration document as a map (same shape as the
   YAML file, e.g. `map[string]any{"version": 1, "client": ..., "auth": ...}`).
3. Inline `Options.Nodes` / `Options.Policies` and client fields
   (`Strategy`, `TimeoutMs`, `MaxRetries`, `Strict`, `KeyID`, `Secret`).

`Options` overrides are merged into the raw configuration **before**
normalization, so resolved `policyDefaults` (and policy entries that fall back
to them) always see the effective client settings.

`LoadConfigFile`, `NormalizeConfig` and `ResolveConfig` return a
`*ResolvedConfig` whose JSON form matches `tests/fixtures/config/expected.json`
exactly (including `auth.secret: null`, `nodesFile`/`policiesFile: null` and
`preferredRegions: []` semantics). `ToContractMap()` returns the same structure
as a `map[string]any`.

Secret resolution precedence: `Options.Secret` → literal `auth.secret` in the
config → environment variable named by `auth.secretEnv` (default
`SPIDER_PROXY_SECRET`). `Options.Env` overrides the process environment for
tests. The environment-resolved secret is kept in
`ResolvedConfig.ResolvedSecret` (never serialized) and missing secrets are
rejected at construction time with a `ConfigError`. Secrets, cookies and
sensitive headers are never logged.

Notes:

- Nodes loaded from YAML receive `enabled: true`, `weight: 100`, `region: null`.
  Inline `Options.Nodes` are Go structs and are used as given; build them with
  `NewProxyNode(id, endpoint)` to get the defaults.
- `client.concurrency.maxGlobal` / `maxPerNode` are parsed and exposed for
  cross-SDK parity; v1 does not enforce a semaphore.
- Unknown configuration fields are rejected (the schema uses
  `additionalProperties: false`). Every validation failure is a `*ConfigError`
  (`errors.Is(err, ErrConfigError)`).

## Request options

`Get`, `Head`, `Delete`, `Post`, `Put`, `Patch` and `Request` accept
functional options:

| Option | Effect |
| --- | --- |
| `WithRegion(region)` | Restrict selection strictly to nodes in that region |
| `WithStrategy(strategy)` | Override the scheduling strategy |
| `WithSessionKey(key)` | Session key for policy affinity |
| `WithTimeout(d)` / `WithTimeoutMs(ms)` | Total deadline shared by all attempts |
| `WithMaxRetries(n)` | Override effective `maxRetries` |
| `WithIdempotent(true)` | Declare the request replay-safe regardless of method |
| `WithHeaders(map)` / `WithHeader(k, v)` | Target headers (lowercased in the payload) |
| `WithBody([]byte)` | Raw target body (sent base64) |
| `WithJSON(v)` | JSON target body (compact JSON, sent base64) |
| `WithQuery(map[string]string)` | Merge target URL query parameters |
| `WithFollowRedirects(bool)` | Gateway redirect handling |
| `WithMaxRedirects(n)` | Clamped to 0..5 (default 5) |
| `WithMaxResponseBytes(n)` | Clamped to 1..4194304 (default 4194304) |

Effective settings: `request override ?? matched policy ?? policyDefaults ?? client config`.
Per attempt the payload `timeoutMs` is the remaining shared deadline clamped to
1000..24000; the timeout is never reset per attempt.

## Wire contract and transports

Each attempt is a signed `POST {endpoint}/v1/proxy` (trailing slashes trimmed)
with headers `X-SP-Version`, `X-SP-Key-Id`, `X-SP-Timestamp`,
`X-SP-Nonce` (16 random bytes hex), `X-SP-Content-SHA256` and
`X-SP-Signature` (base64url, no padding) over the exact JSON bytes sent.
Payload body is always present: `null` or
`{"encoding":"base64","data":"..."}`.

Responses carrying `X-SP-Error-Code` (case-insensitive) are gateway errors:
the JSON envelope `{"error":{"code","message","requestId","retryable"}}` is
mapped to a `*ProxyError` whose `Exception` is the canonical class from
`errors.json` and which matches sentinels via `errors.Is`:

`ErrAuthentication`, `ErrInvalidRequest`, `ErrSecurity`,
`ErrPayloadTooLarge`, `ErrUpstream`, `ErrRateLimited`, `ErrGateway`,
plus local sentinels `ErrNoHealthyNodes`, `ErrConfigError`,
`ErrRequestAborted`, `ErrClientClosed`.

Responses without `X-SP-Error-Code` are target responses returned as
`*ProxyResponse` (`StatusCode`/`Status`, canonical `Headers`, `Body`,
`Text()`, `JSON(v)`, `Bytes()`, `Header(name)`, `HeaderValues(name)`,
`GetSetCookie()` preserving multiple values, `OK()`, target `URL`,
`RequestID`, `GatewayVersion`, `NodeID`, `ElapsedMs`).

Transport failures without a response map to `GATEWAY_INTERNAL_ERROR`
(`ErrGateway`, retryable) with the underlying cause wrapped; an internal
per-attempt deadline maps to `TARGET_TIMEOUT` (`ErrUpstream`, HTTP 504).
Caller context cancellation returns `REQUEST_ABORTED` wrapping the context
error (`errors.Is(err, context.Canceled)` works). The SDK never bypasses the
proxy: when no node is eligible it returns `ErrNoHealthyNodes` without touching
the network.

`HTTPTransport` is the default `Transport` (net/http). Its shared default
`http.Client` uses a clean `http.Transport` with `Proxy: nil`, so ambient
`HTTP_PROXY` / `HTTPS_PROXY` variables can never redirect gateway traffic. Pass
`Options.HTTPClient` to customise TLS or connection settings, or
`Options.Transport` to inject a custom transport (also used in tests).

## Scheduling, health and retry

- Strategies: `auto`, `round_robin`, `random`, `weighted_random`,
  `lowest_latency`, `highest_success_rate` — deterministic candidate order by
  node id; unknown strategy is a `ConfigError`.
- Eligibility: enabled, weight > 0, state in healthy/degraded/half_open;
  region filter is strict; `preferredRegions` narrows candidates only when at
  least one remaining node matches; `ExcludeNodeID` avoids the failed node when
  an alternative exists and is ignored when no alternative remains.
- Affinity: `SHA-256(sessionKey + "\n" + hostname + "\n" + policyVersion)`,
  first 4 bytes big-endian modulo candidate count; recomputed per request so
  remapping is automatic. Hostnames are lowercased with trailing dots removed.
- Health: rolling `sampleWindow`, EWMA latency, half-open probe semantics and
  the unified score `0.45*S + 0.30*L + 0.15*R + 0.10*W` per
  `packages/protocol/scheduler/`.
- Retry: total attempts `min(1 + maxRetries, retry.maxAttempts)`; replay-safe
  only for `retryableMethods` or `WithIdempotent(true)`; gateway errors retry
  only when the error table entry is retryable and canRetry; target statuses
  retry when listed in `retryableStatuses`; backoff
  `min(backoffMaxMs, backoffBaseMs * 2^(attempt-1))` with optional full jitter;
  a backoff or delay that would reach the deadline stops retrying and returns
  the last error or target response.
- Health recording: transport/gateway errors (except the non-health validation
  codes) and retryable target statuses record failures; other target responses
  record successes with latency; non-health codes (`AUTH_FAILED`,
  `AUTH_TIMESTAMP_EXPIRED`, `INVALID_REQUEST`, `INVALID_URL`,
  `SSRF_BLOCKED`, `UNSUPPORTED_METHOD`, `REQUEST_TOO_LARGE`,
  `RESPONSE_TOO_LARGE`, `TARGET_REDIRECT_BLOCKED`, `LEGACY_DISABLED`) leave
  node health unchanged.

Injectables for tests: `Options.Clock` (Unix ms), `Options.RNG`, `Options.Sleeper`,
`Options.Logger`, `Options.Metrics`, `Options.Transport`, `Options.HTTPClient`,
`Options.Env`.

## Testing

```bash
(cd packages/sdk-go && go test ./... && go vet ./...)
gofmt -l packages/sdk-go
(cd tests/contract && go run ./hmac && go run ./scheduler && go run ./retry && go run ./errors && go run ./config && go run ./response)
```

Package tests read the shared vectors directly from
`packages/protocol/test-vectors/` and `tests/fixtures/config/`; contract
programs under `tests/contract/*/test-go.go` exercise only the public SDK API.
