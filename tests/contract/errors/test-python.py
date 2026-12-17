"""Contract test: error table and exception mapping against shared vectors."""

from __future__ import annotations

import json
import pathlib

from spider_proxy.exceptions import (
    ERROR_TABLE,
    SpiderProxyError,
    exception_class_for_code,
    exception_for_code,
)

ROOT = pathlib.Path(__file__).resolve().parents[3]
VECTORS = ROOT / "packages" / "protocol" / "test-vectors" / "errors.json"


def test_error_vectors():
    data = json.loads(VECTORS.read_text(encoding="utf-8"))
    assert data["version"] == 1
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
            entry["code"],
            "contract-message",
            request_id="contract-req",
            http_status=entry["httpStatus"],
        )
        assert isinstance(exc, SpiderProxyError)
        assert type(exc) is cls
        assert exc.code == entry["code"]
        assert exc.message == "contract-message"
        assert exc.request_id == "contract-req"
        assert exc.retryable is entry["retryable"]
        assert exc.http_status == entry["httpStatus"]
        assert exc.can_retry is entry["canRetry"]
        assert exc.can_switch_node is entry["canSwitchNode"]
