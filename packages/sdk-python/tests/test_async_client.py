from __future__ import annotations

import json

import pytest
from conftest import (
    DEFAULT_NODES,
    AsyncFakeTransport,
    make_response,
)
from spider_proxy import (
    AsyncSpiderProxy,
    SecurityError,
    verify_signature,
)

BASE_CLOCK = 1_700_000_000_000


def _config(**sections):
    config = {"version": 1, "auth": {"keyId": "test-key"}}
    config.update(sections)
    return config


@pytest.mark.asyncio
async def test_async_success_parity_and_signing(async_proxy_factory, proxy_factory):
    def sync_handler(request, index):
        return make_response(
            200,
            [
                ("Content-Type", "text/plain"),
                ("Set-Cookie", "x=1"),
                ("Set-Cookie", "y=2"),
                ("X-SP-Request-Id", "req-sync"),
                ("X-SP-Gateway-Version", "1.0.0"),
            ],
            b"hello",
        )

    async def async_handler(request, index):
        response = sync_handler(request, index)
        return response

    clock_sync = lambda: BASE_CLOCK
    clock_async = lambda: BASE_CLOCK
    sync_proxy, sync_fake = proxy_factory(
        sync_handler,
        clock=clock_sync,
        nonce_factory=lambda: "a" * 32,
    )
    async_proxy, async_fake = async_proxy_factory(
        async_handler,
        clock=clock_async,
        nonce_factory=lambda: "a" * 32,
    )
    sync_response = sync_proxy.get("https://target.test/", headers={"X-Test": "1"})
    async_response = await async_proxy.get(
        "https://target.test/", headers={"X-Test": "1"}
    )
    assert async_response.status_code == sync_response.status_code == 200
    assert async_response.text() == sync_response.text() == "hello"
    assert async_response.content == sync_response.content
    assert async_response.url == "https://target.test/"
    assert async_response.request_id == "req-sync"
    assert async_response.gateway_version == "1.0.0"
    assert async_response.node_id == "a"
    assert async_response.headers.get_list("set-cookie") == ["x=1", "y=2"]
    assert async_fake.requests[0].content == sync_fake.requests[0].content
    sent = async_fake.requests[0]
    assert sent.headers["X-SP-Timestamp"] == "1700000000"
    assert verify_signature(
        secret="test-secret",
        method="POST",
        path="/v1/proxy",
        timestamp="1700000000",
        nonce="a" * 32,
        body=sent.content,
        signature=sent.headers["X-SP-Signature"],
    )
    await async_proxy.aclose()
    assert async_fake.closed is True


@pytest.mark.asyncio
async def test_async_retry_across_nodes(async_proxy_factory):
    def handler(request, index):
        if index == 0:
            raise ConnectionError("down")
        return make_response(200, [], b"ok")

    proxy, fake = async_proxy_factory(
        handler,
        config=_config(retry={"backoffBaseMs": 0, "backoffMaxMs": 0, "jitter": False}),
        nodes=DEFAULT_NODES,
    )
    response = await proxy.get("https://target.test/")
    assert response.status_code == 200
    assert [request.node_id for request in fake.requests] == ["a", "b"]
    health = {item.node_id: item for item in proxy.health()}
    assert health["a"].failures == 1
    assert health["b"].successes == 1
    stats = proxy.stats()
    assert stats.attempts == 2
    assert stats.retries == 1
    assert stats.successes == 1
    await proxy.aclose()
    assert fake.closed is True


@pytest.mark.asyncio
async def test_async_error_mapping_and_no_retry(async_proxy_factory):
    envelope = {
        "error": {
            "code": "SSRF_BLOCKED",
            "message": "blocked",
            "requestId": "req-ssrf",
            "retryable": False,
        }
    }

    def handler(request, index):
        return make_response(
            403,
            [("X-SP-Error-Code", "SSRF_BLOCKED"), ("Content-Type", "application/json")],
            json.dumps(envelope).encode(),
        )

    proxy, fake = async_proxy_factory(handler)
    with pytest.raises(SecurityError) as exc_info:
        await proxy.get("https://target.test/")
    exc = exc_info.value
    assert exc.code == "SSRF_BLOCKED"
    assert exc.request_id == "req-ssrf"
    assert exc.http_status == 403
    assert len(fake.requests) == 1
    assert all(item.requests == 0 for item in proxy.health())
    await proxy.aclose()


@pytest.mark.asyncio
async def test_async_context_manager_and_target_503_post(async_proxy_factory):
    async def handler(request, index):
        if index == 0 and request.node_id == "a":
            return make_response(503, [], b"busy")
        return make_response(200, [], b"ok")

    fake = AsyncFakeTransport(handler)
    async with AsyncSpiderProxy(
        config=_config(retry={"backoffBaseMs": 0, "jitter": False}),
        nodes=DEFAULT_NODES,
        secret="test-secret",
        transport=fake,
        key_id="test-key",
        sleep=lambda seconds: None,
    ) as proxy:
        response = await proxy.post("https://target.test/", data=b"x")
        assert response.status_code == 503
        assert len(fake.requests) == 1
        response = await proxy.get("https://target.test/")
        assert response.status_code == 200
    assert fake.closed is True
