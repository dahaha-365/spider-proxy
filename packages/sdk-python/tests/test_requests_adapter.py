from __future__ import annotations

import base64

import pytest
from conftest import decode_payload, make_response

requests = pytest.importorskip("requests")

from spider_proxy import SecurityError
from spider_proxy.requests_adapter import RequestsAdapter, send_via_proxy


def _handler(request, index):
    if index == 2:
        return make_response(
            403,
            [("X-SP-Error-Code", "SSRF_BLOCKED")],
            b'{"error":{"code":"SSRF_BLOCKED","message":"blocked","requestId":"r","retryable":false}}',
        )
    return make_response(
        200,
        [
            ("Content-Type", "text/plain; charset=utf-8"),
            ("Set-Cookie", "a=1"),
            ("Set-Cookie", "b=2"),
            ("X-SP-Request-Id", "req-123"),
            ("X-SP-Gateway-Version", "1.0.0"),
        ],
        b"hello",
    )


def test_requests_adapter_preserves_response_and_uses_proxy(proxy_factory):
    proxy, fake = proxy_factory(_handler)
    adapter = RequestsAdapter(proxy)
    response = adapter.get(
        "https://target.test/search",
        headers={"X-Test": "1"},
        params={"q": "a b"},
        timeout=15,
    )
    assert isinstance(response, requests.Response)
    assert response.status_code == 200
    assert response.content == b"hello"
    assert response.text == "hello"
    assert response.url == "https://target.test/search?q=a+b"
    assert response.headers["content-type"] == "text/plain; charset=utf-8"
    assert response.headers["set-cookie"] == "a=1, b=2"
    assert response.raw.headers.getlist("set-cookie") == ["a=1", "b=2"]
    assert response.sp_proxy_response.headers.get_list("set-cookie") == ["a=1", "b=2"]
    assert response.sp_request_id == "req-123"
    assert response.sp_gateway_version == "1.0.0"
    assert response.sp_node_id == "a"
    payload = decode_payload(fake.requests[0])
    assert payload["options"]["timeoutMs"] == 15000
    assert payload["headers"]["x-test"] == "1"
    assert payload["url"] == "https://target.test/search?q=a+b"


def test_requests_adapter_json_form_cookies_and_timeout_tuple(proxy_factory):
    proxy, fake = proxy_factory(_handler)
    adapter = RequestsAdapter(proxy)
    adapter.post("https://target.test/", json={"a": 1}, timeout=(1, 2))
    payload = decode_payload(fake.requests[0])
    assert payload["headers"]["content-type"] == "application/json"
    assert base64.b64decode(payload["body"]["data"]) == b'{"a":1}'
    assert payload["options"]["timeoutMs"] == 2000

    adapter.post("https://target.test/", data={"a": "1", "b": "2"}, cookies={"sid": "abc"})
    payload = decode_payload(fake.requests[1])
    assert payload["headers"]["content-type"] == "application/x-www-form-urlencoded"
    assert payload["headers"]["cookie"] == "sid=abc"
    assert base64.b64decode(payload["body"]["data"]) == b"a=1&b=2"


def test_requests_adapter_errors_propagate_without_bypass(proxy_factory):
    proxy, fake = proxy_factory(_handler)
    adapter = RequestsAdapter(proxy)
    adapter.get("https://target.test/")
    adapter.get("https://target.test/")
    with pytest.raises(SecurityError) as exc_info:
        adapter.get("https://target.test/")
    assert exc_info.value.code == "SSRF_BLOCKED"
    assert len(fake.requests) == 3

    response = send_via_proxy(proxy, "GET", "https://target.test/")
    assert isinstance(response, requests.Response)
    assert response.status_code == 200
