"""Protocol V1 error codes and Python exception hierarchy.

The canonical error table lives in `packages/protocol/test-vectors/errors.json`.
This module mirrors it so an installed SDK can map gateway errors without the
repository checkout. Contract tests verify the table against the shared vector.
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Any


@dataclass(frozen=True)
class ErrorInfo:
    code: str
    http_status: int
    retryable: bool
    can_retry: bool
    can_switch_node: bool
    exception: str


ERROR_TABLE: dict[str, ErrorInfo] = {
    "AUTH_FAILED": ErrorInfo("AUTH_FAILED", 401, False, False, False, "AuthenticationError"),
    "AUTH_TIMESTAMP_EXPIRED": ErrorInfo("AUTH_TIMESTAMP_EXPIRED", 401, False, False, False, "AuthenticationError"),
    "INVALID_REQUEST": ErrorInfo("INVALID_REQUEST", 400, False, False, False, "InvalidRequestError"),
    "INVALID_URL": ErrorInfo("INVALID_URL", 400, False, False, False, "InvalidRequestError"),
    "SSRF_BLOCKED": ErrorInfo("SSRF_BLOCKED", 403, False, False, False, "SecurityError"),
    "UNSUPPORTED_METHOD": ErrorInfo("UNSUPPORTED_METHOD", 405, False, False, False, "InvalidRequestError"),
    "REQUEST_TOO_LARGE": ErrorInfo("REQUEST_TOO_LARGE", 413, False, False, False, "PayloadTooLargeError"),
    "RESPONSE_TOO_LARGE": ErrorInfo("RESPONSE_TOO_LARGE", 502, False, False, False, "PayloadTooLargeError"),
    "TARGET_DNS_FAILED": ErrorInfo("TARGET_DNS_FAILED", 502, True, True, True, "UpstreamError"),
    "TARGET_CONNECT_FAILED": ErrorInfo("TARGET_CONNECT_FAILED", 502, True, True, True, "UpstreamError"),
    "TARGET_TLS_FAILED": ErrorInfo("TARGET_TLS_FAILED", 502, False, False, True, "UpstreamError"),
    "TARGET_TIMEOUT": ErrorInfo("TARGET_TIMEOUT", 504, True, True, True, "UpstreamError"),
    "TARGET_REDIRECT_BLOCKED": ErrorInfo("TARGET_REDIRECT_BLOCKED", 502, False, False, False, "SecurityError"),
    "TARGET_RESPONSE_ERROR": ErrorInfo("TARGET_RESPONSE_ERROR", 502, True, True, True, "UpstreamError"),
    "RATE_LIMITED": ErrorInfo("RATE_LIMITED", 429, True, True, True, "RateLimitedError"),
    "GATEWAY_INTERNAL_ERROR": ErrorInfo("GATEWAY_INTERNAL_ERROR", 500, True, True, True, "GatewayError"),
    "LEGACY_DISABLED": ErrorInfo("LEGACY_DISABLED", 410, False, False, False, "InvalidRequestError"),
}

# Codes whose failures must not change node health.
HEALTH_NEUTRAL_CODES = frozenset(
    {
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
    }
)


def error_info(code: str) -> ErrorInfo | None:
    return ERROR_TABLE.get(code)


class SpiderProxyError(Exception):
    """Base exception for all SDK errors."""

    default_code = "GATEWAY_INTERNAL_ERROR"

    def __init__(
        self,
        message: str | None = None,
        *,
        code: str | None = None,
        request_id: str | None = None,
        retryable: bool | None = None,
        http_status: int | None = None,
        node_id: str | None = None,
    ) -> None:
        self.code = code or self.default_code
        info = ERROR_TABLE.get(self.code)
        self.message = message if message is not None else self.code
        self.request_id = request_id
        if retryable is None:
            self.retryable = info.retryable if info is not None else False
        else:
            self.retryable = bool(retryable)
        if http_status is None:
            self.http_status = info.http_status if info is not None else None
        else:
            self.http_status = int(http_status)
        self.node_id = node_id
        super().__init__(self._format())

    @property
    def can_retry(self) -> bool:
        info = ERROR_TABLE.get(self.code)
        return info.can_retry if info is not None else False

    @property
    def can_switch_node(self) -> bool:
        info = ERROR_TABLE.get(self.code)
        return info.can_switch_node if info is not None else False

    def _format(self) -> str:
        text = f"{self.code}: {self.message}"
        if self.request_id:
            text += f" (requestId={self.request_id})"
        return text

    def __str__(self) -> str:
        return self._format()

    def to_dict(self) -> dict[str, Any]:
        return {
            "code": self.code,
            "message": self.message,
            "requestId": self.request_id,
            "retryable": self.retryable,
            "httpStatus": self.http_status,
        }


class AuthenticationError(SpiderProxyError):
    default_code = "AUTH_FAILED"


class InvalidRequestError(SpiderProxyError):
    default_code = "INVALID_REQUEST"


class SecurityError(SpiderProxyError):
    default_code = "SSRF_BLOCKED"


class PayloadTooLargeError(SpiderProxyError):
    default_code = "REQUEST_TOO_LARGE"


class UpstreamError(SpiderProxyError):
    default_code = "TARGET_CONNECT_FAILED"


class RateLimitedError(SpiderProxyError):
    default_code = "RATE_LIMITED"


class GatewayError(SpiderProxyError):
    default_code = "GATEWAY_INTERNAL_ERROR"


class ConfigError(SpiderProxyError):
    """Invalid or incomplete SDK configuration."""

    default_code = "CONFIG_ERROR"


class NoHealthyNodesError(SpiderProxyError):
    """No eligible gateway node is available (never bypasses the proxy)."""

    default_code = "NO_HEALTHY_NODES"


_EXCEPTION_CLASSES: dict[str, type[SpiderProxyError]] = {
    "AuthenticationError": AuthenticationError,
    "InvalidRequestError": InvalidRequestError,
    "SecurityError": SecurityError,
    "PayloadTooLargeError": PayloadTooLargeError,
    "UpstreamError": UpstreamError,
    "RateLimitedError": RateLimitedError,
    "GatewayError": GatewayError,
}


def exception_class_for_code(code: str) -> type[SpiderProxyError]:
    info = ERROR_TABLE.get(code)
    if info is None:
        return GatewayError
    return _EXCEPTION_CLASSES.get(info.exception, GatewayError)


def exception_for_code(
    code: str,
    message: str | None = None,
    *,
    request_id: str | None = None,
    retryable: bool | None = None,
    http_status: int | None = None,
    node_id: str | None = None,
) -> SpiderProxyError:
    cls = exception_class_for_code(code)
    return cls(
        message,
        code=code,
        request_id=request_id,
        retryable=retryable,
        http_status=http_status,
        node_id=node_id,
    )
