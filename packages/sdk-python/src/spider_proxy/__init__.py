"""Spider Proxy Protocol V1 Python SDK."""

from __future__ import annotations

from .async_client import AsyncSpiderProxy
from .client import SpiderProxy
from .config import Config, load_config
from .exceptions import (
    AuthenticationError,
    ConfigError,
    GatewayError,
    InvalidRequestError,
    NoHealthyNodesError,
    PayloadTooLargeError,
    RateLimitedError,
    SecurityError,
    SpiderProxyError,
    UpstreamError,
)
from .health import NodeHealth, SchedulerConfig
from .metrics import ProxyStats
from .models import Headers, ProxyNode, ProxyResponse
from .retry import RetryConfig, RetryOutcome, compute_backoff_ms, should_retry
from .signer import (
    build_auth_headers,
    canonical_request,
    content_sha256,
    generate_nonce,
    sign_canonical,
    sign_request,
    verify_signature,
)
from .transport import (
    HttpxAsyncTransport,
    HttpxTransport,
    TransportRequest,
    TransportResponse,
)

__version__ = "1.0.0"

__all__ = [
    "AsyncSpiderProxy",
    "AuthenticationError",
    "Config",
    "ConfigError",
    "GatewayError",
    "Headers",
    "HttpxAsyncTransport",
    "HttpxTransport",
    "InvalidRequestError",
    "NoHealthyNodesError",
    "NodeHealth",
    "PayloadTooLargeError",
    "ProxyNode",
    "ProxyResponse",
    "ProxyStats",
    "RateLimitedError",
    "RetryConfig",
    "RetryOutcome",
    "SchedulerConfig",
    "SecurityError",
    "SpiderProxy",
    "SpiderProxyError",
    "TransportRequest",
    "TransportResponse",
    "UpstreamError",
    "build_auth_headers",
    "canonical_request",
    "compute_backoff_ms",
    "content_sha256",
    "generate_nonce",
    "load_config",
    "should_retry",
    "sign_canonical",
    "sign_request",
    "verify_signature",
]
