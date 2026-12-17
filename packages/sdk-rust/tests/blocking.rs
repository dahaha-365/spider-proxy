#![cfg(feature = "blocking")]

use std::collections::VecDeque;
use std::fs;
use std::future::Future;
use std::pin::Pin;
use std::sync::{Arc, Mutex};

use spider_proxy::blocking::BlockingSpiderProxy;
use spider_proxy::{
    Method, ProxyError, ProxyNode, ProxyRequestOptions, RetryConfig, SpiderProxy, Transport,
    TransportError, TransportRequest, TransportResponse,
};

struct FakeInner {
    responses: Mutex<VecDeque<TransportResponse>>,
    requests: Mutex<Vec<TransportRequest>>,
}

#[derive(Clone)]
struct FakeTransport {
    inner: Arc<FakeInner>,
}

impl FakeTransport {
    fn new(responses: Vec<TransportResponse>) -> Self {
        FakeTransport {
            inner: Arc::new(FakeInner {
                responses: Mutex::new(responses.into()),
                requests: Mutex::new(Vec::new()),
            }),
        }
    }

    fn requests(&self) -> Vec<TransportRequest> {
        self.inner.requests.lock().unwrap().clone()
    }
}

impl Transport for FakeTransport {
    fn send(
        &self,
        request: TransportRequest,
    ) -> Pin<Box<dyn Future<Output = Result<TransportResponse, TransportError>> + Send + '_>> {
        self.inner.requests.lock().unwrap().push(request);
        let response = self
            .inner
            .responses
            .lock()
            .unwrap()
            .pop_front()
            .map(Ok)
            .unwrap_or_else(|| Err(TransportError::new("no scripted response")));
        Box::pin(async move { response })
    }
}

fn ok_response(body: &[u8]) -> TransportResponse {
    TransportResponse {
        status: 200,
        headers: vec![
            ("X-SP-Request-Id".to_string(), "req-blocking".to_string()),
            ("X-SP-Gateway-Version".to_string(), "1.0.0".to_string()),
        ],
        body: body.to_vec(),
    }
}

fn fast_retry() -> RetryConfig {
    RetryConfig {
        backoff_base_ms: 0,
        backoff_max_ms: 0,
        jitter: false,
        ..RetryConfig::default()
    }
}

#[test]
fn blocking_api_covers_get_post_request_and_lifecycle() {
    let fake = FakeTransport::new(vec![
        ok_response(b"get-ok"),
        ok_response(b"post-ok"),
        ok_response(b"put-ok"),
    ]);
    let builder = SpiderProxy::builder()
        .key_id("blocking-key")
        .secret("blocking-secret")
        .nodes(vec![ProxyNode::new(
            "blocking-node",
            "https://blocking-gw.example.test/",
        )])
        .retry(fast_retry())
        .transport(Box::new(fake.clone()));
    let client = BlockingSpiderProxy::new(builder).expect("blocking client");

    assert_eq!(client.nodes().len(), 1);
    assert_eq!(client.health().len(), 1);

    let response = client
        .get("https://target.example.com/get")
        .expect("blocking get");
    assert_eq!(response.status_code(), 200);
    assert_eq!(response.text(), "get-ok");
    assert_eq!(response.request_id(), Some("req-blocking"));

    let response = client
        .post(
            "https://target.example.com/post",
            Some(b"post-body".to_vec()),
        )
        .expect("blocking post");
    assert_eq!(response.text(), "post-ok");

    let options = ProxyRequestOptions::new()
        .header("X-Test", "1")
        .body(b"put-body".to_vec());
    let response = client
        .request(Method::PUT, "https://target.example.com/put", options)
        .expect("blocking request");
    assert_eq!(response.text(), "put-ok");

    let requests = fake.requests();
    assert_eq!(requests.len(), 3);
    assert_eq!(requests[0].url, "https://blocking-gw.example.test/v1/proxy");
    let first_wire: serde_json::Value = serde_json::from_slice(&requests[0].body).unwrap();
    assert_eq!(first_wire["method"], "GET");
    let second_wire: serde_json::Value = serde_json::from_slice(&requests[1].body).unwrap();
    assert_eq!(second_wire["method"], "POST");
    assert_eq!(second_wire["body"]["encoding"], "base64");
    let third_wire: serde_json::Value = serde_json::from_slice(&requests[2].body).unwrap();
    assert_eq!(third_wire["method"], "PUT");
    assert_eq!(third_wire["headers"]["x-test"], "1");

    let stats = client.stats();
    assert_eq!(stats.requests, 3);
    assert_eq!(stats.successes, 3);
    assert_eq!(stats.attempts, 3);
    assert_eq!(stats.metrics.len(), 1);

    client.close();
    let error = client
        .get("https://target.example.com/closed")
        .expect_err("closed client");
    assert!(matches!(error, ProxyError::ConfigError { .. }));
    assert_eq!(fake.requests().len(), 3);
}

#[test]
fn blocking_from_file_loads_config() {
    let temp_dir = std::env::temp_dir().join(format!(
        "spider-proxy-rust-blocking-{}-{}",
        std::process::id(),
        std::time::SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .unwrap()
            .as_nanos()
    ));
    fs::create_dir_all(&temp_dir).expect("temp dir");
    let config_path = temp_dir.join("spider-proxy.yaml");
    let nodes_path = temp_dir.join("nodes.yaml");
    fs::write(
        &config_path,
        "version: 1\nauth:\n  keyId: blocking-file-key\n  secret: blocking-file-secret\nnodesFile: ./nodes.yaml\n",
    )
    .expect("write config");
    fs::write(
        &nodes_path,
        "version: 1\nnodes:\n  - id: blocking-file-node\n    endpoint: https://blocking-file.example.test\n",
    )
    .expect("write nodes");
    let from_file = BlockingSpiderProxy::from_file(&config_path).expect("blocking from_file");
    let nodes = from_file.nodes();
    assert_eq!(nodes.len(), 1);
    assert_eq!(nodes[0].id, "blocking-file-node");
    assert_eq!(from_file.health().len(), 1);
    drop(from_file);
    let _ = fs::remove_dir_all(&temp_dir);
}

#[tokio::test]
async fn blocking_api_callable_from_tokio_runtime() {
    let fake = FakeTransport::new(vec![ok_response(b"inside-runtime")]);
    let builder = SpiderProxy::builder()
        .key_id("k")
        .secret("s")
        .nodes(vec![ProxyNode::new("n", "https://gw.example.test")])
        .transport(Box::new(fake));
    let client = BlockingSpiderProxy::new(builder).expect("blocking client");
    let response = client
        .get("https://target.example.com/runtime")
        .expect("blocking get inside runtime");
    assert_eq!(response.status_code(), 200);
    assert_eq!(response.text(), "inside-runtime");
    let error = client
        .request(
            Method::TRACE,
            "https://target.example.com/unsupported",
            ProxyRequestOptions::new(),
        )
        .expect_err("unsupported method");
    assert_eq!(error.code(), "UNSUPPORTED_METHOD");
}
