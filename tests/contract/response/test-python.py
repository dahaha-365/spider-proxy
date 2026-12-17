"""Contract test: ProxyResponse wrapper semantics (Python SDK)."""

from __future__ import annotations

from spider_proxy import Headers, ProxyResponse
from spider_proxy.core import build_proxy_response
from spider_proxy.transport import TransportResponse


def test_proxy_response_text_json_binary_and_headers():
    headers = Headers(
        [
            ("Content-Type", "application/json; charset=utf-8"),
            ("Set-Cookie", "a=1; Path=/"),
            ("Set-Cookie", "b=2; Path=/"),
            ("X-SP-Request-Id", "req-123"),
            ("X-SP-Gateway-Version", "1.0.0"),
        ]
    )
    response = ProxyResponse(
        status_code=200,
        headers=headers,
        content=b'{"ok":true}',
        url="https://target.test/",
        request_id="req-123",
        gateway_version="1.0.0",
        node_id="node-a",
        elapsed_ms=12,
    )
    assert response.status == 200
    assert response.status_code == 200
    assert response.ok is True
    assert response.content == b'{"ok":true}'
    assert response.body == b'{"ok":true}'
    assert response.text() == '{"ok":true}'
    assert response.json() == {"ok": True}
    assert response.url == "https://target.test/"
    assert response.request_id == "req-123"
    assert response.gateway_version == "1.0.0"
    assert response.node_id == "node-a"
    assert response.elapsed_ms == 12
    assert response.headers.get_list("set-cookie") == ["a=1; Path=/", "b=2; Path=/"]
    assert response.headers.get_all("Set-Cookie") == ["a=1; Path=/", "b=2; Path=/"]
    assert response.headers["Content-Type"] == "application/json; charset=utf-8"
    assert response.headers.get("content-type") == "application/json; charset=utf-8"

    binary = ProxyResponse(
        status_code=503,
        headers=Headers([("Content-Type", "application/octet-stream")]),
        content=b"\x00\x01\xff",
        url="https://target.test/bin",
    )
    assert binary.ok is False
    assert binary.status_code == 503
    assert binary.content == b"\x00\x01\xff"
    assert binary.text(encoding="latin-1") == "\x00\x01\xff"


def test_parse_gateway_transport_response_preserves_metadata():
    transport_response = TransportResponse(
        status_code=201,
        headers=[
            ("content-type", "text/plain"),
            ("set-cookie", "a=1"),
            ("set-cookie", "b=2"),
            ("x-sp-request-id", "req-999"),
            ("x-sp-gateway-version", "1.0.0"),
        ],
        content=b"created",
    )
    response = build_proxy_response(
        transport_response,
        target_url="https://target.test/items",
        node_id="node-b",
        elapsed_ms=25,
    )
    assert response.status_code == 201
    assert response.text() == "created"
    assert response.url == "https://target.test/items"
    assert response.request_id == "req-999"
    assert response.gateway_version == "1.0.0"
    assert response.node_id == "node-b"
    assert response.elapsed_ms == 25
    assert response.headers.get_list("set-cookie") == ["a=1", "b=2"]
