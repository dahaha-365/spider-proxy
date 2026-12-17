//! Async SpiderProxy client, request options, response wrapper and builder.

use std::collections::BTreeMap;
use std::env;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex, MutexGuard};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use base64::Engine as _;
use base64::engine::general_purpose::STANDARD;
use bytes::Bytes;
use futures_util::Stream;
use reqwest::Method;
use reqwest::header::{HeaderMap, HeaderName, HeaderValue};
use serde::de::DeserializeOwned;
use serde::{Deserialize, Serialize};

use crate::config::{
    ConfigParts, Policy, PolicyDefaults, RetryConfig, SchedulerConfig, SpiderProxyConfig, Strategy,
    load_config_parts_file, resolve_policies, validate_config, validate_nodes,
};
use crate::error::{ProxyError, error_info};
use crate::health::NodeHealth;
use crate::models::{ProxyNode, is_supported_method};
use crate::policy::{hostname_from_url, match_policy, resolve_effective_settings};
use crate::retry::{RetryOutcome, compute_backoff_ms, should_retry};
use crate::scheduler::{DefaultRng, Rng, Scheduler, SelectionOptions};
use crate::signer::{auth_headers, generate_nonce};
use crate::transport::{
    ReqwestTransport, Transport, TransportError, TransportRequest, TransportResponse,
};

const PROXY_PATH: &str = "/v1/proxy";
const DEFAULT_FOLLOW_REDIRECTS: bool = true;
const DEFAULT_MAX_REDIRECTS: u8 = 5;
const DEFAULT_MAX_RESPONSE_BYTES: u32 = 4_194_304;
const RESPONSE_STREAM_CHUNK_BYTES: usize = 16 * 1024;

const HEALTH_IGNORED_CODES: [&str; 10] = [
    "AUTH_FAILED",
    "AUTH_TIMESTAMP_EXPIRED",
    "INVALID_REQUEST",
    "INVALID_URL",
    "SSRF_BLOCKED",
    "UNSUPPORTED_METHOD",
    "REQUEST_TOO_LARGE",
    "RESPONSE_TOO_LARGE",
    "TARGET_REDIRECT_BLOCKED",
    "LEGACY_DISABLED",
];

/// Injectable wall clock (milliseconds since Unix epoch).
pub trait Clock: Send + Sync {
    fn now_ms(&self) -> u64;

    fn now_secs(&self) -> u64 {
        self.now_ms() / 1000
    }
}

/// Default system clock.
#[derive(Debug, Default, Clone, Copy)]
pub struct SystemClock;

impl Clock for SystemClock {
    fn now_ms(&self) -> u64 {
        SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap_or_default()
            .as_millis() as u64
    }
}

fn lock<T>(mutex: &Mutex<T>) -> MutexGuard<'_, T> {
    mutex
        .lock()
        .unwrap_or_else(|poisoned| poisoned.into_inner())
}

fn header_first<'a>(headers: &'a [(String, String)], name: &str) -> Option<&'a str> {
    headers
        .iter()
        .find(|(key, _)| key.eq_ignore_ascii_case(name))
        .map(|(_, value)| value.as_str())
}

fn timeout_error(message: &str) -> ProxyError {
    ProxyError::from_code("TARGET_TIMEOUT", message.to_string(), None)
}

#[derive(Debug, Serialize)]
struct WireRequest<'a> {
    url: &'a str,
    method: &'a str,
    headers: BTreeMap<String, String>,
    body: Option<WireBody>,
    options: WireOptions,
}

#[derive(Debug, Serialize)]
struct WireBody {
    encoding: &'static str,
    data: String,
}

#[derive(Debug, Serialize)]
#[serde(rename_all = "camelCase")]
struct WireOptions {
    timeout_ms: u64,
    follow_redirects: bool,
    max_redirects: u8,
    max_response_bytes: u32,
}

#[derive(Debug, Deserialize)]
struct GatewayErrorEnvelope {
    error: GatewayErrorBody,
}

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
struct GatewayErrorBody {
    #[serde(default)]
    message: Option<String>,
    #[serde(default)]
    request_id: Option<String>,
    #[serde(default)]
    retryable: Option<bool>,
}

#[derive(Debug, Default, Clone, Copy)]
struct Counters {
    requests: u64,
    successes: u64,
    failures: u64,
    retries: u64,
    attempts: u64,
}

/// Aggregate client statistics. `metrics` holds the current health snapshot of
/// every configured node.
#[derive(Debug, Clone, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct ProxyStats {
    pub requests: u64,
    pub successes: u64,
    pub failures: u64,
    pub retries: u64,
    pub attempts: u64,
    pub metrics: Vec<NodeHealth>,
}

/// Per-request options. Unset fields fall back to matched policy, then policy
/// defaults, then client configuration.
#[derive(Debug, Clone, Default)]
pub struct ProxyRequestOptions {
    pub region: Option<String>,
    pub strategy: Option<Strategy>,
    pub session_key: Option<String>,
    pub timeout: Option<Duration>,
    pub max_retries: Option<u32>,
    pub idempotent: bool,
    pub headers: Vec<(String, String)>,
    pub body: Option<Vec<u8>>,
    pub follow_redirects: Option<bool>,
    pub max_redirects: Option<u8>,
    pub max_response_bytes: Option<u32>,
}

impl ProxyRequestOptions {
    pub fn new() -> Self {
        ProxyRequestOptions::default()
    }

    pub fn region(mut self, region: impl Into<String>) -> Self {
        self.region = Some(region.into());
        self
    }

    pub fn strategy(mut self, strategy: Strategy) -> Self {
        self.strategy = Some(strategy);
        self
    }

    pub fn session_key(mut self, session_key: impl Into<String>) -> Self {
        self.session_key = Some(session_key.into());
        self
    }

    pub fn timeout(mut self, timeout: Duration) -> Self {
        self.timeout = Some(timeout);
        self
    }

    pub fn timeout_ms(mut self, timeout_ms: u64) -> Self {
        self.timeout = Some(Duration::from_millis(timeout_ms));
        self
    }

    pub fn max_retries(mut self, max_retries: u32) -> Self {
        self.max_retries = Some(max_retries);
        self
    }

    pub fn idempotent(mut self, idempotent: bool) -> Self {
        self.idempotent = idempotent;
        self
    }

    pub fn header(mut self, name: impl Into<String>, value: impl Into<String>) -> Self {
        self.headers.push((name.into(), value.into()));
        self
    }

    pub fn headers(mut self, headers: impl IntoIterator<Item = (String, String)>) -> Self {
        self.headers.extend(headers);
        self
    }

    pub fn body(mut self, body: impl Into<Vec<u8>>) -> Self {
        self.body = Some(body.into());
        self
    }

    pub fn follow_redirects(mut self, follow: bool) -> Self {
        self.follow_redirects = Some(follow);
        self
    }

    pub fn max_redirects(mut self, max_redirects: u8) -> Self {
        self.max_redirects = Some(max_redirects);
        self
    }

    pub fn max_response_bytes(mut self, max_response_bytes: u32) -> Self {
        self.max_response_bytes = Some(max_response_bytes);
        self
    }
}

/// Buffered target response returned by the gateway.
///
/// The gateway buffers target responses; `bytes_stream` consumes the buffered
/// bytes in chunks and does not claim end-to-end zero-buffer streaming.
#[derive(Debug, Clone)]
pub struct ProxyResponse {
    status: u16,
    raw_headers: Vec<(String, String)>,
    header_map: HeaderMap,
    body: Bytes,
    url: String,
    request_id: Option<String>,
    gateway_version: Option<String>,
    node_id: String,
    elapsed_ms: u64,
}

impl ProxyResponse {
    #[allow(clippy::too_many_arguments)]
    fn new(
        status: u16,
        raw_headers: Vec<(String, String)>,
        header_map: HeaderMap,
        body: Bytes,
        url: String,
        request_id: Option<String>,
        gateway_version: Option<String>,
        node_id: String,
        elapsed_ms: u64,
    ) -> Self {
        ProxyResponse {
            status,
            raw_headers,
            header_map,
            body,
            url,
            request_id,
            gateway_version,
            node_id,
            elapsed_ms,
        }
    }

    pub fn status(&self) -> u16 {
        self.status
    }

    pub fn status_code(&self) -> u16 {
        self.status
    }

    /// Multi-value header map (preserves repeated headers such as Set-Cookie).
    pub fn headers(&self) -> &HeaderMap {
        &self.header_map
    }

    /// Raw header pairs exactly as received from the gateway.
    pub fn raw_headers(&self) -> &[(String, String)] {
        &self.raw_headers
    }

    /// First header value matching `name` case-insensitively.
    pub fn header(&self, name: &str) -> Option<&str> {
        self.raw_headers
            .iter()
            .find(|(key, _)| key.eq_ignore_ascii_case(name))
            .map(|(_, value)| value.as_str())
    }

    /// All header values matching `name` case-insensitively.
    pub fn get_all(&self, name: &str) -> Vec<&str> {
        self.raw_headers
            .iter()
            .filter(|(key, _)| key.eq_ignore_ascii_case(name))
            .map(|(_, value)| value.as_str())
            .collect()
    }

    /// All Set-Cookie header values.
    pub fn get_set_cookie(&self) -> Vec<&str> {
        self.get_all("set-cookie")
    }

    /// Buffered body bytes (cheap clone).
    pub fn bytes(&self) -> Bytes {
        self.body.clone()
    }

    /// UTF-8 decoded body (lossy for invalid UTF-8).
    pub fn text(&self) -> String {
        String::from_utf8_lossy(&self.body).into_owned()
    }

    /// Deserialize the buffered JSON body.
    pub fn json<T: DeserializeOwned>(&self) -> Result<T, ProxyError> {
        serde_json::from_slice(&self.body)
            .map_err(|err| ProxyError::config(format!("failed to decode response JSON: {err}")))
    }

    /// Stream the buffered body in chunks.
    pub fn bytes_stream(&self) -> impl Stream<Item = Result<Bytes, ProxyError>> + Send + 'static {
        let chunks: Vec<Result<Bytes, ProxyError>> = self
            .body
            .chunks(RESPONSE_STREAM_CHUNK_BYTES)
            .map(|chunk| Ok(Bytes::copy_from_slice(chunk)))
            .collect();
        futures_util::stream::iter(chunks)
    }

    /// Target URL originally requested.
    pub fn url(&self) -> &str {
        &self.url
    }

    /// Gateway request id (`X-SP-Request-Id`).
    pub fn request_id(&self) -> Option<&str> {
        self.request_id.as_deref()
    }

    /// Gateway version (`X-SP-Gateway-Version`).
    pub fn gateway_version(&self) -> Option<&str> {
        self.gateway_version.as_deref()
    }

    /// Node that served this response.
    pub fn node_id(&self) -> &str {
        &self.node_id
    }

    /// Total elapsed time for the logical request in milliseconds.
    pub fn elapsed_ms(&self) -> u64 {
        self.elapsed_ms
    }
}

struct ClientInner {
    config: SpiderProxyConfig,
    policy_defaults: PolicyDefaults,
    policies: Vec<Policy>,
    policy_version: u32,
    key_id: String,
    secret: String,
    scheduler: Mutex<Scheduler>,
    transport: Arc<dyn Transport>,
    clock: Arc<dyn Clock>,
    rng: Arc<dyn Rng>,
    counters: Mutex<Counters>,
    closed: AtomicBool,
}

impl ClientInner {
    fn record_health_failure(&self, node_id: &str, now_ms: u64) {
        lock(&self.scheduler).record_failure(node_id, now_ms);
    }

    fn record_health_success(&self, node_id: &str, latency_ms: f64, now_ms: u64) {
        lock(&self.scheduler).record_success(node_id, latency_ms, now_ms);
    }

    #[allow(clippy::too_many_arguments)]
    async fn wait_before_retry(
        &self,
        method: &str,
        outcome: &RetryOutcome,
        attempt: u32,
        total_attempts: u32,
        idempotent: bool,
        deadline_exceeded: bool,
        deadline_ms: u64,
    ) -> bool {
        let retry_config = &self.config.retry;
        if !should_retry(
            method,
            outcome,
            attempt,
            total_attempts,
            idempotent,
            deadline_exceeded,
            retry_config,
        ) {
            return false;
        }
        let delay = compute_backoff_ms(attempt, retry_config, self.rng.next_f64());
        let remaining = deadline_ms.saturating_sub(self.clock.now_ms());
        if delay >= remaining {
            return false;
        }
        if delay > 0 {
            tokio::time::sleep(Duration::from_millis(delay)).await;
        }
        if self.clock.now_ms() >= deadline_ms {
            return false;
        }
        lock(&self.counters).retries += 1;
        true
    }

    async fn execute(
        &self,
        method: Method,
        url: &str,
        options: ProxyRequestOptions,
    ) -> Result<ProxyResponse, ProxyError> {
        let method_str = method.as_str().to_ascii_uppercase();
        if !is_supported_method(&method_str) {
            return Err(ProxyError::from_code(
                "UNSUPPORTED_METHOD",
                format!("unsupported method: {method_str}"),
                None,
            ));
        }
        let hostname = hostname_from_url(url)?;
        let matched_policy = match_policy(&self.policies, &hostname);
        let request_timeout_ms = options
            .timeout
            .map(|timeout| timeout.as_millis().min(u64::MAX as u128) as u64);
        let settings = resolve_effective_settings(
            &self.policy_defaults,
            matched_policy,
            options.strategy,
            request_timeout_ms,
            options.max_retries,
        );
        let retry_config = self.config.retry.clone();
        let total_attempts = 1u32
            .saturating_add(settings.max_retries)
            .min(retry_config.max_attempts.max(1));

        if matches!(method_str.as_str(), "GET" | "HEAD")
            && options.body.as_ref().is_some_and(|body| !body.is_empty())
        {
            return Err(ProxyError::from_code(
                "INVALID_REQUEST",
                format!("{method_str} requests must not include a body"),
                None,
            ));
        }

        let mut headers_map = BTreeMap::new();
        for (name, value) in &options.headers {
            headers_map.insert(name.to_ascii_lowercase(), value.clone());
        }
        let follow_redirects = options.follow_redirects.unwrap_or(DEFAULT_FOLLOW_REDIRECTS);
        let max_redirects = options
            .max_redirects
            .unwrap_or(DEFAULT_MAX_REDIRECTS)
            .min(5);
        let max_response_bytes = options
            .max_response_bytes
            .unwrap_or(DEFAULT_MAX_RESPONSE_BYTES)
            .clamp(1, 4_194_304);
        let body_encoded = options.body.as_ref().map(|body| STANDARD.encode(body));

        let start_ms = self.clock.now_ms();
        let deadline_ms = start_ms.saturating_add(settings.timeout_ms);
        let mut attempt: u32 = 1;
        let mut exclude_node: Option<String> = None;
        let mut last_error: Option<ProxyError> = None;
        let mut last_response: Option<ProxyResponse> = None;

        loop {
            let now = self.clock.now_ms();
            let remaining = deadline_ms.saturating_sub(now);
            if remaining == 0 || attempt > total_attempts {
                if let Some(response) = last_response {
                    return Ok(response);
                }
                if let Some(error) = last_error {
                    return Err(error);
                }
                return Err(timeout_error("request deadline exceeded"));
            }

            let selection = {
                let mut scheduler = lock(&self.scheduler);
                scheduler.select(
                    &SelectionOptions {
                        strategy: settings.strategy,
                        region: options.region.as_deref(),
                        preferred_regions: &settings.preferred_regions,
                        affinity: settings.affinity,
                        session_key: options.session_key.as_deref(),
                        hostname: &hostname,
                        policy_version: self.policy_version,
                        exclude_node: exclude_node.as_deref(),
                        now_ms: now,
                    },
                    &*self.rng,
                )
            };
            let candidate = match selection {
                Ok(candidate) => candidate,
                Err(error) => return Err(error),
            };

            let payload_timeout_ms = remaining.clamp(1000, 24000);
            let wire = WireRequest {
                url,
                method: &method_str,
                headers: headers_map.clone(),
                body: body_encoded.as_ref().map(|data| WireBody {
                    encoding: "base64",
                    data: data.clone(),
                }),
                options: WireOptions {
                    timeout_ms: payload_timeout_ms,
                    follow_redirects,
                    max_redirects,
                    max_response_bytes,
                },
            };
            let body_bytes = serde_json::to_vec(&wire)
                .map_err(|err| ProxyError::config(format!("failed to serialize request: {err}")))?;
            let timestamp = self.clock.now_secs().to_string();
            let nonce = generate_nonce();
            let mut transport_headers: Vec<(String, String)> =
                vec![("Content-Type".to_string(), "application/json".to_string())];
            transport_headers.extend(auth_headers(
                &self.key_id,
                &self.secret,
                "POST",
                PROXY_PATH,
                &timestamp,
                &nonce,
                &body_bytes,
            ));
            let endpoint = candidate.node.endpoint.trim_end_matches('/');
            let gateway_url = format!("{endpoint}{PROXY_PATH}");
            let transport_request = TransportRequest {
                url: gateway_url,
                method: "POST".to_string(),
                headers: transport_headers,
                body: body_bytes,
                timeout_ms: remaining.max(1),
            };

            lock(&self.counters).attempts += 1;
            let attempt_start = self.clock.now_ms();
            let send_result = tokio::time::timeout(
                Duration::from_millis(remaining.max(1)),
                self.transport.send(transport_request),
            )
            .await;
            let now_after = self.clock.now_ms();
            let latency_ms = now_after.saturating_sub(attempt_start) as f64;
            let (transport_outcome, outer_timed_out) = match send_result {
                Err(_) => (
                    Err(TransportError::timeout("request deadline exceeded")),
                    true,
                ),
                Ok(result) => (result, false),
            };
            let deadline_exceeded = outer_timed_out || now_after >= deadline_ms;

            match transport_outcome {
                Err(transport_error) => {
                    self.record_health_failure(&candidate.node.id, now_after);
                    let (error, outcome) = if transport_error.timeout || outer_timed_out {
                        let message = if transport_error.message.is_empty() {
                            "request deadline exceeded".to_string()
                        } else {
                            transport_error.message
                        };
                        (
                            timeout_error(&message),
                            RetryOutcome::GatewayError {
                                code: "TARGET_TIMEOUT".to_string(),
                            },
                        )
                    } else {
                        (
                            ProxyError::from_code(
                                "GATEWAY_INTERNAL_ERROR",
                                format!("gateway transport failed: {}", transport_error.message),
                                None,
                            ),
                            RetryOutcome::GatewayError {
                                code: "GATEWAY_INTERNAL_ERROR".to_string(),
                            },
                        )
                    };
                    last_error = Some(error.clone());
                    if self
                        .wait_before_retry(
                            &method_str,
                            &outcome,
                            attempt,
                            total_attempts,
                            options.idempotent,
                            deadline_exceeded,
                            deadline_ms,
                        )
                        .await
                    {
                        exclude_node = Some(candidate.node.id.clone());
                        attempt += 1;
                        continue;
                    }
                    return Err(error);
                }
                Ok(response) => {
                    if let Some(error_code_header) =
                        header_first(&response.headers, "x-sp-error-code")
                    {
                        let code = if error_code_header.trim().is_empty() {
                            "GATEWAY_INTERNAL_ERROR".to_string()
                        } else {
                            error_code_header.trim().to_string()
                        };
                        let parsed = serde_json::from_slice::<GatewayErrorEnvelope>(&response.body)
                            .ok()
                            .map(|envelope| envelope.error);
                        let request_id = parsed
                            .as_ref()
                            .and_then(|body| body.request_id.clone())
                            .filter(|value| !value.is_empty())
                            .or_else(|| {
                                header_first(&response.headers, "x-sp-request-id")
                                    .map(str::to_string)
                            });
                        let message = parsed
                            .as_ref()
                            .and_then(|body| body.message.clone())
                            .unwrap_or_else(|| code.clone());
                        let retryable_hint = parsed.as_ref().and_then(|body| body.retryable);
                        let error = ProxyError::from_gateway_response(
                            &code,
                            Some(message),
                            request_id,
                            retryable_hint,
                            response.status,
                        );
                        if !HEALTH_IGNORED_CODES.contains(&code.as_str()) {
                            self.record_health_failure(&candidate.node.id, now_after);
                        }
                        last_error = Some(error.clone());
                        let outcome = RetryOutcome::GatewayError { code: code.clone() };
                        if self
                            .wait_before_retry(
                                &method_str,
                                &outcome,
                                attempt,
                                total_attempts,
                                options.idempotent,
                                deadline_exceeded,
                                deadline_ms,
                            )
                            .await
                        {
                            exclude_node = Some(candidate.node.id.clone());
                            attempt += 1;
                            continue;
                        }
                        return Err(error);
                    }

                    let response_wrapper = build_proxy_response(
                        &candidate.node.id,
                        url,
                        response,
                        self.clock.as_ref(),
                        start_ms,
                    );
                    if retry_config
                        .retryable_statuses
                        .contains(&response_wrapper.status_code())
                    {
                        self.record_health_failure(&candidate.node.id, now_after);
                        let outcome = RetryOutcome::TargetStatus {
                            status: response_wrapper.status_code(),
                        };
                        last_response = Some(response_wrapper.clone());
                        if self
                            .wait_before_retry(
                                &method_str,
                                &outcome,
                                attempt,
                                total_attempts,
                                options.idempotent,
                                deadline_exceeded,
                                deadline_ms,
                            )
                            .await
                        {
                            exclude_node = Some(candidate.node.id.clone());
                            attempt += 1;
                            continue;
                        }
                        return Ok(response_wrapper);
                    }
                    self.record_health_success(&candidate.node.id, latency_ms, now_after);
                    return Ok(response_wrapper);
                }
            }
        }
    }
}

fn build_proxy_response(
    node_id: &str,
    target_url: &str,
    response: TransportResponse,
    clock: &dyn Clock,
    start_ms: u64,
) -> ProxyResponse {
    let request_id = header_first(&response.headers, "x-sp-request-id").map(str::to_string);
    let gateway_version =
        header_first(&response.headers, "x-sp-gateway-version").map(str::to_string);
    let mut header_map = HeaderMap::new();
    for (name, value) in &response.headers {
        if let (Ok(header_name), Ok(header_value)) = (
            HeaderName::from_bytes(name.as_bytes()),
            HeaderValue::from_str(value),
        ) {
            header_map.append(header_name, header_value);
        }
    }
    let elapsed_ms = clock.now_ms().saturating_sub(start_ms);
    ProxyResponse::new(
        response.status,
        response.headers,
        header_map,
        Bytes::from(response.body),
        target_url.to_string(),
        request_id,
        gateway_version,
        node_id.to_string(),
        elapsed_ms,
    )
}

/// Builder for `SpiderProxy`.
pub struct SpiderProxyBuilder {
    config_file: Option<PathBuf>,
    nodes: Option<Vec<ProxyNode>>,
    policies: Option<Vec<Policy>>,
    strategy: Option<Strategy>,
    timeout_ms: Option<u64>,
    max_retries: Option<u32>,
    strict: Option<bool>,
    secret: Option<String>,
    secret_env: Option<String>,
    key_id: Option<String>,
    transport: Option<Box<dyn Transport>>,
    clock: Option<Box<dyn Clock>>,
    rng: Option<Box<dyn Rng>>,
    scheduler_config: Option<SchedulerConfig>,
    retry_config: Option<RetryConfig>,
}

impl Default for SpiderProxyBuilder {
    fn default() -> Self {
        SpiderProxyBuilder::new()
    }
}

impl SpiderProxyBuilder {
    pub fn new() -> Self {
        SpiderProxyBuilder {
            config_file: None,
            nodes: None,
            policies: None,
            strategy: None,
            timeout_ms: None,
            max_retries: None,
            strict: None,
            secret: None,
            secret_env: None,
            key_id: None,
            transport: None,
            clock: None,
            rng: None,
            scheduler_config: None,
            retry_config: None,
        }
    }

    pub fn config_file(mut self, path: impl Into<PathBuf>) -> Self {
        self.config_file = Some(path.into());
        self
    }

    pub fn nodes(mut self, nodes: Vec<ProxyNode>) -> Self {
        self.nodes = Some(nodes);
        self
    }

    pub fn policies(mut self, policies: Vec<Policy>) -> Self {
        self.policies = Some(policies);
        self
    }

    pub fn strategy(mut self, strategy: Strategy) -> Self {
        self.strategy = Some(strategy);
        self
    }

    pub fn timeout(mut self, timeout: Duration) -> Self {
        self.timeout_ms = Some(timeout.as_millis().min(u64::MAX as u128) as u64);
        self
    }

    pub fn timeout_ms(mut self, timeout_ms: u64) -> Self {
        self.timeout_ms = Some(timeout_ms);
        self
    }

    pub fn max_retries(mut self, max_retries: u32) -> Self {
        self.max_retries = Some(max_retries);
        self
    }

    pub fn strict(mut self, strict: bool) -> Self {
        self.strict = Some(strict);
        self
    }

    pub fn secret(mut self, secret: impl Into<String>) -> Self {
        self.secret = Some(secret.into());
        self
    }

    pub fn secret_env(mut self, secret_env: impl Into<String>) -> Self {
        self.secret_env = Some(secret_env.into());
        self
    }

    pub fn key_id(mut self, key_id: impl Into<String>) -> Self {
        self.key_id = Some(key_id.into());
        self
    }

    pub fn transport(mut self, transport: Box<dyn Transport>) -> Self {
        self.transport = Some(transport);
        self
    }

    pub fn clock(mut self, clock: Box<dyn Clock>) -> Self {
        self.clock = Some(clock);
        self
    }

    pub fn rng(mut self, rng: Box<dyn Rng>) -> Self {
        self.rng = Some(rng);
        self
    }

    pub fn scheduler(mut self, scheduler: SchedulerConfig) -> Self {
        self.scheduler_config = Some(scheduler);
        self
    }

    pub fn retry(mut self, retry: RetryConfig) -> Self {
        self.retry_config = Some(retry);
        self
    }

    pub fn build(self) -> Result<SpiderProxy, ProxyError> {
        let parts = match &self.config_file {
            Some(path) => load_config_parts_file(path)?,
            None => ConfigParts {
                config: SpiderProxyConfig::default(),
                nodes: Vec::new(),
                policies_file: None,
                policy_version: 1,
            },
        };
        let ConfigParts {
            mut config,
            mut nodes,
            policies_file,
            policy_version,
        } = parts;
        if let Some(nodes_override) = self.nodes {
            nodes = nodes_override;
        }
        if let Some(strategy) = self.strategy {
            config.client.strategy = strategy;
        }
        if let Some(timeout_ms) = self.timeout_ms {
            config.client.timeout_ms = timeout_ms;
        }
        if let Some(max_retries) = self.max_retries {
            config.client.max_retries = max_retries;
        }
        if let Some(strict) = self.strict {
            config.client.strict = strict;
        }
        if let Some(key_id) = self.key_id {
            config.auth.key_id = key_id;
        }
        if let Some(secret_env) = self.secret_env {
            config.auth.secret_env = secret_env;
        }
        if let Some(scheduler_config) = self.scheduler_config {
            config.scheduler = scheduler_config;
        }
        if let Some(retry_config) = self.retry_config {
            config.retry = retry_config;
        }
        validate_config(&config)?;
        validate_nodes(&nodes)?;
        let (policy_defaults, policies) =
            resolve_policies(&config, policies_file.as_ref(), self.policies)?;
        let secret = match self.secret {
            Some(secret) => Some(secret),
            None => match &config.auth.secret {
                Some(secret) => Some(secret.clone()),
                None => env::var(&config.auth.secret_env).ok(),
            },
        }
        .filter(|secret| !secret.is_empty())
        .ok_or_else(|| {
            ProxyError::config(format!(
                "secret not configured (set {} or provide secret)",
                config.auth.secret_env
            ))
        })?;
        let transport: Arc<dyn Transport> = match self.transport {
            Some(transport) => Arc::from(transport),
            None => Arc::new(ReqwestTransport::new()),
        };
        let clock: Arc<dyn Clock> = match self.clock {
            Some(clock) => Arc::from(clock),
            None => Arc::new(SystemClock),
        };
        let rng: Arc<dyn Rng> = match self.rng {
            Some(rng) => Arc::from(rng),
            None => Arc::new(DefaultRng),
        };
        let scheduler = Scheduler::new(nodes, config.scheduler.clone())?;
        let key_id = config.auth.key_id.clone();
        Ok(SpiderProxy {
            inner: Arc::new(ClientInner {
                config,
                policy_defaults,
                policies,
                policy_version,
                key_id,
                secret,
                scheduler: Mutex::new(scheduler),
                transport,
                clock,
                rng,
                counters: Mutex::new(Counters::default()),
                closed: AtomicBool::new(false),
            }),
        })
    }
}

/// Async SpiderProxy SDK client. Safe to clone and share across tasks.
#[derive(Clone)]
pub struct SpiderProxy {
    inner: Arc<ClientInner>,
}

impl std::fmt::Debug for SpiderProxy {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        // Never expose the secret or auth headers in debug output.
        f.debug_struct("SpiderProxy")
            .field("key_id", &self.inner.key_id)
            .field("nodes", &self.nodes().len())
            .field("closed", &self.inner.closed.load(Ordering::SeqCst))
            .finish()
    }
}

impl SpiderProxy {
    pub fn builder() -> SpiderProxyBuilder {
        SpiderProxyBuilder::new()
    }

    /// Convenience constructor from a main config file.
    pub fn from_file(path: impl AsRef<Path>) -> Result<SpiderProxy, ProxyError> {
        SpiderProxy::builder()
            .config_file(path.as_ref().to_path_buf())
            .build()
    }

    async fn request_with_counters(
        &self,
        method: Method,
        url: &str,
        options: ProxyRequestOptions,
    ) -> Result<ProxyResponse, ProxyError> {
        if self.inner.closed.load(Ordering::SeqCst) {
            return Err(ProxyError::config("client is closed"));
        }
        let result = self.inner.execute(method, url, options).await;
        let mut counters = lock(&self.inner.counters);
        counters.requests += 1;
        match &result {
            Ok(_) => counters.successes += 1,
            Err(_) => counters.failures += 1,
        }
        drop(counters);
        result
    }

    /// Execute an arbitrary supported HTTP method through the gateway.
    pub async fn request(
        &self,
        method: Method,
        url: &str,
        options: ProxyRequestOptions,
    ) -> Result<ProxyResponse, ProxyError> {
        self.request_with_counters(method, url, options).await
    }

    /// Execute a GET request with default options.
    pub async fn get(&self, url: &str) -> Result<ProxyResponse, ProxyError> {
        self.request_with_counters(Method::GET, url, ProxyRequestOptions::default())
            .await
    }

    /// Execute a POST request, optionally with a raw request body.
    pub async fn post(
        &self,
        url: &str,
        body: Option<Vec<u8>>,
    ) -> Result<ProxyResponse, ProxyError> {
        let mut options = ProxyRequestOptions::default();
        options.body = body;
        self.request_with_counters(Method::POST, url, options).await
    }

    /// Configured nodes.
    pub fn nodes(&self) -> Vec<ProxyNode> {
        lock(&self.inner.scheduler).nodes()
    }

    /// Current per-node health metrics.
    pub fn health(&self) -> Vec<NodeHealth> {
        lock(&self.inner.scheduler).health()
    }

    /// Aggregate request/retry statistics and current node metrics.
    pub fn stats(&self) -> ProxyStats {
        let counters = *lock(&self.inner.counters);
        let metrics = lock(&self.inner.scheduler).health();
        ProxyStats {
            requests: counters.requests,
            successes: counters.successes,
            failures: counters.failures,
            retries: counters.retries,
            attempts: counters.attempts,
            metrics,
        }
    }

    /// Explicitly close the client. Subsequent requests fail with ConfigError.
    pub async fn close(&self) {
        self.inner.closed.store(true, Ordering::SeqCst);
    }
}

/// Look up the shared error metadata for a gateway error code (re-exported
/// convenience for callers inspecting retryability).
pub fn is_retryable_error_code(code: &str) -> bool {
    error_info(code)
        .map(|info| info.retryable && info.can_retry)
        .unwrap_or(false)
}
