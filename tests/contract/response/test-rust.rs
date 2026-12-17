use std::collections::VecDeque;
use std::future::Future;
use std::pin::Pin;
use std::sync::{Arc, Mutex};

use futures_util::StreamExt;
use serde_json::{Value, json};
use spider_proxy::{
    ProxyError, ProxyNode, ProxyRequestOptions, ProxyResponse, RetryConfig, SpiderProxy, Transport,
    TransportError, TransportRequest, TransportResponse,
};

struct FakeInner {
    responses: Mutex<VecDeque<Result<TransportResponse, TransportError>>>,
    requests: Mutex<Vec<TransportRequest>>,
}

#[derive(Clone)]
struct FakeTransport {
    inner: Arc<FakeInner>,
}

impl FakeTransport {
    fn new(responses: Vec<Result<TransportResponse, TransportError>>) -> Self {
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
        let response = {
            let mut responses = self.inner.responses.lock().unwrap();
            responses
                .pop_front()
                .unwrap_or_else(|| Err(TransportError::new("no scripted response")))
        };
        Box::pin(async move { response })
    }
}

fn client_with(fake: FakeTransport) -> SpiderProxy {
    SpiderProxy::builder()
        .key_id("test-key-id")
        .secret("test-secret")
        .nodes(vec![ProxyNode::new(
            "node-1",
            "https://gateway.example.test/",
        )])
        .retry(RetryConfig {
            retryable_statuses: Vec::new(),
            backoff_base_ms: 0,
            jitter: false,
            ..RetryConfig::default()
        })
        .transport(Box::new(fake))
        .build()
        .expect("build client")
}

fn response_with(headers: Vec<(&str, &str)>, status: u16, body: Vec<u8>) -> TransportResponse {
    TransportResponse {
        status,
        headers: headers
            .into_iter()
            .map(|(name, value)| (name.to_string(), value.to_string()))
            .collect(),
        body,
    }
}

#[tokio::test]
async fn target_response_fields_headers_and_bodies() {
    let body = br#"{"ok":true,"value":42}"#.to_vec();
    let fake = FakeTransport::new(vec![Ok(response_with(
        vec![
            ("Content-Type", "application/json"),
            ("Set-Cookie", "a=1; Path=/"),
            ("Set-Cookie", "b=2; HttpOnly"),
            ("X-SP-Request-Id", "req-123"),
            ("X-SP-Gateway-Version", "1.0.0"),
            ("X-Custom", "custom-value"),
        ],
        201,
        body.clone(),
    ))]);
    let client = client_with(fake.clone());
    let response: ProxyResponse = client
        .get("https://target.example.com/path?q=1")
        .await
        .expect("proxy response");

    assert_eq!(response.status(), 201);
    assert_eq!(response.status_code(), 201);
    assert_eq!(response.url(), "https://target.example.com/path?q=1");
    assert_eq!(response.request_id(), Some("req-123"));
    assert_eq!(response.gateway_version(), Some("1.0.0"));
    assert_eq!(response.node_id(), "node-1");
    let _elapsed = response.elapsed_ms();

    assert_eq!(response.header("content-type"), Some("application/json"));
    assert_eq!(response.header("x-custom"), Some("custom-value"));
    assert_eq!(response.header("missing"), None);
    assert_eq!(
        response.get_all("set-cookie"),
        vec!["a=1; Path=/", "b=2; HttpOnly"]
    );
    assert_eq!(
        response.get_set_cookie(),
        vec!["a=1; Path=/", "b=2; HttpOnly"]
    );
    assert_eq!(response.raw_headers().len(), 6);
    let header_map_cookies = response.headers().get_all("set-cookie").iter().count();
    assert_eq!(
        header_map_cookies, 2,
        "HeaderMap must preserve both Set-Cookie values"
    );

    assert_eq!(response.text(), String::from_utf8(body.clone()).unwrap());
    assert_eq!(response.bytes().as_ref(), body.as_slice());
    let parsed: Value = response.json().expect("json");
    assert_eq!(parsed, json!({"ok": true, "value": 42}));

    let mut streamed = Vec::new();
    let mut stream = response.bytes_stream();
    while let Some(chunk) = stream.next().await {
        streamed.extend_from_slice(&chunk.expect("stream chunk"));
    }
    assert_eq!(streamed, body);

    let requests = fake.requests();
    assert_eq!(requests.len(), 1);
    assert_eq!(requests[0].url, "https://gateway.example.test/v1/proxy");
    assert_eq!(requests[0].method, "POST");

    let stats = client.stats();
    assert_eq!(stats.requests, 1);
    assert_eq!(stats.successes, 1);
    assert_eq!(stats.failures, 0);
}

#[tokio::test]
async fn binary_body_and_json_decode_error() {
    let binary = vec![0u8, 1, 2, 254, 255];
    let fake = FakeTransport::new(vec![Ok(response_with(
        vec![("Content-Type", "application/octet-stream")],
        200,
        binary.clone(),
    ))]);
    let client = client_with(fake);
    let response = client
        .request(
            spider_proxy::Method::GET,
            "https://target.example.com/blob",
            ProxyRequestOptions::new(),
        )
        .await
        .expect("response");
    assert_eq!(response.status_code(), 200);
    assert_eq!(response.bytes().as_ref(), binary.as_slice());
    assert!(response.json::<Value>().is_err());
    let mut streamed = Vec::new();
    let mut stream = response.bytes_stream();
    while let Some(chunk) = stream.next().await {
        streamed.extend_from_slice(&chunk.expect("chunk"));
    }
    assert_eq!(streamed, binary);
}

#[tokio::test]
async fn gateway_error_header_overrides_target_status_semantics() {
    let fake = FakeTransport::new(vec![
        Ok(response_with(
            vec![
                ("Content-Type", "application/json"),
                ("X-SP-Error-Code", "SSRF_BLOCKED"),
                ("X-SP-Request-Id", "header-req"),
            ],
            403,
            br#"{"error":{"code":"SSRF_BLOCKED","message":"blocked by policy","requestId":"envelope-req","retryable":false}}"#.to_vec(),
        )),
        Ok(response_with(
            vec![("X-SP-Error-Code", "INVALID_REQUEST")],
            400,
            b"not-json".to_vec(),
        )),
    ]);
    let client = client_with(fake);

    let error = client
        .get("https://target.example.com/blocked")
        .await
        .expect_err("gateway error");
    match &error {
        ProxyError::SecurityError(details) => {
            assert_eq!(details.code, "SSRF_BLOCKED");
            assert_eq!(details.message, "blocked by policy");
            assert_eq!(details.request_id.as_deref(), Some("envelope-req"));
            assert_eq!(details.http_status, Some(403));
            assert!(!details.retryable);
        }
        other => panic!("expected SecurityError, got {other:?}"),
    }
    assert_eq!(error.code(), "SSRF_BLOCKED");
    assert_eq!(error.exception_name(), "SecurityError");
    assert_eq!(error.request_id(), Some("envelope-req"));
    assert_eq!(error.http_status(), Some(403));

    let fallback = client
        .get("https://target.example.com/broken")
        .await
        .expect_err("gateway error fallback");
    assert_eq!(fallback.code(), "INVALID_REQUEST");
    assert_eq!(fallback.exception_name(), "InvalidRequestError");
    assert_eq!(fallback.http_status(), Some(400));
}

#[tokio::test]
async fn target_5xx_without_error_header_is_a_normal_response() {
    let fake = FakeTransport::new(vec![Ok(response_with(
        vec![("Content-Type", "text/plain")],
        500,
        b"upstream failed".to_vec(),
    ))]);
    let client = client_with(fake);
    let response = client
        .get("https://target.example.com/error")
        .await
        .expect("target response");
    assert_eq!(response.status_code(), 500);
    assert_eq!(response.text(), "upstream failed");
    assert!(response.request_id().is_none());
    assert!(response.gateway_version().is_none());
}
