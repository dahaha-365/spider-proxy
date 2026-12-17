//! Rust SDK for the Spider Proxy Protocol V1.
//!
//! The SDK performs local node scheduling, health tracking, domain policy
//! matching, retries, session affinity and SP-HMAC-SHA256 signing. It never
//! bypasses the gateway to reach target websites directly.

pub mod client;
pub mod config;
pub mod error;
pub mod health;
pub mod models;
pub mod policy;
pub mod retry;
pub mod scheduler;
pub mod signer;
pub mod transport;

#[cfg(feature = "blocking")]
pub mod blocking;

pub use client::{
    Clock, ProxyRequestOptions, ProxyResponse, ProxyStats, SpiderProxy, SpiderProxyBuilder,
    SystemClock, is_retryable_error_code,
};
pub use config::{
    AuthConfig, ClientConfig, ConcurrencyConfig, HealthConfig, LoggingConfig, MatchKind, Policy,
    PolicyDefaults, ResolvedConfig, RetryConfig, SchedulerConfig, SpiderProxyConfig, Strategy,
    load_config_file, load_config_from_str,
};
pub use error::{ErrorDetails, ErrorInfo, ProxyError, error_info};
pub use health::{NodeHealth, NodeHealthTracker, NodeState, calculate_score};
pub use models::{ProxyNode, SUPPORTED_METHODS, is_supported_method};
pub use policy::{hostname_from_url, match_policy, normalize_hostname};
pub use reqwest::Method;
pub use retry::{RetryOutcome, compute_backoff_ms, should_retry};
pub use scheduler::{
    Candidate, DefaultRng, Rng, Scheduler, SelectionOptions, Selector, affinity_bucket,
    filter_candidates,
};
pub use signer::{
    SignedRequest, auth_headers, canonical_request, compute_content_sha256, generate_nonce,
    sign_canonical, sign_request,
};
pub use transport::{
    ReqwestTransport, Transport, TransportError, TransportRequest, TransportResponse,
};
