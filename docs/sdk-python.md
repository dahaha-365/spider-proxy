# Python SDK

Package: `packages/sdk-python` (`spider_proxy`), **Python 3.11+** (minimum upstream-supported release; 3.10 is EOL).

## Install / develop

```bash
uv sync --all-packages --all-extras
```

Optional extras: `requests` (requests adapter), `scrapy` (Scrapy middleware).

## Quick start

```python
from spider_proxy import SpiderProxy

proxy = SpiderProxy.from_file("./spider-proxy.yaml")  # reads SPIDER_PROXY_SECRET via auth.secretEnv
resp = proxy.get("https://example.com/api", timeout=20)
print(resp.status, resp.text())
print(resp.headers.get_list("set-cookie"))
print(resp.request_id, resp.gateway_version, resp.node_id)

post = proxy.post("https://example.com/api", json={"keyword": "test"})
proxy.close()
```

Async (HTTPX):

```python
import asyncio
from spider_proxy import AsyncSpiderProxy

async def main():
    async with AsyncSpiderProxy.from_file("./spider-proxy.yaml") as proxy:
        resp = await proxy.get("https://example.com/api")
        print(resp.status_code, resp.json())

asyncio.run(main())
```

## Configuration

See `docs/configuration.md` for the unified YAML file (both SDKs use the same
format and defaults). Constructor options allow injecting custom nodes, policies,
secret, logger, transport, metrics collector, clock and RNG for tests.
Effective settings follow request override → matched policy → policy defaults →
client config.

## Behaviour

- Each request selects a node locally (health, scoring, circuit breaker, domain
  policy, session affinity, region filter), signs Protocol V1 headers with
  HMAC-SHA256, and posts JSON to `{endpoint}/v1/proxy`.
- Gateway errors are detected via `X-SP-Error-Code` and raised as typed
  exceptions (`AuthenticationError`, `InvalidRequestError`, `SecurityError`,
  `PayloadTooLargeError`, `UpstreamError`, `RateLimitedError`, `GatewayError`),
  all subclasses of `SpiderProxyError`. Target responses (including target 4xx/5xx)
  are returned as `ProxyResponse`.
- Retries honour method/idempotency, gateway error table, target status list,
  shared total deadline and backoff/jitter. A failed node is avoided on retry
  when another eligible node exists.
- If no node is eligible, `NoHealthyNodesError` is raised. The SDK never contacts
  the target directly.

## Requests adapter

`spider_proxy.requests_adapter` provides a requests-compatible adapter that
executes the call through `SpiderProxy` and returns a `requests.Response`
(requires the optional `requests` dependency). It never falls back to direct
network access.

## Scrapy

See `docs/scrapy.md`.
