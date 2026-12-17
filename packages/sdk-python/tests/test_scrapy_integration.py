from __future__ import annotations

import pytest

pytest.importorskip("scrapy")

import spider_proxy.scrapy.middleware as middleware_module
from conftest import decode_payload, make_response
from scrapy.http import Request, Response, TextResponse
from spider_proxy import GatewayError
from spider_proxy.scrapy.extension import SpiderProxyExtension
from spider_proxy.scrapy.middleware import SpiderProxyMiddleware
from spider_proxy.scrapy.settings import (
    DOWNLOADER_MIDDLEWARES,
    SPIDER_PROXY_CONFIG,
    SPIDER_PROXY_ENABLED,
    SPIDER_PROXY_STRICT,
)


def test_scrapy_settings_constants():
    assert DOWNLOADER_MIDDLEWARES == {
        "spider_proxy.scrapy.middleware.SpiderProxyMiddleware": 543
    }
    assert SPIDER_PROXY_ENABLED is True
    assert SPIDER_PROXY_STRICT is True
    assert SPIDER_PROXY_CONFIG == "./spider-proxy.yaml"


def test_middleware_fetch_builds_scrapy_response_with_original_url(proxy_factory):
    def handler(request, index):
        return make_response(
            200,
            [
                ("Content-Type", "text/html; charset=utf-8"),
                ("Set-Cookie", "a=1"),
                ("Set-Cookie", "b=2"),
                ("X-SP-Request-Id", "req-scrapy"),
                ("X-SP-Gateway-Version", "1.0.0"),
            ],
            b"<html>hi</html>",
        )

    proxy, fake = proxy_factory(handler)
    middleware = SpiderProxyMiddleware(proxy)
    request = Request(
        "https://target.test/page",
        headers={"X-Test": "1"},
        meta={},
    )
    response = middleware._fetch(request)
    assert isinstance(response, TextResponse)
    assert response.url == "https://target.test/page"
    assert response.status == 200
    assert response.body == b"<html>hi</html>"
    assert response.request is request
    assert request.meta["spider_proxy"]["node_id"] == "a"
    assert request.meta["spider_proxy"]["request_id"] == "req-scrapy"
    assert request.meta["spider_proxy_response"].status_code == 200
    payload = decode_payload(fake.requests[0])
    assert payload["url"] == "https://target.test/page"
    assert payload["headers"]["x-test"] == "1"


def test_middleware_binary_response_is_base_response(proxy_factory):
    proxy, _ = proxy_factory(
        lambda request, index: make_response(
            200, [("Content-Type", "application/octet-stream")], b"\x00\x01\xff"
        )
    )
    middleware = SpiderProxyMiddleware(proxy)
    request = Request("https://target.test/blob", meta={})
    response = middleware._fetch(request)
    assert isinstance(response, Response)
    assert not isinstance(response, TextResponse)
    assert response.body == b"\x00\x01\xff"


def test_middleware_use_spider_proxy_switch_and_thread_dispatch(proxy_factory, monkeypatch):
    proxy, _ = proxy_factory()
    middleware = SpiderProxyMiddleware(proxy, enabled=True)
    called = {}
    sentinel = object()

    def fake_defer(func, *args, **kwargs):
        called["func"] = func
        called["args"] = args
        return sentinel

    monkeypatch.setattr(middleware_module, "deferToThread", fake_defer)
    disabled_request = Request("https://target.test/", meta={"use_spider_proxy": False})
    assert middleware.process_request(disabled_request) is None

    enabled_request = Request("https://target.test/", meta={})
    assert middleware.process_request(enabled_request) is sentinel
    assert called["func"] == middleware._fetch
    assert called["args"] == (enabled_request,)

    disabled_middleware = SpiderProxyMiddleware(proxy, enabled=False)
    assert disabled_middleware.process_request(Request("https://target.test/", meta={})) is None
    forced_request = Request("https://target.test/", meta={"use_spider_proxy": True})
    assert disabled_middleware.process_request(forced_request) is sentinel

    response = Response("https://target.test/", status=200, body=b"x")
    assert middleware.process_response(enabled_request, response) is response


def test_middleware_never_falls_back_directly_on_error(proxy_factory):
    proxy, fake = proxy_factory(
        lambda request, index: (_ for _ in ()).throw(ConnectionError("down")),
        nodes=[{"id": "only", "endpoint": "https://only.test"}],
        config={
            "version": 1,
            "auth": {"keyId": "test-key"},
            "retry": {"backoffBaseMs": 0, "maxAttempts": 1, "jitter": False},
        },
    )
    middleware = SpiderProxyMiddleware(proxy)
    request = Request("https://target.test/", meta={})
    with pytest.raises(GatewayError):
        middleware._fetch(request)
    assert len(fake.requests) == 1


def test_middleware_from_crawler_and_extension(tmp_path):
    config_path = tmp_path / "spider-proxy.yaml"
    config_path.write_text(
        "version: 1\nauth:\n  keyId: crawler-key\n", encoding="utf-8"
    )

    class FakeSettings:
        def __init__(self, values):
            self.values = values

        def get(self, key, default=None):
            return self.values.get(key, default)

        def getbool(self, key, default=False):
            value = self.values.get(key, default)
            return bool(value)

        def getlist(self, key):
            value = self.values.get(key, [])
            if isinstance(value, str):
                return [value]
            return list(value)

    class FakeSignals:
        def __init__(self):
            self.connections = []

        def connect(self, handler, signal):
            self.connections.append((handler, signal))

    class FakeCrawler:
        def __init__(self):
            self.settings = FakeSettings(
                {
                    "SPIDER_PROXY_CONFIG": str(config_path),
                    "SPIDER_PROXY_ENABLED": True,
                    "SPIDER_PROXY_NODES": ["https://node1.example.test"],
                    "SPIDER_PROXY_SECRET": "crawler-secret",
                }
            )
            self.signals = FakeSignals()

    class FakeMiddlewareManager:
        def __init__(self, middlewares):
            self.middlewares = middlewares

    class FakeDownloader:
        def __init__(self, middlewares):
            self.middleware = FakeMiddlewareManager(middlewares)

    class FakeEngine:
        def __init__(self, middlewares):
            self.downloader = FakeDownloader(middlewares)

    crawler = FakeCrawler()
    middleware = SpiderProxyMiddleware.from_crawler(crawler)
    assert middleware.enabled is True
    assert [node.id for node in middleware.proxy.nodes()] == ["node-0"]
    assert middleware.proxy.nodes()[0].endpoint == "https://node1.example.test"
    assert middleware.proxy.config.key_id == "crawler-key"
    assert any(handler == middleware.spider_closed for handler, _ in crawler.signals.connections)
    middleware.close()

    crawler.engine = FakeEngine([middleware])

    class FakeSpider:
        def __init__(self):
            self.messages = []

            class Logger:
                def __init__(self, messages):
                    self.messages = messages

                def info(self, message, *args):
                    self.messages.append(message % args if args else message)

            self.logger = Logger(self.messages)

    spider = FakeSpider()
    extension = SpiderProxyExtension.from_crawler(crawler)
    assert extension.proxy is middleware.proxy
    extension.spider_closed(spider, "finished")
    assert any("SpiderProxy closed" in message for message in spider.messages)
