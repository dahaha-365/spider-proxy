# spider-proxy (Rust SDK)

Rust SDK for Spider Proxy Protocol V1: local node scheduling, health tracking,
domain policies, retries, session affinity and SP-HMAC-SHA256 signing. The SDK
never bypasses the gateway to reach a target directly; when no node is eligible
it returns `ProxyError::NoHealthyNodesError`.

## Usage

```rust
use spider_proxy::{ProxyNode, SpiderProxy};

let client = SpiderProxy::builder()
    .key_id("personal-01")
    .secret_env("SPIDER_PROXY_SECRET")
    .nodes(vec![ProxyNode::new("aws-us-east-1", "https://example.execute-api.us-east-1.amazonaws.com")])
    .build()?;

let response = client.get("https://example.com/").await?;
println!("{} {}", response.status(), response.text());
```

Or load a shared YAML config file:

```rust
let client = SpiderProxy::from_file("./spider-proxy.yaml")?;
```

## Features

- **Async API**: `SpiderProxy::get`, `post`, `request` (reqwest `Method`),
  `nodes`, `health`, `stats`, `close`.
- **Blocking API** (feature `blocking`): `spider_proxy::blocking::BlockingSpiderProxy`
  runs operations on a dedicated worker thread and can be called from sync code
  or from inside a Tokio runtime.
- **Customisation**: inject `Transport`, `Clock`, `Rng`, nodes, policies,
  scheduler/retry configuration; `ProxyStats` is available via `stats()`.
- **Responses**: `ProxyResponse` exposes status, multi-value headers
  (`get_all` / `get_set_cookie`), buffered `bytes` / `text` / `json`, and
  `bytes_stream`. The gateway buffers target responses, so `bytes_stream`
  consumes the buffered body in chunks and does not claim end-to-end
  zero-buffer streaming.
- **Deadlines**: one total deadline is shared by all attempts, node switches and
  backoff sleeps. The protocol `options.timeoutMs` is clamped to
  `1000..=24000` from the remaining deadline per attempt.
- **Shared contract**: signer, error table, retry decisions, scheduler scoring
  and config normalisation are validated directly against the shared vectors in
  `packages/protocol/test-vectors/` and `tests/fixtures/config/expected.json`.
