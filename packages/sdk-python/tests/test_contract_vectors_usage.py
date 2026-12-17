from __future__ import annotations

from spider_proxy import Headers, ProxyResponse


def test_response_contract_basics():
    headers = Headers(
        [
            ("Content-Type", "application/json; charset=utf-8"),
            ("Set-Cookie", "a=1; Path=/"),
            ("Set-Cookie", "b=2; Path=/"),
            ("X-SP-Request-Id", "req-1"),
            ("X-SP-Gateway-Version", "1.0.0"),
        ]
    )
    body = b'{"hello":"world"}'
    response = ProxyResponse(
        status_code=200,
        headers=headers,
        content=body,
        url="https://target.test/",
        request_id="req-1",
        gateway_version="1.0.0",
        node_id="node-a",
        elapsed_ms=42,
    )
    assert response.status_code == 200
    assert response.status == 200
    assert response.ok is True
    assert response.content == body
    assert response.body == body
    assert response.text() == '{"hello":"world"}'
    assert response.json() == {"hello": "world"}
    assert response.url == "https://target.test/"
    assert response.request_id == "req-1"
    assert response.gateway_version == "1.0.0"
    assert response.node_id == "node-a"
    assert response.elapsed_ms == 42
    assert response.headers.get_list("set-cookie") == [
        "a=1; Path=/",
        "b=2; Path=/",
    ]
    assert response.headers["Content-Type"] == "application/json; charset=utf-8"
    assert response.headers.get("missing") is None
