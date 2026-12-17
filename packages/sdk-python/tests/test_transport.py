from __future__ import annotations

import httpx
import pytest
from spider_proxy import (
    HttpxAsyncTransport,
    HttpxTransport,
    TransportRequest,
    TransportResponse,
)


def _request():
    return TransportRequest(
        method="POST",
        url="https://node.test/v1/proxy",
        headers={"Content-Type": "application/json"},
        content=b"{}",
        timeout_s=5.0,
        node_id="n1",
    )


def test_transport_response_header_helpers():
    response = TransportResponse(
        status_code=200,
        headers={"Set-Cookie": ["a=1", "b=2"], "Content-Type": "text/plain"},
        content=b"ok",
    )
    assert response.header("set-cookie") == "a=1"
    assert response.header_values("SET-COOKIE") == ["a=1", "b=2"]
    assert response.header("missing") is None


def test_httpx_transport_send_and_close():
    captured = {}

    def handler(request: httpx.Request) -> httpx.Response:
        captured["url"] = str(request.url)
        captured["headers"] = dict(request.headers)
        captured["body"] = request.content
        return httpx.Response(
            200,
            headers=[
                ("content-type", "text/plain"),
                ("set-cookie", "a=1"),
                ("set-cookie", "b=2"),
            ],
            content=b"hello",
        )

    mock = httpx.MockTransport(handler)
    client = httpx.Client(transport=mock)
    transport = HttpxTransport(client=client)
    response = transport.send(_request())
    assert response.status_code == 200
    assert response.content == b"hello"
    assert response.header_values("set-cookie") == ["a=1", "b=2"]
    assert captured["url"] == "https://node.test/v1/proxy"
    assert captured["body"] == b"{}"
    transport.close()
    assert transport.closed is True
    client.close()


@pytest.mark.asyncio
async def test_httpx_async_transport_send_and_aclose():
    async def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(201, headers={"x-test": "yes"}, content=b"async")

    mock = httpx.MockTransport(handler)
    client = httpx.AsyncClient(transport=mock)
    transport = HttpxAsyncTransport(client=client)
    response = await transport.send(_request())
    assert response.status_code == 201
    assert response.content == b"async"
    assert response.header("x-test") == "yes"
    await transport.aclose()
    assert transport.closed is True
    await client.aclose()
