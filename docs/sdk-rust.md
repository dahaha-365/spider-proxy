# Rust SDK

Crate: `packages/sdk-rust` (`spider-proxy`), edition 2024, async Tokio + Reqwest
(rustls). **Rust 1.100+** (`rust-version = "1.100"`; upstream supports only the
latest stable release, so 1.100 is the minimum supported version at the snapshot
date).

## Build and test

```bash
cargo test --workspace --all-features
```

## Quick start

```rust
use spider_proxy::{ProxyRequestOptions, SpiderProxy};

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    let proxy = SpiderProxy::from_file("./spider-proxy.yaml")?;
    let resp = proxy.get("https://example.com/api").await?;
    println!("status={} body={}", resp.status(), resp.text());
    let nodes = proxy.nodes();
    let health = proxy.health();
    println!("nodes={} health={}", nodes.len(), health.len());
    Ok(())
}
```

Custom request:

```rust
use spider_proxy::{Method, ProxyRequestOptions, SpiderProxy};

let proxy = SpiderProxy::builder()
    .config_file("./spider-proxy.yaml")
    .timeout_ms(20_000)
    .max_retries(2)
    .build()?;

let options = ProxyRequestOptions::default()
    .session_key("crawl-session-1")
    .header("content-type", "application/json")
    .body(r#"{"keyword":"test"}"#.as_bytes().to_vec());

let resp = proxy
    .request(Method::POST, "https://example.com/api", options)
    .await?;
```

## API and behaviour

- `SpiderProxy::builder()` → `SpiderProxyBuilder` (`config_file`, `nodes`,
  `policies`, `strategy`, `timeout`/`timeout_ms`, `max_retries`, `strict`,
  `secret`, custom transport/logger/clock/RNG/metrics) → `build()`.
- `get(&self, url)`, `request(&self, method, url, options)`, `nodes()`,
  `health()`, `stats()`, `close()`.
- `ProxyResponse`: status, headers (multiple `set-cookie` preserved), `bytes()`,
  `text()`, `json()`, `bytes_stream()` (streaming consumption interface over the
  gateway-buffered response), `url()`, `request_id()`, `gateway_version()`,
  `node_id()`, `elapsed_ms()`.
- `ProxyError` variants map to the shared error table: `AuthenticationError`,
  `InvalidRequestError`, `SecurityError`, `PayloadTooLargeError`,
  `UpstreamError`, `RateLimitedError`, `GatewayError`, plus
  `NoHealthyNodesError` and `ConfigError`; exposes `code()` and `retryable()`.
- Optional blocking API behind the `blocking` feature:
  `cargo test --workspace --all-features`.
- Scheduler/health/policy/retry/config/signer read the shared vectors directly in
  tests and implement the exact deterministic rules.
- Never bypasses the proxy; `NoHealthyNodesError` when no node is eligible.
