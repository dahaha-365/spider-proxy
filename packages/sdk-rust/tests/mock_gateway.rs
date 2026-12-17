use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Mutex};

use serde_json::{Value, json};
use spider_proxy::{
    Clock, ProxyError, ProxyNode, ProxyResponse, ReqwestTransport, RetryConfig, SpiderProxy,
    compute_content_sha256, sign_request,
};
use tokio::io::{AsyncReadExt, AsyncWriteExt};
use tokio::net::{TcpListener, TcpStream};

struct FixedClock(Arc<AtomicU64>);

impl FixedClock {
    fn new(now_ms: u64) -> Self {
        FixedClock(Arc::new(AtomicU64::new(now_ms)))
    }
}

impl Clock for FixedClock {
    fn now_ms(&self) -> u64 {
        self.0.load(Ordering::SeqCst)
    }
}

#[derive(Debug, Clone)]
struct CapturedRequest {
    request_line: String,
    headers: Vec<(String, String)>,
    body: Vec<u8>,
}

impl CapturedRequest {
    fn header(&self, name: &str) -> Option<&str> {
        self.headers
            .iter()
            .find(|(key, _)| key.eq_ignore_ascii_case(name))
            .map(|(_, value)| value.as_str())
    }
}

fn response_bytes(status: u16, reason: &str, headers: &[(&str, &str)], body: &[u8]) -> Vec<u8> {
    let mut out = format!("HTTP/1.1 {status} {reason}\r\n");
    for (name, value) in headers {
        out.push_str(&format!("{name}: {value}\r\n"));
    }
    out.push_str(&format!("Content-Length: {}\r\n", body.len()));
    out.push_str("Connection: close\r\n\r\n");
    let mut bytes = out.into_bytes();
    bytes.extend_from_slice(body);
    bytes
}

async fn read_http_request(stream: &mut TcpStream) -> CapturedRequest {
    let mut buffer = Vec::new();
    let mut chunk = [0u8; 4096];
    let header_end = loop {
        let read = stream.read(&mut chunk).await.expect("read request");
        assert!(read > 0, "connection closed before headers");
        buffer.extend_from_slice(&chunk[..read]);
        if let Some(position) = buffer.windows(4).position(|window| window == b"\r\n\r\n") {
            break position;
        }
    };
    let header_text = String::from_utf8_lossy(&buffer[..header_end]).into_owned();
    let mut lines = header_text.split("\r\n");
    let request_line = lines.next().unwrap_or("").to_string();
    let mut headers = Vec::new();
    for line in lines {
        if let Some((name, value)) = line.split_once(':') {
            headers.push((name.trim().to_string(), value.trim().to_string()));
        }
    }
    let content_length = headers
        .iter()
        .find(|(name, _)| name.eq_ignore_ascii_case("content-length"))
        .and_then(|(_, value)| value.parse::<usize>().ok())
        .unwrap_or(0);
    let body_start = header_end + 4;
    while buffer.len() < body_start + content_length {
        let read = stream.read(&mut chunk).await.expect("read body");
        assert!(read > 0, "connection closed before body");
        buffer.extend_from_slice(&chunk[..read]);
    }
    let body = buffer[body_start..body_start + content_length].to_vec();
    CapturedRequest {
        request_line,
        headers,
        body,
    }
}

async fn spawn_mock_gateway(
    responses: Vec<Vec<u8>>,
    captured: Arc<Mutex<Vec<CapturedRequest>>>,
) -> (String, tokio::task::JoinHandle<()>) {
    let listener = TcpListener::bind("127.0.0.1:0")
        .await
        .expect("bind mock gateway");
    let address = listener.local_addr().expect("local addr");
    let handle = tokio::spawn(async move {
        for response in responses {
            let (mut stream, _) = listener.accept().await.expect("accept");
            let request = read_http_request(&mut stream).await;
            captured.lock().unwrap().push(request);
            stream.write_all(&response).await.expect("write response");
            let _ = stream.shutdown().await;
        }
    });
    (format!("http://{address}"), handle)
}

fn fast_retry() -> RetryConfig {
    RetryConfig {
        backoff_base_ms: 0,
        backoff_max_ms: 0,
        jitter: false,
        ..RetryConfig::default()
    }
}

#[tokio::test]
async fn reqwest_transport_end_to_end_signing_and_error() {
    let captured = Arc::new(Mutex::new(Vec::new()));
    let success_body = br#"{"ok":true}"#.to_vec();
    let error_body =
        br#"{"error":{"code":"SSRF_BLOCKED","message":"blocked target","requestId":"env-req-9","retryable":false}}"#
            .to_vec();
    let responses = vec![
        response_bytes(
            201,
            "Created",
            &[
                ("Content-Type", "application/json"),
                ("Set-Cookie", "a=1; Path=/"),
                ("Set-Cookie", "b=2; HttpOnly"),
                ("X-SP-Request-Id", "mock-req-1"),
                ("X-SP-Gateway-Version", "9.9.9"),
            ],
            &success_body,
        ),
        response_bytes(
            403,
            "Forbidden",
            &[
                ("Content-Type", "application/json"),
                ("X-SP-Error-Code", "SSRF_BLOCKED"),
                ("X-SP-Request-Id", "header-req"),
            ],
            &error_body,
        ),
    ];
    let (endpoint, server) = spawn_mock_gateway(responses, captured.clone()).await;

    let client = SpiderProxy::builder()
        .key_id("mock-key")
        .secret("mock-secret")
        .nodes(vec![ProxyNode::new("mock-node", endpoint)])
        .clock(Box::new(FixedClock::new(1_700_000_000_000)))
        .retry(fast_retry())
        .build()
        .expect("build client with default reqwest transport");

    let response: ProxyResponse = client
        .get("https://target.example.com/mock")
        .await
        .expect("response");
    assert_eq!(response.status_code(), 201);
    assert_eq!(response.text(), "{\"ok\":true}");
    let parsed: Value = response.json().expect("json");
    assert_eq!(parsed, json!({"ok": true}));
    assert_eq!(
        response.get_set_cookie(),
        vec!["a=1; Path=/", "b=2; HttpOnly"]
    );
    assert_eq!(response.headers().get_all("set-cookie").iter().count(), 2);
    assert_eq!(response.request_id(), Some("mock-req-1"));
    assert_eq!(response.gateway_version(), Some("9.9.9"));
    assert_eq!(response.node_id(), "mock-node");
    assert_eq!(response.url(), "https://target.example.com/mock");

    let error = client
        .get("https://target.example.com/blocked")
        .await
        .expect_err("gateway error");
    match &error {
        ProxyError::SecurityError(details) => {
            assert_eq!(details.code, "SSRF_BLOCKED");
            assert_eq!(details.message, "blocked target");
            assert_eq!(details.request_id.as_deref(), Some("env-req-9"));
            assert_eq!(details.http_status, Some(403));
        }
        other => panic!("expected SecurityError, got {other:?}"),
    }

    tokio::time::timeout(std::time::Duration::from_secs(5), server)
        .await
        .expect("server completes")
        .expect("server task");

    let requests = captured.lock().unwrap().clone();
    assert_eq!(requests.len(), 2);
    for request in &requests {
        assert_eq!(request.request_line, "POST /v1/proxy HTTP/1.1");
        assert_eq!(request.header("X-SP-Version"), Some("1"));
        assert_eq!(request.header("X-SP-Key-Id"), Some("mock-key"));
        assert_eq!(request.header("X-SP-Timestamp"), Some("1700000000"));
        let nonce = request.header("X-SP-Nonce").expect("nonce");
        assert_eq!(nonce.len(), 32);
        assert!(nonce.chars().all(|c| c.is_ascii_hexdigit()));
        let content_hash = compute_content_sha256(&request.body);
        assert_eq!(
            request.header("X-SP-Content-SHA256"),
            Some(content_hash.as_str())
        );
        let signed = sign_request(
            "mock-secret",
            "POST",
            "/v1/proxy",
            "1700000000",
            nonce,
            &request.body,
        );
        assert_eq!(
            request.header("X-SP-Signature"),
            Some(signed.signature.as_str())
        );
    }
    let first_wire: Value = serde_json::from_slice(&requests[0].body).expect("wire body");
    assert_eq!(first_wire["url"], "https://target.example.com/mock");
    assert_eq!(first_wire["method"], "GET");
    assert_eq!(first_wire["options"]["timeoutMs"], 24_000);

    let _ = ReqwestTransport::default();
}

#[tokio::test]
async fn reqwest_transport_handles_network_failure_as_gateway_error() {
    // Bind and drop a listener so the port refuses connections.
    let listener = TcpListener::bind("127.0.0.1:0").await.expect("bind");
    let address = listener.local_addr().expect("addr");
    drop(listener);

    let client = SpiderProxy::builder()
        .key_id("k")
        .secret("s")
        .nodes(vec![ProxyNode::new("dead", format!("http://{address}"))])
        .retry(fast_retry())
        .max_retries(0)
        .build()
        .expect("build");
    let error = client
        .get("https://target.example.com/")
        .await
        .expect_err("connection refused");
    assert!(matches!(error, ProxyError::GatewayError(_)));
    assert_eq!(error.code(), "GATEWAY_INTERNAL_ERROR");
    assert_eq!(client.health()[0].failures, 1);
}
