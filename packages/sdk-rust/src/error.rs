//! Gateway error table (derived from the shared Protocol V1 test vectors)
//! and the SDK error type.

use std::collections::HashMap;
use std::fmt;
use std::sync::OnceLock;

use serde::Deserialize;

const ERRORS_JSON: &str = include_str!("../../../packages/protocol/test-vectors/errors.json");

/// Metadata for a Protocol V1 gateway error code from `errors.json`.
#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ErrorInfo {
    pub code: String,
    pub http_status: u16,
    pub retryable: bool,
    pub can_retry: bool,
    pub can_switch_node: bool,
    pub exception: String,
}

#[derive(Debug, Deserialize)]
struct ErrorsFile {
    errors: Vec<ErrorInfo>,
}

fn table() -> &'static HashMap<String, ErrorInfo> {
    static TABLE: OnceLock<HashMap<String, ErrorInfo>> = OnceLock::new();
    TABLE.get_or_init(|| {
        let parsed: ErrorsFile =
            serde_json::from_str(ERRORS_JSON).expect("embedded errors.json must be valid");
        parsed
            .errors
            .into_iter()
            .map(|entry| (entry.code.clone(), entry))
            .collect()
    })
}

/// Look up the shared error metadata for a gateway error code.
pub fn error_info(code: &str) -> Option<&'static ErrorInfo> {
    table().get(code)
}

/// Structured error payload carried by the gateway-mapped error variants.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ErrorDetails {
    pub code: String,
    pub message: String,
    pub request_id: Option<String>,
    pub retryable: bool,
    pub http_status: Option<u16>,
}

impl fmt::Display for ErrorDetails {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "{}: {}", self.code, self.message)?;
        if let Some(request_id) = &self.request_id {
            if !request_id.is_empty() {
                write!(f, " (requestId={request_id})")?;
            }
        }
        Ok(())
    }
}

/// Errors returned by the Rust SDK.
///
/// Gateway/remote errors are mapped to the variants named by the
/// `exception` field of `packages/protocol/test-vectors/errors.json`.
/// Local failures use `NoHealthyNodesError` and `ConfigError`.
#[derive(Debug, Clone, PartialEq, Eq, thiserror::Error)]
pub enum ProxyError {
    #[error("{0}")]
    AuthenticationError(ErrorDetails),
    #[error("{0}")]
    InvalidRequestError(ErrorDetails),
    #[error("{0}")]
    SecurityError(ErrorDetails),
    #[error("{0}")]
    PayloadTooLargeError(ErrorDetails),
    #[error("{0}")]
    UpstreamError(ErrorDetails),
    #[error("{0}")]
    RateLimitedError(ErrorDetails),
    #[error("{0}")]
    GatewayError(ErrorDetails),
    #[error("no healthy nodes available: {message}")]
    NoHealthyNodesError { message: String },
    #[error("configuration error: {message}")]
    ConfigError { message: String },
}

impl ProxyError {
    /// Build a gateway-mapped error from a Protocol V1 error code using the
    /// shared `errors.json` table.
    pub fn from_code(code: &str, message: impl Into<String>, request_id: Option<String>) -> Self {
        let message = message.into();
        match error_info(code) {
            Some(info) => {
                let details = ErrorDetails {
                    code: info.code.clone(),
                    message,
                    request_id,
                    retryable: info.retryable,
                    http_status: Some(info.http_status),
                };
                match info.exception.as_str() {
                    "AuthenticationError" => ProxyError::AuthenticationError(details),
                    "InvalidRequestError" => ProxyError::InvalidRequestError(details),
                    "SecurityError" => ProxyError::SecurityError(details),
                    "PayloadTooLargeError" => ProxyError::PayloadTooLargeError(details),
                    "UpstreamError" => ProxyError::UpstreamError(details),
                    "RateLimitedError" => ProxyError::RateLimitedError(details),
                    "GatewayError" => ProxyError::GatewayError(details),
                    _ => ProxyError::GatewayError(details),
                }
            }
            None => ProxyError::GatewayError(ErrorDetails {
                code: code.to_string(),
                message,
                request_id,
                retryable: false,
                http_status: None,
            }),
        }
    }

    pub(crate) fn from_gateway_response(
        code: &str,
        message: Option<String>,
        request_id: Option<String>,
        retryable_hint: Option<bool>,
        http_status: u16,
    ) -> Self {
        match error_info(code) {
            Some(info) => {
                let status = if (100..=599).contains(&http_status) {
                    http_status
                } else {
                    info.http_status
                };
                let details = ErrorDetails {
                    code: info.code.clone(),
                    message: message.unwrap_or_else(|| info.code.clone()),
                    request_id,
                    retryable: info.retryable,
                    http_status: Some(status),
                };
                match info.exception.as_str() {
                    "AuthenticationError" => ProxyError::AuthenticationError(details),
                    "InvalidRequestError" => ProxyError::InvalidRequestError(details),
                    "SecurityError" => ProxyError::SecurityError(details),
                    "PayloadTooLargeError" => ProxyError::PayloadTooLargeError(details),
                    "UpstreamError" => ProxyError::UpstreamError(details),
                    "RateLimitedError" => ProxyError::RateLimitedError(details),
                    "GatewayError" => ProxyError::GatewayError(details),
                    _ => ProxyError::GatewayError(details),
                }
            }
            None => ProxyError::GatewayError(ErrorDetails {
                code: code.to_string(),
                message: message.unwrap_or_else(|| code.to_string()),
                request_id,
                retryable: retryable_hint.unwrap_or(false),
                http_status: if (100..=599).contains(&http_status) {
                    Some(http_status)
                } else {
                    None
                },
            }),
        }
    }

    /// Protocol error code, or a local code for local variants.
    pub fn code(&self) -> &str {
        match self {
            ProxyError::AuthenticationError(d)
            | ProxyError::InvalidRequestError(d)
            | ProxyError::SecurityError(d)
            | ProxyError::PayloadTooLargeError(d)
            | ProxyError::UpstreamError(d)
            | ProxyError::RateLimitedError(d)
            | ProxyError::GatewayError(d) => &d.code,
            ProxyError::NoHealthyNodesError { .. } => "NO_HEALTHY_NODES",
            ProxyError::ConfigError { .. } => "CONFIG_ERROR",
        }
    }

    /// Whether this error is retryable according to the shared error table.
    /// Local errors are never retryable.
    pub fn retryable(&self) -> bool {
        match self {
            ProxyError::AuthenticationError(d)
            | ProxyError::InvalidRequestError(d)
            | ProxyError::SecurityError(d)
            | ProxyError::PayloadTooLargeError(d)
            | ProxyError::UpstreamError(d)
            | ProxyError::RateLimitedError(d)
            | ProxyError::GatewayError(d) => d.retryable,
            ProxyError::NoHealthyNodesError { .. } | ProxyError::ConfigError { .. } => false,
        }
    }

    /// Gateway request id when known.
    pub fn request_id(&self) -> Option<&str> {
        match self {
            ProxyError::AuthenticationError(d)
            | ProxyError::InvalidRequestError(d)
            | ProxyError::SecurityError(d)
            | ProxyError::PayloadTooLargeError(d)
            | ProxyError::UpstreamError(d)
            | ProxyError::RateLimitedError(d)
            | ProxyError::GatewayError(d) => d.request_id.as_deref(),
            ProxyError::NoHealthyNodesError { .. } | ProxyError::ConfigError { .. } => None,
        }
    }

    /// HTTP status associated with the error when known.
    pub fn http_status(&self) -> Option<u16> {
        match self {
            ProxyError::AuthenticationError(d)
            | ProxyError::InvalidRequestError(d)
            | ProxyError::SecurityError(d)
            | ProxyError::PayloadTooLargeError(d)
            | ProxyError::UpstreamError(d)
            | ProxyError::RateLimitedError(d)
            | ProxyError::GatewayError(d) => d.http_status,
            ProxyError::NoHealthyNodesError { .. } | ProxyError::ConfigError { .. } => None,
        }
    }

    /// Human readable error message.
    pub fn message(&self) -> &str {
        match self {
            ProxyError::AuthenticationError(d)
            | ProxyError::InvalidRequestError(d)
            | ProxyError::SecurityError(d)
            | ProxyError::PayloadTooLargeError(d)
            | ProxyError::UpstreamError(d)
            | ProxyError::RateLimitedError(d)
            | ProxyError::GatewayError(d) => &d.message,
            ProxyError::NoHealthyNodesError { message } | ProxyError::ConfigError { message } => {
                message
            }
        }
    }

    /// Name matching the `exception` field in `errors.json`, or the local
    /// variant name for local errors.
    pub fn exception_name(&self) -> &'static str {
        match self {
            ProxyError::AuthenticationError(_) => "AuthenticationError",
            ProxyError::InvalidRequestError(_) => "InvalidRequestError",
            ProxyError::SecurityError(_) => "SecurityError",
            ProxyError::PayloadTooLargeError(_) => "PayloadTooLargeError",
            ProxyError::UpstreamError(_) => "UpstreamError",
            ProxyError::RateLimitedError(_) => "RateLimitedError",
            ProxyError::GatewayError(_) => "GatewayError",
            ProxyError::NoHealthyNodesError { .. } => "NoHealthyNodesError",
            ProxyError::ConfigError { .. } => "ConfigError",
        }
    }

    pub(crate) fn config(message: impl Into<String>) -> Self {
        ProxyError::ConfigError {
            message: message.into(),
        }
    }
}
