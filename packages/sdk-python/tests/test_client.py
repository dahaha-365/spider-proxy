from __future__ import annotations

import json
import math

import pytest
from conftest import (
    DEFAULT_NODES,
    FIXTURES_DIR,
    VECTORS_DIR,
    FakeTransport,
    decode_payload,
    make_response,
)
from spider_proxy import (
    ConfigError,
    GatewayError,
    InvalidRequestError,
    NoHealthyNodesError,
    ProxyNode,
    SpiderProxy,
    SpiderProxyError,
    UpstreamError,
    verify_signature,
)
from spider_proxy.exceptions import ERROR_TABLE, HEALTH_NEUTRAL_CODES
from spider_proxy.policy import affinity_bucket

BASE_CLOCK = 1_700_000_000_000


class FakeClock:
    def __init__(self, start: int = BASE_CLOCK) -> None:
        self.now = start

    def __call__(self) -> int:
        return self.now

    def advance(self, milliseconds: int) -> None:
        self.now += milliseconds


def _config(**overrides):
    config = {"version": 1, "auth": {"keyId": "test-key"}}
    for key, value in overrides.items():
        if key in ("client", "retry", "scheduler", "health", "logging", "auth"):
            if key == "auth":
                config["auth"] = {**config["auth"], **value}
            else:
                config[key] = {**config.get(key, {}), **value}
        else:
            config[key] = value
    return config


def _error_response(code: str, *, status: int | None = None, retryable: bool | None = None, message: str | None = None):
    info = ERROR_TABLE.get(code)
    http_status = status if status is not None else (info.http_status if info else 500)
    retryable_value = retryable if retryable is not None else (info.retryable if info else False)
    envelope = {
        "error": {
            "code": code,
            "message": message or f"message-{code}",
            "requestId": "req-err",
            "retryable": retryable_value,
        }
    }
    return make_response(
        http_status,
        [
            ("Content-Type", "application/json"),
            ("X-SP-Error-Code", code),
            ("X-SP-Request-Id", "req-err"),
            ("X-SP-Gateway-Version", "1.0.0"),
        ],
        json.dumps(envelope).encode("utf-8"),
    )


def test_signing_headers_and_request_serialization(proxy_factory):
    clock = FakeClock(BASE_CLOCK)
    proxy, fake = proxy_factory(
        nonce_factory=lambda: "0123456789abcdef0123456789abcdef",
        clock=clock,
    )
    response = proxy.request(
        "POST",
        "https://target.test/path",
        headers={"X-Custom": "v", "Cookie": "a=1"},
        content=b"\x00\x01\xff",
        timeout=10,
        follow_redirects=False,
        max_redirects=2,
        max_response_bytes=1234,
    )
    assert response.status_code == 200
    assert len(fake.requests) == 1
    sent = fake.requests[0]
    assert sent.method == "POST"
    assert sent.url == "https://a.example.test/v1/proxy"
    assert sent.headers["Content-Type"] == "application/json"
    assert sent.headers["X-SP-Version"] == "1"
    assert sent.headers["X-SP-Key-Id"] == "test-key"
    assert sent.headers["X-SP-Timestamp"] == "1700000000"
    assert sent.headers["X-SP-Nonce"] == "0123456789abcdef0123456789abcdef"
    payload = decode_payload(sent)
    assert payload == {
        "url": "https://target.test/path",
        "method": "POST",
        "headers": {"cookie": "a=1", "x-custom": "v"},
        "body": {"encoding": "base64", "data": "AAH/"},
        "options": {
            "timeoutMs": 10000,
            "followRedirects": False,
            "maxRedirects": 2,
            "maxResponseBytes": 1234,
        },
    }
    import hashlib

    assert sent.headers["X-SP-Content-SHA256"] == hashlib.sha256(sent.content).hexdigest()
    assert verify_signature(
        secret="test-secret",
        method="POST",
        path="/v1/proxy",
        timestamp="1700000000",
        nonce="0123456789abcdef0123456789abcdef",
        body=sent.content,
        signature=sent.headers["X-SP-Signature"],
    )


def test_json_body_params_and_option_clamping(proxy_factory):
    proxy, fake = proxy_factory(clock=FakeClock(BASE_CLOCK))
    proxy.post(
        "https://target.test/api?existing=1",
        json={"a": 1},
        timeout=0.5,
        max_redirects=99,
        max_response_bytes=10**9,
    )
    payload = decode_payload(fake.requests[0])
    assert payload["headers"] == {"content-type": "application/json"}
    assert payload["body"] == {
        "encoding": "base64",
        "data": __import__("base64").b64encode(b'{"a":1}').decode(),
    }
    assert payload["options"] == {
        "timeoutMs": 1000,
        "followRedirects": True,
        "maxRedirects": 5,
        "maxResponseBytes": 4_194_304,
    }

    proxy.get(
        "https://target.test/search?existing=1",
        params={"q": "a b"},
        timeout=100,
        max_redirects=-5,
        max_response_bytes=0,
    )
    payload = decode_payload(fake.requests[1])
    assert payload["url"] == "https://target.test/search?existing=1&q=a+b"
    assert payload["body"] is None
    assert payload["options"] == {
        "timeoutMs": 24000,
        "followRedirects": True,
        "maxRedirects": 0,
        "maxResponseBytes": 1,
    }


def test_response_parsing_text_binary_multi_set_cookie(proxy_factory):
    clock = FakeClock(BASE_CLOCK)

    def handler(request, index):
        if index == 0:
            return make_response(
                201,
                [
                    ("Content-Type", "text/plain; charset=utf-8"),
                    ("Set-Cookie", "a=1; Path=/"),
                    ("Set-Cookie", "b=2; Path=/"),
                    ("X-SP-Request-Id", "req-123"),
                    ("X-SP-Gateway-Version", "1.0.0"),
                ],
                "héllo".encode(),
            )
        if index == 1:
            return make_response(200, [("Content-Type", "application/json")], b'{"ok":true}')
        return make_response(200, [("Content-Type", "image/png")], b"\x89PNG\x00\xff")

    proxy, _fake = proxy_factory(handler, clock=clock)
    response = proxy.get("https://target.test/page")
    assert response.status_code == 201
    assert response.status == 201
    assert response.ok is True
    assert response.text() == "héllo"
    assert response.content == "héllo".encode()
    assert response.body == response.content
    assert response.url == "https://target.test/page"
    assert response.request_id == "req-123"
    assert response.gateway_version == "1.0.0"
    assert response.node_id == "a"
    assert response.elapsed_ms == 0
    assert response.headers.get("Content-Type") == "text/plain; charset=utf-8"
    assert response.headers["content-type"] == "text/plain; charset=utf-8"
    assert response.headers.get_list("set-cookie") == ["a=1; Path=/", "b=2; Path=/"]
    assert response.headers.get_all("Set-Cookie") == ["a=1; Path=/", "b=2; Path=/"]
    assert response.headers["set-cookie"] == "a=1; Path=/"
    assert ("set-cookie", "b=2; Path=/") in response.headers.multi_items()
    assert response.get_list("set-cookie") == ["a=1; Path=/", "b=2; Path=/"]

    json_response = proxy.get("https://target.test/json")
    assert json_response.json() == {"ok": True}
    assert json_response.text() == '{"ok":true}'

    binary = proxy.get("https://target.test/image")
    assert binary.content == b"\x89PNG\x00\xff"
    assert binary.ok is True


def test_gateway_error_mapping_from_shared_vectors(proxy_factory):
    data = json.loads((VECTORS_DIR / "errors.json").read_text(encoding="utf-8"))
    for entry in data["errors"]:
        code = entry["code"]
        proxy, fake = proxy_factory(
            lambda request, index, code=code: _error_response(code),
            config=_config(retry={"backoffBaseMs": 0, "backoffMaxMs": 0, "jitter": False}),
            nodes=DEFAULT_NODES,
        )
        with pytest.raises(SpiderProxyError) as exc_info:
            proxy.get("https://target.test/", max_retries=0)
        exc = exc_info.value
        assert type(exc).__name__ == entry["exception"], code
        assert exc.code == code
        assert exc.request_id == "req-err"
        assert exc.retryable is entry["retryable"]
        assert exc.http_status == entry["httpStatus"]
        assert exc.message == f"message-{code}"
        assert len(fake.requests) == 1
        node_health = next(item for item in proxy.health() if item.node_id == "a")
        if code in HEALTH_NEUTRAL_CODES:
            assert node_health.requests == 0, code
        else:
            assert node_health.failures == 1, code


def test_gateway_error_envelope_fallback_and_unknown_code(proxy_factory):
    proxy, _fake = proxy_factory(
        lambda request, index: make_response(
            502,
            [("X-SP-Error-Code", "TARGET_CONNECT_FAILED"), ("X-SP-Request-Id", "req-hdr")],
            b"not-json",
        )
    )
    with pytest.raises(UpstreamError) as exc_info:
        proxy.get("https://target.test/", max_retries=0)
    exc = exc_info.value
    assert exc.code == "TARGET_CONNECT_FAILED"
    assert exc.request_id == "req-hdr"
    assert exc.http_status == 502
    assert exc.retryable is True

    unknown_proxy, _ = proxy_factory(
        lambda request, index: make_response(
            500,
            [("X-SP-Error-Code", "BRAND_NEW_CODE"), ("X-SP-Request-Id", "req-u")],
            b"{}",
        )
    )
    with pytest.raises(GatewayError) as unknown_info:
        unknown_proxy.get("https://target.test/", max_retries=0)
    assert unknown_info.value.code == "BRAND_NEW_CODE"
    assert unknown_info.value.request_id == "req-u"


def test_get_connection_failure_retries_across_nodes(proxy_factory):
    def handler(request, index):
        if index == 0:
            raise ConnectionError("gateway unreachable")
        return make_response(200, [("Content-Type", "text/plain")], b"recovered")

    proxy, fake = proxy_factory(
        handler,
        config=_config(retry={"backoffBaseMs": 0, "backoffMaxMs": 0, "jitter": False}),
        nodes=DEFAULT_NODES,
    )
    response = proxy.get("https://target.test/")
    assert response.status_code == 200
    assert response.text() == "recovered"
    assert len(fake.requests) == 2
    assert [request.node_id for request in fake.requests] == ["a", "b"]
    health = {item.node_id: item for item in proxy.health()}
    assert health["a"].failures == 1
    assert health["b"].successes == 1
    stats = proxy.stats()
    assert stats.requests == 1
    assert stats.successes == 1
    assert stats.failures == 0
    assert stats.attempts == 2
    assert stats.retries == 1


def test_post_is_not_retried_unless_idempotent(proxy_factory):
    def handler(request, index):
        if index == 0:
            raise ConnectionError("boom")
        return make_response(200, [], b"ok")

    proxy, fake = proxy_factory(
        handler,
        config=_config(retry={"backoffBaseMs": 0, "backoffMaxMs": 0, "jitter": False}),
        nodes=DEFAULT_NODES,
    )
    with pytest.raises(GatewayError):
        proxy.post("https://target.test/", data=b"payload")
    assert len(fake.requests) == 1

    proxy2, fake2 = proxy_factory(
        handler,
        config=_config(retry={"backoffBaseMs": 0, "backoffMaxMs": 0, "jitter": False}),
        nodes=DEFAULT_NODES,
    )
    response = proxy2.post(
        "https://target.test/", data=b"payload", idempotent=True
    )
    assert response.status_code == 200
    assert len(fake2.requests) == 2
    assert [request.node_id for request in fake2.requests] == ["a", "b"]


def test_target_status_503_retries_for_get_only(proxy_factory):
    def handler(request, index):
        if index == 0:
            return make_response(503, [("Content-Type", "text/plain")], b"busy")
        return make_response(200, [("Content-Type", "text/plain")], b"ok")

    retry_config = _config(retry={"backoffBaseMs": 0, "backoffMaxMs": 0, "jitter": False})

    proxy, fake = proxy_factory(handler, config=retry_config, nodes=DEFAULT_NODES)
    response = proxy.get("https://target.test/")
    assert response.status_code == 200
    assert response.text() == "ok"
    assert len(fake.requests) == 2
    assert [request.node_id for request in fake.requests] == ["a", "b"]
    health = {item.node_id: item for item in proxy.health()}
    assert health["a"].failures == 1
    assert health["b"].successes == 1

    proxy2, fake2 = proxy_factory(handler, config=retry_config, nodes=DEFAULT_NODES)
    response = proxy2.post("https://target.test/", data=b"x")
    assert response.status_code == 503
    assert response.text() == "busy"
    assert len(fake2.requests) == 1
    health2 = {item.node_id: item for item in proxy2.health()}
    assert health2["a"].failures == 1
    assert health2["b"].requests == 0

    proxy3, fake3 = proxy_factory(
        lambda request, index: make_response(404, [], b"missing"),
        config=retry_config,
        nodes=DEFAULT_NODES,
    )
    response = proxy3.get("https://target.test/")
    assert response.status_code == 404
    assert len(fake3.requests) == 1
    assert proxy3.health()[0].successes == 1


@pytest.mark.parametrize("code", ["AUTH_FAILED", "SSRF_BLOCKED", "RESPONSE_TOO_LARGE"])
def test_non_retryable_gateway_errors_no_retry_and_no_health_change(proxy_factory, code):
    proxy, fake = proxy_factory(
        lambda request, index: _error_response(code),
        config=_config(retry={"backoffBaseMs": 0, "maxAttempts": 3, "jitter": False}),
        nodes=DEFAULT_NODES,
    )
    with pytest.raises(SpiderProxyError) as exc_info:
        proxy.get("https://target.test/")
    assert exc_info.value.code == code
    assert len(fake.requests) == 1
    assert all(item.requests == 0 for item in proxy.health())


def test_target_tls_failed_is_not_retried_but_changes_health(proxy_factory):
    proxy, fake = proxy_factory(
        lambda request, index: _error_response("TARGET_TLS_FAILED"),
        config=_config(retry={"backoffBaseMs": 0, "jitter": False}),
        nodes=DEFAULT_NODES,
    )
    with pytest.raises(UpstreamError) as exc_info:
        proxy.get("https://target.test/")
    assert exc_info.value.code == "TARGET_TLS_FAILED"
    assert len(fake.requests) == 1
    assert proxy.health()[0].failures == 1


def test_total_deadline_is_shared_across_attempts(proxy_factory):
    clock = FakeClock(BASE_CLOCK)
    sleeps: list[float] = []

    def sleep(seconds: float) -> None:
        sleeps.append(seconds)
        clock.advance(round(seconds * 1000))

    def handler(request, index):
        clock.advance(1200 if index == 0 else 1500)
        raise ConnectionError("fail")

    proxy, fake = proxy_factory(
        handler,
        clock=clock,
        sleep=sleep,
        config=_config(
            retry={
                "maxAttempts": 3,
                "backoffBaseMs": 500,
                "backoffMaxMs": 500,
                "jitter": False,
            }
        ),
        nodes=DEFAULT_NODES,
    )
    with pytest.raises(GatewayError):
        proxy.get("https://target.test/", timeout=3.0)
    assert len(fake.requests) == 2
    assert sleeps == [0.5]
    first = decode_payload(fake.requests[0])
    second = decode_payload(fake.requests[1])
    assert first["options"]["timeoutMs"] == 3000
    assert second["options"]["timeoutMs"] == 1300
    assert fake.requests[1].timeout_s <= 1.3 + 1e-9
    assert proxy.stats().attempts == 2


def test_backoff_beyond_deadline_stops_without_sleeping(proxy_factory):
    clock = FakeClock(BASE_CLOCK)
    sleeps: list[float] = []

    def sleep(seconds: float) -> None:
        sleeps.append(seconds)

    def handler(request, index):
        clock.advance(1800)
        raise ConnectionError("fail")

    proxy, fake = proxy_factory(
        handler,
        clock=clock,
        sleep=sleep,
        config=_config(
            retry={
                "maxAttempts": 3,
                "backoffBaseMs": 500,
                "backoffMaxMs": 500,
                "jitter": False,
            }
        ),
        nodes=DEFAULT_NODES,
    )
    with pytest.raises(GatewayError):
        proxy.get("https://target.test/", timeout=2.0)
    assert len(fake.requests) == 1
    assert sleeps == []


def test_retry_max_attempts_cap(proxy_factory):
    proxy, fake = proxy_factory(
        lambda request, index: make_response(503, [], b"busy"),
        config=_config(
            retry={
                "maxAttempts": 2,
                "backoffBaseMs": 0,
                "backoffMaxMs": 0,
                "jitter": False,
            }
        ),
        nodes=DEFAULT_NODES,
    )
    response = proxy.get("https://target.test/", max_retries=5)
    assert response.status_code == 503
    assert len(fake.requests) == 2


def test_retry_with_single_node_reuses_same_node(proxy_factory):
    def handler(request, index):
        if index == 0:
            raise ConnectionError("boom")
        return make_response(200, [], b"ok")

    proxy, fake = proxy_factory(
        handler,
        config=_config(retry={"backoffBaseMs": 0, "backoffMaxMs": 0, "jitter": False}),
        nodes=[{"id": "only", "endpoint": "https://only.test"}],
    )
    response = proxy.get("https://target.test/")
    assert response.status_code == 200
    assert [request.node_id for request in fake.requests] == ["only", "only"]


def test_no_healthy_nodes_never_bypasses(proxy_factory):
    proxy, fake = proxy_factory(
        nodes=[{"id": "off", "endpoint": "https://off.test", "enabled": False}]
    )
    with pytest.raises(NoHealthyNodesError) as exc_info:
        proxy.get("https://target.test/")
    assert exc_info.value.code == "NO_HEALTHY_NODES"
    assert fake.requests == []


def test_circuit_open_and_half_open_recovery_via_client(proxy_factory):
    clock = FakeClock(BASE_CLOCK)
    state = {"fail": True}

    def handler(request, index):
        if state["fail"]:
            return _error_response("TARGET_TLS_FAILED")
        return make_response(200, [], b"ok")

    proxy, fake = proxy_factory(
        handler,
        clock=clock,
        config=_config(
            scheduler={"openAfterConsecutiveFailures": 2, "cooldownMs": 1000},
            retry={"backoffBaseMs": 0, "jitter": False},
        ),
        nodes=[{"id": "only", "endpoint": "https://only.test"}],
    )
    with pytest.raises(UpstreamError):
        proxy.get("https://target.test/", max_retries=0)
    with pytest.raises(UpstreamError):
        proxy.get("https://target.test/", max_retries=0)
    assert proxy.health()[0].state == "open"
    attempts_so_far = len(fake.requests)
    with pytest.raises(NoHealthyNodesError):
        proxy.get("https://target.test/", max_retries=0)
    assert len(fake.requests) == attempts_so_far  # no direct fallback
    clock.advance(1000)
    state["fail"] = False
    response = proxy.get("https://target.test/", max_retries=0)
    assert response.status_code == 200
    assert proxy.health()[0].state == "healthy"


def test_domain_policy_suffix_boundary_and_effective_timeout(proxy_factory):
    nodes = [
        {"id": "a", "endpoint": "https://a.test", "region": "us-east-1"},
        {"id": "b", "endpoint": "https://b.test", "region": "us-west-2"},
    ]
    policies = [
        {
            "domain": "example.com",
            "match": "suffix",
            "strategy": "round_robin",
            "timeoutMs": 5000,
            "maxRetries": 1,
        }
    ]
    proxy, fake = proxy_factory(
        nodes=nodes,
        policies=policies,
        config=_config(client={"timeoutMs": 15000, "maxRetries": 0, "strategy": "auto"}),
    )
    proxy.get("https://notexample.com/")
    assert decode_payload(fake.requests[0])["options"]["timeoutMs"] == 15000
    proxy.get("https://sub.example.com/")
    assert decode_payload(fake.requests[1])["options"]["timeoutMs"] == 5000
    # Request override wins over matched policy.
    proxy.get("https://sub.example.com/", timeout=3.0)
    assert decode_payload(fake.requests[2])["options"]["timeoutMs"] == 3000


def test_preferred_regions_and_region_selection(proxy_factory):
    nodes = [
        {"id": "a", "endpoint": "https://a.test", "region": "us-east-1"},
        {"id": "b", "endpoint": "https://b.test", "region": "us-west-2"},
    ]
    policies = [
        {
            "domain": "example.com",
            "strategy": "round_robin",
            "preferredRegions": ["us-west-2"],
        }
    ]
    proxy, _fake = proxy_factory(
        nodes=nodes,
        policies=policies,
        config=_config(client={"strategy": "auto"}),
    )
    response = proxy.get("https://example.com/")
    assert response.node_id == "b"
    response = proxy.get("https://example.com/", region="us-east-1")
    assert response.node_id == "a"
    response = proxy.get("https://other.test/")
    assert response.node_id in {"a", "b"}


def test_session_affinity_and_remap(proxy_factory):
    nodes = [
        {"id": "a", "endpoint": "https://a.test"},
        {"id": "b", "endpoint": "https://b.test"},
        {"id": "c", "endpoint": "https://c.test"},
    ]
    policies = [
        {
            "domain": "example.com",
            "strategy": "round_robin",
            "affinity": True,
        }
    ]
    mapped = ["a", "b", "c"][affinity_bucket("sess-1", "example.com", 1, 3)]
    fail_node = {"id": mapped}

    def handler(request, index):
        if request.node_id == fail_node["id"]:
            return _error_response("TARGET_TLS_FAILED")
        return make_response(200, [], b"ok")

    proxy, fake = proxy_factory(
        handler,
        nodes=nodes,
        policies=policies,
        config=_config(
            scheduler={"openAfterConsecutiveFailures": 1, "cooldownMs": 60000},
            retry={"backoffBaseMs": 0, "jitter": False},
        ),
    )
    with pytest.raises(UpstreamError):
        proxy.get("https://example.com/", session_key="sess-1", max_retries=0)
    assert fake.requests[0].node_id == mapped
    assert proxy._scheduler.state(mapped).state == "open"

    remaining = [node_id for node_id in ("a", "b", "c") if node_id != mapped]
    expected_remap = remaining[
        affinity_bucket("sess-1", "example.com", 1, len(remaining))
    ]
    response = proxy.get("https://example.com/", session_key="sess-1", max_retries=0)
    assert response.node_id == expected_remap
    assert response.node_id != mapped
    # Same session key maps deterministically to the same remaining node.
    again = proxy.get("https://example.com/", session_key="sess-1", max_retries=0)
    assert again.node_id == expected_remap


def test_health_updates_for_success_and_failure(proxy_factory):
    clock = FakeClock(BASE_CLOCK)
    state = {"status": 200, "latency": 100}

    def handler(request, index):
        clock.advance(state["latency"])
        if state["status"] == 200:
            return make_response(200, [], b"ok")
        return make_response(state["status"], [], b"busy")

    proxy, _fake = proxy_factory(
        handler,
        clock=clock,
        config=_config(retry={"backoffBaseMs": 0, "jitter": False}),
        nodes=[{"id": "only", "endpoint": "https://only.test"}],
    )
    proxy.get("https://target.test/", max_retries=0)
    health = proxy.health()[0]
    assert health.requests == 1
    assert health.successes == 1
    assert math.isclose(health.latency_ewma_ms, 100.0)
    assert health.success_rate == 1.0

    state["status"] = 500
    response = proxy.get("https://target.test/", max_retries=0)
    assert response.status_code == 500
    health = proxy.health()[0]
    assert health.requests == 2
    assert health.failures == 1
    assert math.isclose(health.latency_ewma_ms, 100.0)
    assert health.consecutive_failures == 1
    assert math.isclose(health.success_rate, 0.5)

    state["status"] = 200
    state["latency"] = 200
    proxy.get("https://target.test/", max_retries=0)
    health = proxy.health()[0]
    assert health.requests == 3
    assert health.successes == 2
    assert math.isclose(health.latency_ewma_ms, 0.8 * 100 + 0.2 * 200)
    assert math.isclose(health.success_rate, 2 / 3)


def test_nodes_stats_close_metrics_and_logger(proxy_factory):
    class RecordingMetrics:
        def __init__(self):
            self.events = []

        def record(self, event):
            self.events.append(event)

    class RecordingLogger:
        def __init__(self):
            self.messages = []

        def _record(self, message):
            self.messages.append(message)

        info = _record
        warning = _record
        debug = _record
        error = _record

    metrics = RecordingMetrics()
    logger = RecordingLogger()
    proxy, fake = proxy_factory(metrics=metrics, logger=logger)
    assert [node.id for node in proxy.nodes()] == ["a", "b"]
    assert all(isinstance(node, ProxyNode) for node in proxy.nodes())
    proxy.get("https://target.test/")
    stats = proxy.stats()
    assert stats.requests == 1
    assert stats.successes == 1
    assert stats.failures == 0
    assert stats.attempts == 1
    assert stats.requests_by_node == {"a": 1}
    event_types = [event["type"] for event in metrics.events]
    assert "request_start" in event_types
    assert "attempt" in event_types
    assert "result_success" in event_types
    assert logger.messages
    joined = "\n".join(logger.messages)
    assert "test-secret" not in joined
    assert "Cookie" not in joined
    proxy.close()
    proxy.close()
    assert fake.closed is True


def test_context_manager_closes_transport(proxy_factory):
    fake = FakeTransport()
    with SpiderProxy(
        nodes=DEFAULT_NODES,
        secret="test-secret",
        transport=fake,
        sleep=lambda seconds: None,
    ) as proxy:
        response = proxy.get("https://target.test/")
        assert response.status_code == 200
    assert fake.closed is True


def test_local_validation_errors_do_not_call_transport(proxy_factory):
    proxy, fake = proxy_factory()
    with pytest.raises(InvalidRequestError) as exc_info:
        proxy.request("TRACE", "https://target.test/")
    assert exc_info.value.code == "UNSUPPORTED_METHOD"
    assert exc_info.value.http_status == 405
    with pytest.raises(InvalidRequestError) as exc_info:
        proxy.get("ftp://target.test/")
    assert exc_info.value.code == "INVALID_URL"
    with pytest.raises(InvalidRequestError) as exc_info:
        proxy.get("not a url")
    assert exc_info.value.code == "INVALID_URL"
    with pytest.raises(ConfigError):
        proxy.get("https://target.test/", strategy="unknown_strategy")
    with pytest.raises(InvalidRequestError) as exc_info:
        proxy.get("https://target.test/", timeout=-1)
    assert exc_info.value.code == "INVALID_REQUEST"
    with pytest.raises(InvalidRequestError) as exc_info:
        proxy.get("https://target.test/", max_retries=-1)
    assert exc_info.value.code == "INVALID_REQUEST"
    assert fake.requests == []
    assert all(item.requests == 0 for item in proxy.health())


def test_missing_secret_raises_config_error(monkeypatch):
    monkeypatch.delenv("SPIDER_PROXY_SECRET", raising=False)
    fake = FakeTransport()
    proxy = SpiderProxy(nodes=DEFAULT_NODES, transport=fake)
    with pytest.raises(ConfigError) as exc_info:
        proxy.get("https://target.test/")
    assert exc_info.value.code == "CONFIG_ERROR"
    assert fake.requests == []
    assert all(item.requests == 0 for item in proxy.health())


def test_strict_false_still_routes_through_proxy(proxy_factory):
    proxy, fake = proxy_factory(
        config=_config(client={"strict": False}, extraUnknown=True),
        nodes=DEFAULT_NODES,
    )
    response = proxy.get("https://target.test/")
    assert response.status_code == 200
    assert len(fake.requests) == 1
    assert fake.requests[0].url == "https://a.example.test/v1/proxy"


def test_from_file_uses_fixture_config_and_policy_settings(proxy_factory):
    fake2 = FakeTransport()
    proxy2 = SpiderProxy.from_file(
        FIXTURES_DIR / "config" / "spider-proxy.yaml",
        transport=fake2,
        secret="test-secret",
        sleep=lambda seconds: None,
    )
    assert [node.id for node in proxy2.nodes()] == ["test-a", "test-b"]
    assert proxy2.nodes()[1].enabled is False
    response = proxy2.get("https://example.com/")
    assert response.status_code == 200
    assert fake2.requests[0].node_id == "test-a"
    assert decode_payload(fake2.requests[0])["options"]["timeoutMs"] == 15000
