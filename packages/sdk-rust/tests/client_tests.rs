use std::collections::VecDeque;
use std::fs;
use std::future::Future;
use std::path::PathBuf;
use std::pin::Pin;
use std::str::FromStr;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

use base64::Engine as _;
use base64::engine::general_purpose::STANDARD;
use serde_json::{Value, json};
use spider_proxy::{
    Clock, MatchKind, Method, Policy, ProxyError, ProxyNode, ProxyRequestOptions, ProxyResponse,
    RetryConfig, Rng, SchedulerConfig, SpiderProxy, Strategy, Transport, TransportError,
    TransportRequest, TransportResponse, error_info, hostname_from_url, is_retryable_error_code,
    is_supported_method, normalize_hostname,
};

#[derive(Clone, Default)]
struct TestClock {
    now_ms: Arc<AtomicU64>,
}

impl TestClock {
    fn new(now_ms: u64) -> Self {
        TestClock {
            now_ms: Arc::new(AtomicU64::new(now_ms)),
        }
    }

    fn advance(&self, delta_ms: u64) {
        self.now_ms.fetch_add(delta_ms, Ordering::SeqCst);
    }
}

impl Clock for TestClock {
    fn now_ms(&self) -> u64 {
        self.now_ms.load(Ordering::SeqCst)
    }
}

#[derive(Clone)]
struct TestRng {
    values: Arc<Mutex<VecDeque<f64>>>,
    calls: Arc<AtomicU64>,
}

impl TestRng {
    fn new(values: Vec<f64>) -> Self {
        TestRng {
            values: Arc::new(Mutex::new(values.into())),
            calls: Arc::new(AtomicU64::new(0)),
        }
    }

    fn calls(&self) -> u64 {
        self.calls.load(Ordering::SeqCst)
    }
}

impl Rng for TestRng {
    fn next_f64(&self) -> f64 {
        self.calls.fetch_add(1, Ordering::SeqCst);
        self.values.lock().unwrap().pop_front().unwrap_or(0.0)
    }
}

enum Script {
    Reply(TransportResponse),
    Fail(TransportError),
    SleepReply {
        millis: u64,
        result: Result<TransportResponse, TransportError>,
    },
    AdvanceReply {
        clock: TestClock,
        delta_ms: u64,
        result: Result<TransportResponse, TransportError>,
    },
}

struct FakeInner {
    scripts: Mutex<VecDeque<Script>>,
    requests: Mutex<Vec<TransportRequest>>,
}

#[derive(Clone)]
struct FakeTransport {
    inner: Arc<FakeInner>,
}

impl FakeTransport {
    fn new(scripts: Vec<Script>) -> Self {
        FakeTransport {
            inner: Arc::new(FakeInner {
                scripts: Mutex::new(scripts.into()),
                requests: Mutex::new(Vec::new()),
            }),
        }
    }

    fn requests(&self) -> Vec<TransportRequest> {
        self.inner.requests.lock().unwrap().clone()
    }

    fn request_count(&self) -> usize {
        self.inner.requests.lock().unwrap().len()
    }
}

impl Transport for FakeTransport {
    fn send(
        &self,
        request: TransportRequest,
    ) -> Pin<Box<dyn Future<Output = Result<TransportResponse, TransportError>> + Send + '_>> {
        self.inner.requests.lock().unwrap().push(request);
        let script = self
            .inner
            .scripts
            .lock()
            .unwrap()
            .pop_front()
            .unwrap_or_else(|| Script::Fail(TransportError::new("unexpected request")));
        match script {
            Script::Reply(response) => Box::pin(async move { Ok(response) }),
            Script::Fail(error) => Box::pin(async move { Err(error) }),
            Script::SleepReply { millis, result } => Box::pin(async move {
                tokio::time::sleep(Duration::from_millis(millis)).await;
                result
            }),
            Script::AdvanceReply {
                clock,
                delta_ms,
                result,
            } => Box::pin(async move {
                clock.advance(delta_ms);
                result
            }),
        }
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

fn transport_response(
    status: u16,
    headers: Vec<(&str, &str)>,
    body: impl Into<Vec<u8>>,
) -> TransportResponse {
    TransportResponse {
        status,
        headers: headers
            .into_iter()
            .map(|(name, value)| (name.to_string(), value.to_string()))
            .collect(),
        body: body.into(),
    }
}

fn reply(status: u16, body: impl Into<Vec<u8>>) -> Script {
    Script::Reply(transport_response(
        status,
        vec![
            ("X-SP-Request-Id", "req-1"),
            ("X-SP-Gateway-Version", "1.0.0"),
        ],
        body,
    ))
}

fn gateway_error_script(code: &str, message: &str, request_id: &str) -> Script {
    let info = error_info(code).expect("known error code");
    let body = json!({
        "error": {
            "code": code,
            "message": message,
            "requestId": request_id,
            "retryable": info.retryable,
        }
    });
    Script::Reply(transport_response(
        info.http_status,
        vec![
            ("Content-Type", "application/json"),
            ("X-SP-Error-Code", code),
            ("X-SP-Request-Id", request_id),
        ],
        serde_json::to_vec(&body).unwrap(),
    ))
}

fn base_builder(fake: &FakeTransport) -> spider_proxy::SpiderProxyBuilder {
    SpiderProxy::builder()
        .key_id("key-1")
        .secret("secret-1")
        .transport(Box::new(fake.clone()))
}

fn header_value<'a>(request: &'a TransportRequest, name: &str) -> Option<&'a str> {
    request
        .headers
        .iter()
        .find(|(key, _)| key.eq_ignore_ascii_case(name))
        .map(|(_, value)| value.as_str())
}

fn wire_body(request: &TransportRequest) -> Value {
    serde_json::from_slice(&request.body).expect("wire JSON body")
}

#[test]
fn signing_and_wire_serialization() {
    let clock = TestClock::new(1_700_000_000_000);
    let fake = FakeTransport::new(vec![Script::Reply(transport_response(
        200,
        vec![
            ("X-SP-Request-Id", "req-sign"),
            ("X-SP-Gateway-Version", "2.3.4"),
        ],
        b"ok".to_vec(),
    ))]);
    let client = base_builder(&fake)
        .nodes(vec![ProxyNode::new("node-a", "https://gw.example.test///")])
        .timeout_ms(30_000)
        .clock(Box::new(clock.clone()))
        .build()
        .expect("build");
    let body = b"hello-binary".to_vec();
    let options = ProxyRequestOptions::new()
        .header("X-Custom-Header", "Value1")
        .header("Content-Type", "application/json")
        .body(body.clone())
        .follow_redirects(false)
        .max_redirects(9)
        .max_response_bytes(100_000_000);
    let runtime = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
        .unwrap();
    let response: ProxyResponse = runtime
        .block_on(client.request(Method::POST, "https://target.example.com/a", options))
        .expect("response");
    assert_eq!(response.status_code(), 200);
    assert_eq!(response.text(), "ok");
    assert_eq!(response.request_id(), Some("req-sign"));
    assert_eq!(response.gateway_version(), Some("2.3.4"));
    assert_eq!(response.node_id(), "node-a");

    let requests = fake.requests();
    assert_eq!(requests.len(), 1);
    let request = &requests[0];
    assert_eq!(request.url, "https://gw.example.test/v1/proxy");
    assert_eq!(request.method, "POST");
    assert_eq!(
        header_value(request, "Content-Type"),
        Some("application/json")
    );
    assert_eq!(header_value(request, "X-SP-Version"), Some("1"));
    assert_eq!(header_value(request, "X-SP-Key-Id"), Some("key-1"));
    assert_eq!(header_value(request, "X-SP-Timestamp"), Some("1700000000"));
    let nonce = header_value(request, "X-SP-Nonce").expect("nonce");
    assert_eq!(nonce.len(), 32);
    assert!(nonce.chars().all(|c| c.is_ascii_hexdigit()));
    let body_hash = spider_proxy::compute_content_sha256(&request.body);
    assert_eq!(
        header_value(request, "X-SP-Content-SHA256"),
        Some(body_hash.as_str())
    );
    let expected_signature = spider_proxy::sign_request(
        "secret-1",
        "POST",
        "/v1/proxy",
        "1700000000",
        nonce,
        &request.body,
    )
    .signature;
    assert_eq!(
        header_value(request, "X-SP-Signature"),
        Some(expected_signature.as_str())
    );

    let wire = wire_body(request);
    let object = wire.as_object().expect("wire object");
    let mut keys: Vec<&str> = object.keys().map(String::as_str).collect();
    keys.sort();
    assert_eq!(keys, vec!["body", "headers", "method", "options", "url"]);
    assert_eq!(wire["url"], "https://target.example.com/a");
    assert_eq!(wire["method"], "POST");
    assert_eq!(wire["headers"]["content-type"], "application/json");
    assert_eq!(wire["headers"]["x-custom-header"], "Value1");
    assert_eq!(wire["body"]["encoding"], "base64");
    let decoded = STANDARD
        .decode(wire["body"]["data"].as_str().unwrap())
        .expect("base64");
    assert_eq!(decoded, body);
    assert_eq!(wire["options"]["timeoutMs"], 24_000);
    assert_eq!(wire["options"]["followRedirects"], false);
    assert_eq!(wire["options"]["maxRedirects"], 5);
    assert_eq!(wire["options"]["maxResponseBytes"], 4_194_304);
}

#[tokio::test]
async fn default_request_options_wire_values() {
    let clock = TestClock::new(1_700_000_000_000);
    let fake = FakeTransport::new(vec![reply(200, b"ok".to_vec())]);
    let client = base_builder(&fake)
        .nodes(vec![ProxyNode::new("node-a", "https://gw.example.test/")])
        .clock(Box::new(clock))
        .build()
        .expect("build");
    let response = client
        .get("https://target.example.com/default")
        .await
        .expect("response");
    assert_eq!(response.status_code(), 200);
    let requests = fake.requests();
    let wire = wire_body(&requests[0]);
    assert_eq!(wire["method"], "GET");
    assert_eq!(wire["headers"], json!({}));
    assert_eq!(wire["body"], Value::Null);
    assert_eq!(
        wire["options"],
        json!({
            "timeoutMs": 24_000,
            "followRedirects": true,
            "maxRedirects": 5,
            "maxResponseBytes": 4_194_304,
        })
    );
}

#[tokio::test]
async fn proxy_request_options_builders_and_validation() {
    let options = ProxyRequestOptions::new()
        .region("us-west-2")
        .strategy(Strategy::RoundRobin)
        .session_key("sess")
        .timeout(Duration::from_millis(5000))
        .max_retries(1)
        .idempotent(true)
        .header("A", "1")
        .headers(vec![("B".to_string(), "2".to_string())])
        .body(vec![1, 2, 3])
        .follow_redirects(false)
        .max_redirects(2)
        .max_response_bytes(1024)
        .timeout_ms(7000);
    assert_eq!(options.region.as_deref(), Some("us-west-2"));
    assert_eq!(options.strategy, Some(Strategy::RoundRobin));
    assert_eq!(options.session_key.as_deref(), Some("sess"));
    assert_eq!(options.timeout, Some(Duration::from_millis(7000)));
    assert_eq!(options.max_retries, Some(1));
    assert!(options.idempotent);
    assert_eq!(
        options.headers,
        vec![
            ("A".to_string(), "1".to_string()),
            ("B".to_string(), "2".to_string())
        ]
    );
    assert_eq!(options.body, Some(vec![1, 2, 3]));
    assert_eq!(options.follow_redirects, Some(false));
    assert_eq!(options.max_redirects, Some(2));
    assert_eq!(options.max_response_bytes, Some(1024));

    let fake = FakeTransport::new(Vec::new());
    let client = base_builder(&fake)
        .nodes(vec![ProxyNode::new("node-a", "https://gw.example.test/")])
        .build()
        .expect("build");

    let method_error = client
        .request(
            Method::TRACE,
            "https://target.example.com/",
            ProxyRequestOptions::new(),
        )
        .await
        .expect_err("unsupported method");
    assert!(matches!(method_error, ProxyError::InvalidRequestError(_)));
    assert_eq!(method_error.code(), "UNSUPPORTED_METHOD");
    assert!(!method_error.retryable());

    let body_error = client
        .request(
            Method::GET,
            "https://target.example.com/",
            ProxyRequestOptions::new().body(b"nope".to_vec()),
        )
        .await
        .expect_err("GET body");
    assert_eq!(body_error.code(), "INVALID_REQUEST");
    assert!(matches!(body_error, ProxyError::InvalidRequestError(_)));

    let url_error = client.get("not a url").await.expect_err("invalid URL");
    assert_eq!(url_error.code(), "INVALID_URL");
    assert!(matches!(url_error, ProxyError::InvalidRequestError(_)));
    assert_eq!(fake.request_count(), 0);

    assert!(is_supported_method("get"));
    assert!(is_supported_method("OPTIONS"));
    assert!(!is_supported_method("TRACE"));
    assert_eq!(
        Strategy::from_str("weighted_random").unwrap(),
        Strategy::WeightedRandom
    );
    assert_eq!(Strategy::WeightedRandom.as_str(), "weighted_random");
    assert_eq!(Strategy::WeightedRandom.to_string(), "weighted_random");
    assert!(Strategy::from_str("bogus").is_err());
    assert_eq!(normalize_hostname("API.Example.COM."), "api.example.com");
    assert_eq!(
        hostname_from_url("https://EXAMPLE.com./path").unwrap(),
        "example.com"
    );
    assert!(hostname_from_url("not a url").is_err());
    assert!(hostname_from_url("mailto:user@example.com").is_err());
}

#[tokio::test]
async fn gateway_error_exception_mapping_and_health_effects() {
    let cases = [
        ("AUTH_FAILED", "AuthenticationError", false),
        ("AUTH_TIMESTAMP_EXPIRED", "AuthenticationError", false),
        ("INVALID_REQUEST", "InvalidRequestError", false),
        ("INVALID_URL", "InvalidRequestError", false),
        ("UNSUPPORTED_METHOD", "InvalidRequestError", false),
        ("LEGACY_DISABLED", "InvalidRequestError", false),
        ("SSRF_BLOCKED", "SecurityError", false),
        ("TARGET_REDIRECT_BLOCKED", "SecurityError", false),
        ("REQUEST_TOO_LARGE", "PayloadTooLargeError", false),
        ("RESPONSE_TOO_LARGE", "PayloadTooLargeError", false),
        ("TARGET_DNS_FAILED", "UpstreamError", true),
        ("TARGET_CONNECT_FAILED", "UpstreamError", true),
        ("TARGET_TLS_FAILED", "UpstreamError", true),
        ("TARGET_TIMEOUT", "UpstreamError", true),
        ("TARGET_RESPONSE_ERROR", "UpstreamError", true),
        ("RATE_LIMITED", "RateLimitedError", true),
        ("GATEWAY_INTERNAL_ERROR", "GatewayError", true),
    ];
    for (code, exception, records_failure) in cases {
        let fake = FakeTransport::new(vec![gateway_error_script(
            code,
            "gateway message",
            "gw-req",
        )]);
        let client = base_builder(&fake)
            .nodes(vec![ProxyNode::new("node-a", "https://gw.example.test/")])
            .retry(fast_retry())
            .build()
            .expect("build");
        let error = client
            .post("https://target.example.com/", Some(b"body".to_vec()))
            .await
            .expect_err("gateway error");
        assert_eq!(error.exception_name(), exception, "{code}");
        assert_eq!(error.code(), code, "{code}");
        assert_eq!(error.message(), "gateway message", "{code}");
        assert_eq!(error.request_id(), Some("gw-req"), "{code}");
        let info = error_info(code).unwrap();
        assert_eq!(error.http_status(), Some(info.http_status), "{code}");
        assert_eq!(error.retryable(), info.retryable, "{code}");
        assert!(error.to_string().contains(code), "{code}: display");
        assert_eq!(fake.request_count(), 1, "{code}: no retry for POST");
        let health = client.health();
        if records_failure {
            assert_eq!(health[0].failures, 1, "{code}: failure recorded");
            assert_eq!(health[0].state.as_str(), "healthy", "{code}: still healthy");
        } else {
            assert_eq!(health[0].requests, 0, "{code}: health untouched");
            assert_eq!(health[0].failures, 0, "{code}: health untouched");
        }
    }
    assert!(is_retryable_error_code("TARGET_TIMEOUT"));
    assert!(!is_retryable_error_code("AUTH_FAILED"));
    assert!(!is_retryable_error_code("UNKNOWN"));
}

#[tokio::test]
async fn retry_get_on_retryable_status_switches_node_and_records_health() {
    let clock = TestClock::new(1_000_000);
    let fake = FakeTransport::new(vec![
        reply(503, b"busy".to_vec()),
        Script::AdvanceReply {
            clock: clock.clone(),
            delta_ms: 25,
            result: Ok(transport_response(
                200,
                vec![("X-SP-Request-Id", "ok-req")],
                b"ok".to_vec(),
            )),
        },
    ]);
    let client = base_builder(&fake)
        .nodes(vec![
            ProxyNode::new("a", "https://a.example.test"),
            ProxyNode::new("b", "https://b.example.test"),
        ])
        .strategy(Strategy::RoundRobin)
        .retry(fast_retry())
        .clock(Box::new(clock.clone()))
        .build()
        .expect("build");

    let response = client
        .get("https://target.example.com/item")
        .await
        .expect("response");
    assert_eq!(response.status_code(), 200);
    assert_eq!(response.text(), "ok");
    assert_eq!(response.node_id(), "b");

    let requests = fake.requests();
    assert_eq!(requests.len(), 2);
    assert_eq!(requests[0].url, "https://a.example.test/v1/proxy");
    assert_eq!(requests[1].url, "https://b.example.test/v1/proxy");

    let health = client.health();
    let a = health.iter().find(|h| h.node_id == "a").unwrap();
    let b = health.iter().find(|h| h.node_id == "b").unwrap();
    assert_eq!(a.requests, 1);
    assert_eq!(a.failures, 1);
    assert_eq!(a.successes, 0);
    assert_eq!(a.state.as_str(), "healthy");
    assert_eq!(a.last_failure_at, Some(1_000_000));
    assert_eq!(b.requests, 1);
    assert_eq!(b.successes, 1);
    assert_eq!(b.failures, 0);
    assert_eq!(b.latency_ewma_ms, 25.0);
    assert_eq!(b.last_success_at, Some(1_000_025));

    let stats = client.stats();
    assert_eq!(stats.requests, 1);
    assert_eq!(stats.successes, 1);
    assert_eq!(stats.failures, 0);
    assert_eq!(stats.retries, 1);
    assert_eq!(stats.attempts, 2);
    assert_eq!(stats.metrics.len(), 2);
}

#[tokio::test]
async fn retry_methods_idempotency_and_non_retryable_status() {
    // POST target 503 is not replay-safe -> returned as-is, single attempt.
    let fake = FakeTransport::new(vec![reply(503, b"busy".to_vec())]);
    let client = base_builder(&fake)
        .nodes(vec![
            ProxyNode::new("a", "https://a.example.test"),
            ProxyNode::new("b", "https://b.example.test"),
        ])
        .strategy(Strategy::RoundRobin)
        .retry(fast_retry())
        .build()
        .expect("build");
    let response = client
        .post("https://target.example.com/", Some(b"payload".to_vec()))
        .await
        .expect("target response");
    assert_eq!(response.status_code(), 503);
    assert_eq!(response.node_id(), "a");
    assert_eq!(fake.request_count(), 1);
    assert_eq!(client.stats().retries, 0);
    assert_eq!(client.health()[0].failures, 1);

    // POST with explicit idempotent=true is retried and switches node.
    let clock = TestClock::new(2_000_000);
    let fake = FakeTransport::new(vec![
        reply(503, b"busy".to_vec()),
        reply(200, b"ok".to_vec()),
    ]);
    let client = base_builder(&fake)
        .nodes(vec![
            ProxyNode::new("a", "https://a.example.test"),
            ProxyNode::new("b", "https://b.example.test"),
        ])
        .strategy(Strategy::RoundRobin)
        .retry(fast_retry())
        .clock(Box::new(clock))
        .build()
        .expect("build");
    let options = ProxyRequestOptions::new()
        .idempotent(true)
        .body(b"payload".to_vec());
    let response = client
        .request(Method::POST, "https://target.example.com/", options)
        .await
        .expect("response");
    assert_eq!(response.status_code(), 200);
    assert_eq!(response.node_id(), "b");
    assert_eq!(fake.request_count(), 2);
    assert_eq!(client.stats().retries, 1);

    // maxRetries=0 disables retries.
    let fake = FakeTransport::new(vec![reply(503, b"busy".to_vec())]);
    let client = base_builder(&fake)
        .nodes(vec![
            ProxyNode::new("a", "https://a.example.test"),
            ProxyNode::new("b", "https://b.example.test"),
        ])
        .max_retries(0)
        .retry(fast_retry())
        .build()
        .expect("build");
    let response = client
        .get("https://target.example.com/")
        .await
        .expect("response");
    assert_eq!(response.status_code(), 503);
    assert_eq!(fake.request_count(), 1);
    assert_eq!(client.stats().retries, 0);

    // Non-retryable target status (404) is returned once and records success.
    let fake = FakeTransport::new(vec![reply(404, b"missing".to_vec())]);
    let client = base_builder(&fake)
        .nodes(vec![
            ProxyNode::new("a", "https://a.example.test"),
            ProxyNode::new("b", "https://b.example.test"),
        ])
        .retry(fast_retry())
        .build()
        .expect("build");
    let response = client
        .get("https://target.example.com/missing")
        .await
        .expect("response");
    assert_eq!(response.status_code(), 404);
    assert_eq!(response.text(), "missing");
    assert_eq!(fake.request_count(), 1);
    assert_eq!(client.health()[0].successes, 1);
    assert_eq!(client.health()[0].failures, 0);
}

#[tokio::test]
async fn gateway_retryable_error_retries_and_attempt_limit_applies() {
    // GET retries a retryable gateway error on the alternative node.
    let clock = TestClock::new(3_000_000);
    let fake = FakeTransport::new(vec![
        gateway_error_script("TARGET_TIMEOUT", "took too long", "req-1"),
        reply(200, b"ok".to_vec()),
    ]);
    let client = base_builder(&fake)
        .nodes(vec![
            ProxyNode::new("a", "https://a.example.test"),
            ProxyNode::new("b", "https://b.example.test"),
        ])
        .strategy(Strategy::RoundRobin)
        .retry(fast_retry())
        .clock(Box::new(clock))
        .build()
        .expect("build");
    let response = client
        .get("https://target.example.com/")
        .await
        .expect("response");
    assert_eq!(response.status_code(), 200);
    assert_eq!(response.node_id(), "b");
    assert_eq!(fake.request_count(), 2);
    assert_eq!(client.stats().retries, 1);
    assert_eq!(client.stats().attempts, 2);

    // Single node: retry reuses the same node because it remains eligible.
    let fake = FakeTransport::new(vec![
        gateway_error_script("RATE_LIMITED", "slow down", "req-rl"),
        reply(200, b"ok".to_vec()),
    ]);
    let client = base_builder(&fake)
        .nodes(vec![ProxyNode::new("a", "https://a.example.test")])
        .retry(fast_retry())
        .build()
        .expect("build");
    let response = client
        .get("https://target.example.com/")
        .await
        .expect("response");
    assert_eq!(response.node_id(), "a");
    assert_eq!(response.status_code(), 200);
    assert_eq!(fake.request_count(), 2);
    assert_eq!(client.health()[0].failures, 1);
    assert_eq!(client.health()[0].successes, 1);
    assert_eq!(client.health()[0].requests, 2);

    // Total attempts = min(1 + maxRetries, retry.maxAttempts).
    let clock = TestClock::new(4_000_000);
    let fake = FakeTransport::new(vec![
        gateway_error_script("TARGET_TIMEOUT", "timeout 1", "req-1"),
        gateway_error_script("TARGET_TIMEOUT", "timeout 2", "req-2"),
        reply(200, b"should-not-be-used".to_vec()),
    ]);
    let client = base_builder(&fake)
        .nodes(vec![
            ProxyNode::new("a", "https://a.example.test"),
            ProxyNode::new("b", "https://b.example.test"),
        ])
        .strategy(Strategy::RoundRobin)
        .max_retries(5)
        .retry(RetryConfig {
            max_attempts: 2,
            backoff_base_ms: 0,
            backoff_max_ms: 0,
            jitter: false,
            ..RetryConfig::default()
        })
        .clock(Box::new(clock))
        .build()
        .expect("build");
    let error = client
        .get("https://target.example.com/")
        .await
        .expect_err("exhausted");
    assert_eq!(error.code(), "TARGET_TIMEOUT");
    assert!(matches!(error, ProxyError::UpstreamError(_)));
    assert_eq!(fake.request_count(), 2);
    assert_eq!(client.stats().attempts, 2);
    assert_eq!(client.stats().retries, 1);
    assert_eq!(client.stats().failures, 1);
    let health = client.health();
    assert_eq!(health[0].failures, 1);
    assert_eq!(health[1].failures, 1);
}

#[tokio::test]
async fn retry_max_attempts_one_disables_retries_per_configuration() {
    let fake = FakeTransport::new(vec![reply(503, b"busy".to_vec())]);
    let client = base_builder(&fake)
        .nodes(vec![ProxyNode::new("a", "https://a.example.test")])
        .max_retries(4)
        .retry(RetryConfig {
            max_attempts: 1,
            ..fast_retry()
        })
        .build()
        .expect("build");
    let response = client
        .get("https://target.example.com/")
        .await
        .expect("response");
    assert_eq!(response.status_code(), 503);
    assert_eq!(fake.request_count(), 1);
    assert_eq!(client.stats().retries, 0);
}

fn repo_root() -> PathBuf {
    let manifest = std::path::Path::new(env!("CARGO_MANIFEST_DIR"));
    if manifest.join("packages/protocol/test-vectors").exists() {
        manifest.to_path_buf()
    } else {
        manifest.join("../..").canonicalize().expect("repo root")
    }
}

#[tokio::test]
async fn all_disabled_nodes_return_no_healthy_nodes_without_transport() {
    let fake = FakeTransport::new(Vec::new());
    let disabled = ProxyNode {
        enabled: false,
        ..ProxyNode::new("disabled", "https://disabled.example.test")
    };
    let zero_weight = ProxyNode {
        weight: 0.0,
        ..ProxyNode::new("zero", "https://zero.example.test")
    };
    let client = base_builder(&fake)
        .nodes(vec![disabled, zero_weight])
        .build()
        .expect("build");
    let error = client
        .get("https://target.example.com/")
        .await
        .expect_err("no healthy nodes");
    match &error {
        ProxyError::NoHealthyNodesError { message } => {
            assert!(!message.is_empty());
        }
        other => panic!("expected NoHealthyNodesError, got {other:?}"),
    }
    assert_eq!(error.code(), "NO_HEALTHY_NODES");
    assert_eq!(error.exception_name(), "NoHealthyNodesError");
    assert!(!error.retryable());
    assert_eq!(error.http_status(), None);
    assert_eq!(error.request_id(), None);
    assert_eq!(fake.request_count(), 0);
    let health = client.health();
    assert_eq!(health[0].state.as_str(), "disabled");
    let stats = client.stats();
    assert_eq!(stats.requests, 1);
    assert_eq!(stats.failures, 1);
    assert_eq!(stats.attempts, 0);
}

#[tokio::test]
async fn open_node_blocks_requests_until_cooldown_then_half_open_recovers() {
    let clock = TestClock::new(1_000_000);
    let fake = FakeTransport::new(vec![
        reply(503, b"down".to_vec()),
        reply(200, b"recovered".to_vec()),
    ]);
    let client = base_builder(&fake)
        .nodes(vec![
            ProxyNode::new("a", "https://a.example.test"),
            ProxyNode {
                enabled: false,
                ..ProxyNode::new("d", "https://d.example.test")
            },
            ProxyNode {
                weight: 0.0,
                ..ProxyNode::new("z", "https://z.example.test")
            },
        ])
        .strict(false)
        .max_retries(0)
        .scheduler(SchedulerConfig {
            open_after_consecutive_failures: 1,
            cooldown_ms: 30_000,
            ..SchedulerConfig::default()
        })
        .retry(fast_retry())
        .clock(Box::new(clock.clone()))
        .build()
        .expect("build");

    let first = client
        .get("https://target.example.com/")
        .await
        .expect("target response");
    assert_eq!(first.status_code(), 503);
    assert_eq!(first.node_id(), "a");
    let health = client.health();
    let a = health.iter().find(|h| h.node_id == "a").unwrap();
    assert_eq!(a.state.as_str(), "open");
    assert_eq!(a.cooldown_until, Some(1_030_000));
    let d = health.iter().find(|h| h.node_id == "d").unwrap();
    assert_eq!(d.state.as_str(), "disabled");
    let z = health.iter().find(|h| h.node_id == "z").unwrap();
    assert_eq!(z.requests, 0);
    assert_eq!(z.state.as_str(), "healthy");

    let blocked = client
        .get("https://target.example.com/")
        .await
        .expect_err("open node must not be bypassed");
    assert!(matches!(blocked, ProxyError::NoHealthyNodesError { .. }));
    assert_eq!(fake.request_count(), 1);

    clock.advance(30_000);
    let recovered = client
        .get("https://target.example.com/")
        .await
        .expect("recovered");
    assert_eq!(recovered.status_code(), 200);
    assert_eq!(recovered.text(), "recovered");
    assert_eq!(recovered.node_id(), "a");
    assert_eq!(fake.request_count(), 2);
    let health = client.health();
    let a = health.iter().find(|h| h.node_id == "a").unwrap();
    assert_eq!(a.state.as_str(), "healthy");
    assert_eq!(a.cooldown_until, None);
    assert_eq!(a.requests, 2);
    assert_eq!(a.successes, 1);
    assert_eq!(a.failures, 1);
    assert_eq!(a.consecutive_failures, 0);
    assert_eq!(a.consecutive_successes, 1);
}

#[tokio::test]
async fn config_file_fixture_drives_nodes_policies_and_signing() {
    let clock = TestClock::new(1_700_000_000_000);
    let fake = FakeTransport::new(vec![
        reply(200, b"api".to_vec()),
        reply(200, b"com".to_vec()),
        reply(200, b"default".to_vec()),
        reply(200, b"override".to_vec()),
    ]);
    let fixture = repo_root().join("tests/fixtures/config/spider-proxy.yaml");
    let client = SpiderProxy::builder()
        .config_file(fixture)
        .secret("fixture-secret")
        .transport(Box::new(fake.clone()))
        .clock(Box::new(clock))
        .build()
        .expect("build from fixture");

    let nodes = client.nodes();
    assert_eq!(nodes.len(), 2);
    assert_eq!(nodes[0].id, "test-a");
    assert_eq!(nodes[0].region.as_deref(), Some("us-east-1"));
    assert!(!nodes[1].enabled);
    let health = client.health();
    assert_eq!(health[1].state.as_str(), "disabled");

    let response = client
        .get("https://api.example.org/v1")
        .await
        .expect("api response");
    assert_eq!(response.text(), "api");
    assert_eq!(response.node_id(), "test-a");

    let response = client
        .get("https://www.example.com/")
        .await
        .expect("suffix response");
    assert_eq!(response.text(), "com");
    let response = client
        .get("https://other.org/")
        .await
        .expect("default response");
    assert_eq!(response.text(), "default");

    let options = ProxyRequestOptions::new().timeout_ms(3000);
    let response = client
        .request(Method::GET, "https://api.example.org/override", options)
        .await
        .expect("override response");
    assert_eq!(response.text(), "override");

    let requests = fake.requests();
    assert_eq!(requests.len(), 4);
    for request in &requests {
        assert_eq!(request.url, "https://a.example.test/v1/proxy");
        assert_eq!(header_value(request, "X-SP-Key-Id"), Some("test-key"));
        let nonce = header_value(request, "X-SP-Nonce").unwrap();
        let expected = spider_proxy::sign_request(
            "fixture-secret",
            "POST",
            "/v1/proxy",
            "1700000000",
            nonce,
            &request.body,
        )
        .signature;
        assert_eq!(
            header_value(request, "X-SP-Signature"),
            Some(expected.as_str())
        );
    }
    assert_eq!(wire_body(&requests[0])["options"]["timeoutMs"], 9000);
    assert_eq!(wire_body(&requests[1])["options"]["timeoutMs"], 15000);
    assert_eq!(wire_body(&requests[2])["options"]["timeoutMs"], 15000);
    assert_eq!(wire_body(&requests[3])["options"]["timeoutMs"], 3000);
}

#[tokio::test]
async fn policy_matching_precedence_preferred_regions_and_overrides() {
    let clock = TestClock::new(6_000_000);
    let fake = FakeTransport::new(vec![
        reply(200, b"exact".to_vec()),
        reply(200, b"suffix".to_vec()),
        reply(200, b"none".to_vec()),
    ]);
    let policies = vec![
        Policy {
            domain: "example.com".to_string(),
            match_kind: MatchKind::Suffix,
            strategy: Strategy::RoundRobin,
            timeout_ms: 15000,
            max_retries: 1,
            affinity: false,
            preferred_regions: vec!["us-west-2".to_string()],
        },
        Policy {
            domain: "api.example.com".to_string(),
            match_kind: MatchKind::Exact,
            strategy: Strategy::RoundRobin,
            timeout_ms: 7000,
            max_retries: 0,
            affinity: false,
            preferred_regions: Vec::new(),
        },
    ];
    let node_a = ProxyNode {
        region: Some("us-east-1".to_string()),
        ..ProxyNode::new("a", "https://a.example.test")
    };
    let node_b = ProxyNode {
        region: Some("us-west-2".to_string()),
        ..ProxyNode::new("b", "https://b.example.test")
    };
    let client = base_builder(&fake)
        .nodes(vec![node_a, node_b])
        .policies(policies)
        .timeout_ms(20000)
        .max_retries(2)
        .strategy(Strategy::Auto)
        .retry(fast_retry())
        .clock(Box::new(clock))
        .build()
        .expect("build");

    let exact = client.get("https://api.example.com/").await.expect("exact");
    assert_eq!(exact.node_id(), "a");
    assert_eq!(exact.text(), "exact");

    let suffix = client
        .get("https://www.example.com/")
        .await
        .expect("suffix");
    assert_eq!(suffix.node_id(), "b");
    assert_eq!(suffix.text(), "suffix");

    let none = client.get("https://notexample.com/").await.expect("none");
    assert_eq!(none.node_id(), "a");
    assert_eq!(none.text(), "none");

    let requests = fake.requests();
    assert_eq!(requests.len(), 3);
    assert_eq!(wire_body(&requests[0])["options"]["timeoutMs"], 7000);
    assert_eq!(requests[0].url, "https://a.example.test/v1/proxy");
    assert_eq!(wire_body(&requests[1])["options"]["timeoutMs"], 15000);
    assert_eq!(requests[1].url, "https://b.example.test/v1/proxy");
    assert_eq!(wire_body(&requests[2])["options"]["timeoutMs"], 20000);
    assert_eq!(requests[2].url, "https://a.example.test/v1/proxy");

    // Request overrides beat matched policy values.
    let fake = FakeTransport::new(vec![reply(200, b"override".to_vec())]);
    let client = base_builder(&fake)
        .nodes(vec![ProxyNode::new("a", "https://a.example.test")])
        .policies(vec![Policy {
            domain: "example.com".to_string(),
            match_kind: MatchKind::Suffix,
            strategy: Strategy::RoundRobin,
            timeout_ms: 15000,
            max_retries: 1,
            affinity: false,
            preferred_regions: Vec::new(),
        }])
        .timeout_ms(20000)
        .retry(fast_retry())
        .clock(Box::new(TestClock::new(6_000_000)))
        .build()
        .expect("build");
    let options = ProxyRequestOptions::new().timeout_ms(500).max_retries(0);
    let response = client
        .request(Method::GET, "https://www.example.com/", options)
        .await
        .expect("override");
    assert_eq!(response.status_code(), 200);
    assert_eq!(wire_body(&fake.requests()[0])["options"]["timeoutMs"], 1000);
}

#[tokio::test]
async fn session_affinity_is_stable_and_remaps_when_node_opens() {
    let clock = TestClock::new(1_000_000);
    let fake = FakeTransport::new(vec![
        reply(200, b"first".to_vec()),
        reply(503, b"fail".to_vec()),
        reply(200, b"remapped".to_vec()),
    ]);
    let policy = Policy {
        domain: "example.com".to_string(),
        match_kind: MatchKind::Suffix,
        strategy: Strategy::RoundRobin,
        timeout_ms: 20000,
        max_retries: 0,
        affinity: true,
        preferred_regions: Vec::new(),
    };
    let client = base_builder(&fake)
        .nodes(vec![
            ProxyNode::new("c", "https://c.example.test"),
            ProxyNode::new("a", "https://a.example.test"),
            ProxyNode::new("b", "https://b.example.test"),
        ])
        .policies(vec![policy])
        .max_retries(0)
        .scheduler(SchedulerConfig {
            open_after_consecutive_failures: 1,
            ..SchedulerConfig::default()
        })
        .retry(fast_retry())
        .clock(Box::new(clock))
        .build()
        .expect("build");

    let options = || ProxyRequestOptions::new().session_key("sess-1");
    let first = client
        .request(Method::GET, "https://example.com/a", options())
        .await
        .expect("first");
    assert_eq!(first.node_id(), "a");
    let second = client
        .request(Method::GET, "https://example.com/b", options())
        .await
        .expect("second");
    assert_eq!(second.status_code(), 503);
    assert_eq!(second.node_id(), "a");
    let third = client
        .request(Method::GET, "https://example.com/c", options())
        .await
        .expect("third");
    assert_eq!(third.status_code(), 200);
    assert_eq!(third.text(), "remapped");
    assert_eq!(third.node_id(), "c");

    let requests = fake.requests();
    assert_eq!(requests.len(), 3);
    assert_eq!(requests[0].url, "https://a.example.test/v1/proxy");
    assert_eq!(requests[1].url, "https://a.example.test/v1/proxy");
    assert_eq!(requests[2].url, "https://c.example.test/v1/proxy");
}

#[tokio::test]
async fn region_and_preferred_region_filtering() {
    let fake = FakeTransport::new(vec![
        reply(200, b"c".to_vec()),
        reply(200, b"b".to_vec()),
        reply(200, b"preferred".to_vec()),
        reply(200, b"none-preferred".to_vec()),
        reply(200, b"east".to_vec()),
    ]);
    let nodes = vec![
        ProxyNode {
            region: Some("us-east-1".to_string()),
            ..ProxyNode::new("a", "https://a.example.test")
        },
        ProxyNode {
            region: Some("us-west-2".to_string()),
            ..ProxyNode::new("b", "https://b.example.test")
        },
        ProxyNode {
            region: Some("eu-central-1".to_string()),
            ..ProxyNode::new("c", "https://c.example.test")
        },
        ProxyNode {
            region: Some("us-east-1".to_string()),
            weight: 0.0,
            ..ProxyNode::new("d", "https://d.example.test")
        },
    ];
    let policies = vec![
        Policy {
            domain: "preferred.example.com".to_string(),
            match_kind: MatchKind::Suffix,
            strategy: Strategy::RoundRobin,
            timeout_ms: 20000,
            max_retries: 0,
            affinity: false,
            preferred_regions: vec!["us-west-2".to_string(), "ap-northeast-1".to_string()],
        },
        Policy {
            domain: "none.example.com".to_string(),
            match_kind: MatchKind::Suffix,
            strategy: Strategy::RoundRobin,
            timeout_ms: 20000,
            max_retries: 0,
            affinity: false,
            preferred_regions: vec!["ap-northeast-1".to_string()],
        },
    ];
    let client = base_builder(&fake)
        .nodes(nodes)
        .policies(policies)
        .strategy(Strategy::RoundRobin)
        .timeout_ms(20000)
        .retry(fast_retry())
        .clock(Box::new(TestClock::new(7_000_000)))
        .build()
        .expect("build");

    let response = client
        .request(
            Method::GET,
            "https://target.example.com/",
            ProxyRequestOptions::new().region("eu-central-1"),
        )
        .await
        .expect("region eu");
    assert_eq!(response.node_id(), "c");
    let response = client
        .request(
            Method::GET,
            "https://target.example.com/",
            ProxyRequestOptions::new().region("us-west-2"),
        )
        .await
        .expect("region us-west");
    assert_eq!(response.node_id(), "b");
    let response = client
        .get("https://preferred.example.com/")
        .await
        .expect("preferred");
    assert_eq!(response.node_id(), "b");
    let response = client
        .get("https://none.example.com/")
        .await
        .expect("none preferred");
    assert_eq!(response.node_id(), "a");
    let response = client
        .request(
            Method::GET,
            "https://target.example.com/",
            ProxyRequestOptions::new().region("us-east-1"),
        )
        .await
        .expect("region east");
    assert_eq!(response.node_id(), "a");

    let missing = client
        .request(
            Method::GET,
            "https://target.example.com/",
            ProxyRequestOptions::new().region("ap-northeast-1"),
        )
        .await
        .expect_err("no nodes in region");
    assert!(matches!(missing, ProxyError::NoHealthyNodesError { .. }));
    assert_eq!(fake.request_count(), 5);
}

#[tokio::test]
async fn weighted_random_uses_injected_rng() {
    let rng = TestRng::new(vec![0.0, 0.2, 0.6, 0.999999]);
    let fake = FakeTransport::new(vec![
        reply(200, b"1".to_vec()),
        reply(200, b"2".to_vec()),
        reply(200, b"3".to_vec()),
        reply(200, b"4".to_vec()),
    ]);
    let client = base_builder(&fake)
        .nodes(vec![
            ProxyNode {
                weight: 1.0,
                ..ProxyNode::new("a", "https://a.example.test")
            },
            ProxyNode {
                weight: 3.0,
                ..ProxyNode::new("b", "https://b.example.test")
            },
        ])
        .strategy(Strategy::WeightedRandom)
        .rng(Box::new(rng.clone()))
        .retry(fast_retry())
        .clock(Box::new(TestClock::new(8_000_000)))
        .build()
        .expect("build");
    let mut node_ids = Vec::new();
    for _ in 0..4 {
        let response = client
            .get("https://target.example.com/")
            .await
            .expect("response");
        node_ids.push(response.node_id().to_string());
    }
    assert_eq!(node_ids, vec!["a", "a", "b", "b"]);
    assert_eq!(rng.calls(), 4);
}

#[tokio::test]
async fn transport_errors_map_to_gateway_or_upstream_and_update_health() {
    let clock = TestClock::new(5_000_000);
    let fake = FakeTransport::new(vec![
        Script::Fail(TransportError::timeout("connect timed out")),
        reply(200, b"ok".to_vec()),
    ]);
    let client = base_builder(&fake)
        .nodes(vec![
            ProxyNode::new("a", "https://a.example.test"),
            ProxyNode::new("b", "https://b.example.test"),
        ])
        .strategy(Strategy::RoundRobin)
        .retry(fast_retry())
        .clock(Box::new(clock))
        .build()
        .expect("build");
    let response = client
        .get("https://target.example.com/")
        .await
        .expect("retry after transport timeout");
    assert_eq!(response.status_code(), 200);
    assert_eq!(response.node_id(), "b");
    assert_eq!(fake.request_count(), 2);

    let fake = FakeTransport::new(vec![Script::Fail(TransportError::new(
        "connection refused",
    ))]);
    let client = base_builder(&fake)
        .nodes(vec![ProxyNode::new("a", "https://a.example.test")])
        .retry(fast_retry())
        .build()
        .expect("build");
    let error = client
        .post("https://target.example.com/", None)
        .await
        .expect_err("transport failure");
    assert!(matches!(error, ProxyError::GatewayError(_)));
    assert_eq!(error.code(), "GATEWAY_INTERNAL_ERROR");
    assert_eq!(error.exception_name(), "GatewayError");
    assert!(error.message().contains("gateway transport failed"));
    assert_eq!(fake.request_count(), 1);
    assert_eq!(client.health()[0].failures, 1);
}

#[tokio::test]
async fn total_deadline_caps_backoff_and_stops_at_expiry() {
    // Backoff delay >= remaining time stops without sleeping.
    let clock = TestClock::new(0);
    let fake = FakeTransport::new(vec![Script::AdvanceReply {
        clock: clock.clone(),
        delta_ms: 700,
        result: Err(TransportError::new("connect failed")),
    }]);
    let client = base_builder(&fake)
        .nodes(vec![
            ProxyNode::new("a", "https://a.example.test"),
            ProxyNode::new("b", "https://b.example.test"),
        ])
        .strategy(Strategy::RoundRobin)
        .timeout_ms(1000)
        .retry(RetryConfig {
            max_attempts: 3,
            backoff_base_ms: 500,
            backoff_max_ms: 500,
            jitter: false,
            ..RetryConfig::default()
        })
        .clock(Box::new(clock.clone()))
        .build()
        .expect("build");
    let error = client
        .get("https://target.example.com/")
        .await
        .expect_err("deadline cap");
    assert_eq!(error.code(), "GATEWAY_INTERNAL_ERROR");
    assert_eq!(fake.request_count(), 1);
    assert_eq!(client.stats().attempts, 1);
    assert_eq!(client.stats().retries, 0);
    assert_eq!(client.health()[0].failures, 1);
    assert_eq!(client.health()[1].requests, 0);

    // Attempt that consumes the deadline does not retry.
    let clock = TestClock::new(0);
    let fake = FakeTransport::new(vec![Script::AdvanceReply {
        clock: clock.clone(),
        delta_ms: 1000,
        result: Err(TransportError::new("connect failed")),
    }]);
    let client = base_builder(&fake)
        .nodes(vec![
            ProxyNode::new("a", "https://a.example.test"),
            ProxyNode::new("b", "https://b.example.test"),
        ])
        .timeout_ms(1000)
        .retry(fast_retry())
        .clock(Box::new(clock))
        .build()
        .expect("build");
    let error = client
        .get("https://target.example.com/")
        .await
        .expect_err("deadline exhausted");
    assert_eq!(error.code(), "GATEWAY_INTERNAL_ERROR");
    assert_eq!(fake.request_count(), 1);
    assert_eq!(client.stats().retries, 0);
}

#[tokio::test]
async fn outer_timeout_enforces_total_deadline_and_clamps_payload_timeout() {
    let fake = FakeTransport::new(vec![Script::SleepReply {
        millis: 2000,
        result: Ok(transport_response(200, Vec::new(), b"late".to_vec())),
    }]);
    let client = base_builder(&fake)
        .nodes(vec![ProxyNode::new("a", "https://a.example.test")])
        .timeout_ms(150)
        .retry(fast_retry())
        .build()
        .expect("build");
    let started = Instant::now();
    let error = client
        .get("https://target.example.com/")
        .await
        .expect_err("timeout");
    let elapsed = started.elapsed();
    assert!(
        elapsed < Duration::from_millis(1500),
        "timeout took {elapsed:?}"
    );
    assert!(matches!(error, ProxyError::UpstreamError(_)));
    assert_eq!(error.code(), "TARGET_TIMEOUT");
    assert_eq!(fake.request_count(), 1);
    assert_eq!(client.stats().attempts, 1);
    assert_eq!(client.stats().retries, 0);
    assert_eq!(client.health()[0].failures, 1);
    let wire = wire_body(&fake.requests()[0]);
    assert_eq!(wire["options"]["timeoutMs"], 1000);
}

#[tokio::test]
async fn builder_defaults_secret_env_and_from_file() {
    // All builder setters, including bounds and custom clock/rng.
    let clock = TestClock::new(1_700_000_000_000);
    let fake = FakeTransport::new(vec![reply(200, b"ok".to_vec())]);
    let client = spider_proxy::SpiderProxyBuilder::default()
        .key_id("builder-key")
        .secret("builder-secret")
        .nodes(vec![ProxyNode::new("n", "https://n.example.test")])
        .strategy(Strategy::RoundRobin)
        .timeout(Duration::from_millis(12000))
        .timeout_ms(11000)
        .max_retries(0)
        .strict(false)
        .scheduler(SchedulerConfig {
            min_samples: 2,
            ..SchedulerConfig::default()
        })
        .retry(RetryConfig {
            max_attempts: 1,
            ..fast_retry()
        })
        .rng(Box::new(TestRng::new(vec![0.5])))
        .transport(Box::new(fake.clone()))
        .clock(Box::new(clock.clone()))
        .build()
        .expect("build");
    let response = client
        .get("https://target.example.com/")
        .await
        .expect("response");
    assert_eq!(response.status_code(), 200);
    assert_eq!(
        wire_body(&fake.requests()[0])["options"]["timeoutMs"],
        11000
    );

    // secret_env resolves the secret from the named environment variable.
    let env_name = format!("SP_TEST_RUST_SECRET_ENV_{}", std::process::id());
    // SAFETY: the variable name is unique to this test and is only read by the
    // client built in this test.
    unsafe {
        std::env::set_var(&env_name, "env-secret");
    }
    let fake = FakeTransport::new(vec![reply(200, b"ok".to_vec())]);
    let client = SpiderProxy::builder()
        .key_id("env-key")
        .secret_env(env_name.clone())
        .nodes(vec![ProxyNode::new("n", "https://n.example.test")])
        .transport(Box::new(fake.clone()))
        .clock(Box::new(TestClock::new(1_700_000_000_000)))
        .build()
        .expect("build with env secret");
    let _ = client
        .get("https://target.example.com/")
        .await
        .expect("response");
    let requests = fake.requests();
    let nonce = header_value(&requests[0], "X-SP-Nonce").unwrap();
    let expected_signature = spider_proxy::sign_request(
        "env-secret",
        "POST",
        "/v1/proxy",
        "1700000000",
        nonce,
        &requests[0].body,
    )
    .signature;
    assert_eq!(
        header_value(&requests[0], "X-SP-Signature"),
        Some(expected_signature.as_str())
    );
    unsafe {
        std::env::remove_var(&env_name);
    }

    // Missing secret environment variable is a ConfigError.
    let missing_name = format!("SP_TEST_RUST_MISSING_ENV_{}", std::process::id());
    let error = SpiderProxy::builder()
        .key_id("k")
        .secret_env(missing_name)
        .nodes(vec![ProxyNode::new("n", "https://n.example.test")])
        .build()
        .expect_err("missing secret");
    match &error {
        ProxyError::ConfigError { message } => {
            assert!(message.contains("secret not configured"), "{message}");
        }
        other => panic!("expected ConfigError, got {other:?}"),
    }
    assert_eq!(error.code(), "CONFIG_ERROR");
    assert_eq!(error.exception_name(), "ConfigError");
    assert!(!error.retryable());
    assert_eq!(error.http_status(), None);
    assert_eq!(error.request_id(), None);

    // Missing keyId is a ConfigError.
    let error = SpiderProxy::builder()
        .secret("x")
        .nodes(vec![ProxyNode::new("n", "https://n.example.test")])
        .build()
        .expect_err("missing key id");
    assert!(matches!(error, ProxyError::ConfigError { .. }));

    // from_file loads a config with a literal secret and relative nodesFile.
    let temp_dir = std::env::temp_dir().join(format!(
        "spider-proxy-rust-test-{}-{}",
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
        "version: 1\nauth:\n  keyId: file-key\n  secret: file-secret\nnodesFile: ./nodes.yaml\n",
    )
    .expect("write config");
    fs::write(
        &nodes_path,
        "version: 1\nnodes:\n  - id: file-node\n    region: eu-west-1\n    endpoint: https://file-gw.example.test\n",
    )
    .expect("write nodes");
    let file_client = SpiderProxy::from_file(&config_path).expect("from_file");
    let nodes = file_client.nodes();
    assert_eq!(nodes.len(), 1);
    assert_eq!(nodes[0].id, "file-node");
    assert_eq!(nodes[0].region.as_deref(), Some("eu-west-1"));
    assert_eq!(file_client.health().len(), 1);

    let fake = FakeTransport::new(vec![reply(200, b"file".to_vec())]);
    let file_client = SpiderProxy::builder()
        .config_file(&config_path)
        .timeout_ms(5000)
        .transport(Box::new(fake.clone()))
        .build()
        .expect("build from temp config");
    let response = file_client
        .get("https://target.example.com/")
        .await
        .expect("response");
    assert_eq!(response.text(), "file");
    let request = &fake.requests()[0];
    assert_eq!(header_value(request, "X-SP-Key-Id"), Some("file-key"));
    let nonce = header_value(request, "X-SP-Nonce").unwrap();
    let expected_signature = spider_proxy::sign_request(
        "file-secret",
        "POST",
        "/v1/proxy",
        &header_value(request, "X-SP-Timestamp").unwrap().to_string(),
        nonce,
        &request.body,
    )
    .signature;
    assert_eq!(
        header_value(request, "X-SP-Signature"),
        Some(expected_signature.as_str())
    );
    let _ = fs::remove_dir_all(&temp_dir);
}

#[tokio::test]
async fn close_prevents_further_requests() {
    let fake = FakeTransport::new(vec![reply(200, b"ok".to_vec())]);
    let client = base_builder(&fake)
        .nodes(vec![ProxyNode::new("a", "https://a.example.test")])
        .build()
        .expect("build");
    let response = client
        .get("https://target.example.com/")
        .await
        .expect("response");
    assert_eq!(response.status_code(), 200);
    assert_eq!(client.nodes().len(), 1);
    assert_eq!(client.stats().requests, 1);

    client.close().await;
    let error = client
        .get("https://target.example.com/")
        .await
        .expect_err("closed");
    assert!(matches!(error, ProxyError::ConfigError { .. }));
    assert!(error.message().contains("closed"));
    assert_eq!(error.code(), "CONFIG_ERROR");
    assert_eq!(fake.request_count(), 1);
    assert_eq!(client.stats().requests, 1);
}
