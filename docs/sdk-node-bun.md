# Node.js / Bun SDK

Package: `packages/sdk-js` (`@spider-proxy/sdk`), TypeScript, ESM. **Node.js 22+** (minimum upstream-supported LTS; 20 is EOL) and **Bun 1.1+** (Bun 1.0.x folds multiple `Set-Cookie` headers into one, so 1.1.0 is the minimum; verified with Bun 1.1.0 and 1.4.x). Engine constraints: `engines.node >=22`, `engines.bun >=1.1.0`.

## Build and test

```bash
pnpm --filter @spider-proxy/sdk build
pnpm --filter @spider-proxy/sdk test     # Node
bun packages/sdk-js/tests/run.ts         # Bun
```

## Quick start

```ts
import { SpiderProxy } from "@spider-proxy/sdk";

const proxy = await SpiderProxy.fromFile("./spider-proxy.yaml");

const res = await proxy.get("https://example.com/api", { timeoutMs: 20000 });
console.log(res.status, res.headers.get("content-type"));
console.log(await res.text());
console.log(res.headers.getSetCookie());

const post = await proxy.post("https://example.com/api", JSON.stringify({ keyword: "test" }), {
  headers: { "content-type": "application/json" },
});

console.log(proxy.nodes(), proxy.health(), proxy.stats());
await proxy.close();
```

## API

- `SpiderProxyOptions`: `configFile`, `nodes`, `policies`, `strategy`,
  `timeoutMs`, `maxRetries`, `strict`, `secret`, plus injectable `logger`,
  `transport`, `metrics`, `clock`, `rng`, `fetch`.
- `RequestOptions`: `region`, `strategy`, `sessionKey`, `timeoutMs`,
  `maxRetries`, `idempotent`, `signal`, `headers`, `body`, `json`,
  `followRedirects`, `maxRedirects`, `maxResponseBytes`, `query`.
- `SpiderProxy`: `static fromFile(path)`, `get`, `post`, `put`, `patch`,
  `delete`, `head`, `request`, `nodes`, `health`, `stats`, `close`.
- `SpiderProxyResponse`: `status`/`statusCode`, `headers`, `body` bytes,
  `text()`, `json()`, `arrayBuffer()`/`bytes()`, `url`, `requestId`,
  `gatewayVersion`, `nodeId`, `elapsedMs`. Multiple `Set-Cookie` values are
  preserved.

Adapters under `src/adapters/`: `fetch` (default native Fetch), `undici`,
`bun`, plus an injectable `Transport` for custom HTTP layers and tests.

Errors mirror `packages/protocol/test-vectors/errors.json`: `SpiderProxyError`
subclasses `AuthenticationError`, `InvalidRequestError`, `SecurityError`,
`PayloadTooLargeError`, `UpstreamError`, `RateLimitedError`, `GatewayError`,
plus `NoHealthyNodesError` and `ConfigError`. The SDK never bypasses the proxy.
