//! Transport abstraction and the default reqwest-based transport.

use std::future::Future;
use std::pin::Pin;
use std::sync::OnceLock;
use std::time::Duration;

use reqwest::header::{HeaderName, HeaderValue};

/// One HTTP request from the SDK to a gateway endpoint.
#[derive(Debug, Clone)]
pub struct TransportRequest {
    pub url: String,
    pub method: String,
    pub headers: Vec<(String, String)>,
    pub body: Vec<u8>,
    /// Remaining total request deadline in milliseconds.
    pub timeout_ms: u64,
}

/// Buffered HTTP response returned by a gateway endpoint.
#[derive(Debug, Clone)]
pub struct TransportResponse {
    pub status: u16,
    pub headers: Vec<(String, String)>,
    pub body: Vec<u8>,
}

/// Transport-level failure (no HTTP response received).
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct TransportError {
    pub message: String,
    pub timeout: bool,
}

impl TransportError {
    pub fn new(message: impl Into<String>) -> Self {
        TransportError {
            message: message.into(),
            timeout: false,
        }
    }

    pub fn timeout(message: impl Into<String>) -> Self {
        TransportError {
            message: message.into(),
            timeout: true,
        }
    }
}

/// Object-safe async transport interface.
pub trait Transport: Send + Sync {
    fn send(
        &self,
        request: TransportRequest,
    ) -> Pin<Box<dyn Future<Output = Result<TransportResponse, TransportError>> + Send + '_>>;
}

/// Default transport using reqwest with rustls TLS.
///
/// The reqwest client is created lazily on the first call inside the Tokio
/// runtime, so constructing the SDK does not require an active runtime.
#[derive(Debug, Default)]
pub struct ReqwestTransport {
    client: OnceLock<reqwest::Client>,
}

impl ReqwestTransport {
    pub fn new() -> Self {
        ReqwestTransport {
            client: OnceLock::new(),
        }
    }

    fn client(&self) -> Result<reqwest::Client, TransportError> {
        if let Some(client) = self.client.get() {
            return Ok(client.clone());
        }
        let client = reqwest::Client::builder()
            .no_proxy()
            .build()
            .map_err(|err| TransportError::new(format!("failed to build HTTP client: {err}")))?;
        let _ = self.client.set(client);
        self.client
            .get()
            .cloned()
            .ok_or_else(|| TransportError::new("failed to initialize HTTP client"))
    }
}

impl Transport for ReqwestTransport {
    fn send(
        &self,
        request: TransportRequest,
    ) -> Pin<Box<dyn Future<Output = Result<TransportResponse, TransportError>> + Send + '_>> {
        Box::pin(async move {
            let client = self.client()?;
            let method = reqwest::Method::from_bytes(request.method.as_bytes())
                .map_err(|err| TransportError::new(format!("invalid gateway method: {err}")))?;
            let mut builder = client
                .request(method, &request.url)
                .timeout(Duration::from_millis(request.timeout_ms.max(1)));
            for (name, value) in &request.headers {
                let header_name = HeaderName::from_bytes(name.as_bytes())
                    .map_err(|err| TransportError::new(format!("invalid header name: {err}")))?;
                let header_value = HeaderValue::from_str(value)
                    .map_err(|err| TransportError::new(format!("invalid header value: {err}")))?;
                builder = builder.header(header_name, header_value);
            }
            builder = builder.body(request.body);
            let response = builder.send().await.map_err(|err| TransportError {
                message: err.to_string(),
                timeout: err.is_timeout(),
            })?;
            let status = response.status().as_u16();
            let headers = response
                .headers()
                .iter()
                .map(|(name, value)| {
                    (
                        name.as_str().to_string(),
                        String::from_utf8_lossy(value.as_bytes()).into_owned(),
                    )
                })
                .collect();
            let body = response
                .bytes()
                .await
                .map_err(|err| TransportError {
                    message: err.to_string(),
                    timeout: err.is_timeout(),
                })?
                .to_vec();
            Ok(TransportResponse {
                status,
                headers,
                body,
            })
        })
    }
}
