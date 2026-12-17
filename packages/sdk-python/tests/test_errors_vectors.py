from __future__ import annotations

import json

import pytest
from conftest import VECTORS_DIR
from spider_proxy.exceptions import (
    ERROR_TABLE,
    AuthenticationError,
    GatewayError,
    InvalidRequestError,
    PayloadTooLargeError,
    RateLimitedError,
    SecurityError,
    SpiderProxyError,
    UpstreamError,
    exception_class_for_code,
    exception_for_code,
)


def test_error_vectors_match_exception_mapping():
    data = json.loads((VECTORS_DIR / "errors.json").read_text(encoding="utf-8"))
    assert {entry["code"] for entry in data["errors"]} == set(ERROR_TABLE.keys())
    for entry in data["errors"]:
        info = ERROR_TABLE[entry["code"]]
        assert info.http_status == entry["httpStatus"]
        assert info.retryable is entry["retryable"]
        assert info.can_retry is entry["canRetry"]
        assert info.can_switch_node is entry["canSwitchNode"]
        assert info.exception == entry["exception"]
        cls = exception_class_for_code(entry["code"])
        assert cls.__name__ == entry["exception"]
        exc = exception_for_code(
            entry["code"], "boom", request_id="req-1", http_status=entry["httpStatus"]
        )
        assert isinstance(exc, cls)
        assert isinstance(exc, SpiderProxyError)
        assert exc.code == entry["code"]
        assert exc.message == "boom"
        assert exc.request_id == "req-1"
        assert exc.retryable is entry["retryable"]
        assert exc.http_status == entry["httpStatus"]
        assert exc.can_retry is entry["canRetry"]
        assert exc.can_switch_node is entry["canSwitchNode"]


def test_exception_class_hierarchy():
    for cls in (
        AuthenticationError,
        InvalidRequestError,
        SecurityError,
        PayloadTooLargeError,
        UpstreamError,
        RateLimitedError,
        GatewayError,
    ):
        assert issubclass(cls, SpiderProxyError)
    assert issubclass(SpiderProxyError, Exception)


def test_unknown_code_falls_back_to_gateway_error():
    exc = exception_for_code("SOMETHING_NEW", "unexpected")
    assert type(exc) is GatewayError
    assert exc.code == "SOMETHING_NEW"
    assert exc.retryable is False


@pytest.mark.parametrize(
    ("code", "expected_cls"),
    [
        ("AUTH_FAILED", AuthenticationError),
        ("AUTH_TIMESTAMP_EXPIRED", AuthenticationError),
        ("INVALID_URL", InvalidRequestError),
        ("SSRF_BLOCKED", SecurityError),
        ("RESPONSE_TOO_LARGE", PayloadTooLargeError),
        ("TARGET_TIMEOUT", UpstreamError),
        ("RATE_LIMITED", RateLimitedError),
        ("GATEWAY_INTERNAL_ERROR", GatewayError),
    ],
)
def test_specific_mappings(code, expected_cls):
    assert exception_class_for_code(code) is expected_cls
