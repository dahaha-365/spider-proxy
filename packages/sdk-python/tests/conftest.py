from __future__ import annotations

import inspect
import json
import pathlib
from typing import Any

import pytest
from spider_proxy import AsyncSpiderProxy, SpiderProxy
from spider_proxy.transport import TransportResponse

REPO_ROOT = pathlib.Path(__file__).resolve().parents[3]
VECTORS_DIR = REPO_ROOT / "packages" / "protocol" / "test-vectors"
FIXTURES_DIR = REPO_ROOT / "tests" / "fixtures"

DEFAULT_NODES = [
    {"id": "a", "endpoint": "https://a.example.test"},
    {"id": "b", "endpoint": "https://b.example.test"},
]


def make_response(status: int = 200, headers: Any = None, content: bytes = b"") -> TransportResponse:
    return TransportResponse(status_code=status, headers=headers or [], content=content)


class FakeTransport:
    def __init__(self, handler: Any = None) -> None:
        self.handler = handler or (
            lambda request, index: make_response(
                200, [("content-type", "text/plain")], b"ok"
            )
        )
        self.requests: list[Any] = []
        self.closed = False

    def send(self, request: Any) -> TransportResponse:
        index = len(self.requests)
        self.requests.append(request)
        result = self.handler(request, index)
        if inspect.isawaitable(result):
            raise TypeError("sync fake transport received async handler")
        return result

    def close(self) -> None:
        self.closed = True


class AsyncFakeTransport:
    def __init__(self, handler: Any = None) -> None:
        self.handler = handler or (
            lambda request, index: make_response(
                200, [("content-type", "text/plain")], b"ok"
            )
        )
        self.requests: list[Any] = []
        self.closed = False

    async def send(self, request: Any) -> TransportResponse:
        index = len(self.requests)
        self.requests.append(request)
        result = self.handler(request, index)
        if inspect.isawaitable(result):
            result = await result
        return result

    async def aclose(self) -> None:
        self.closed = True


def decode_payload(request: Any) -> dict[str, Any]:
    return json.loads(request.content.decode("utf-8"))


@pytest.fixture
def proxy_factory():
    def _factory(
        handler: Any = None,
        *,
        nodes: Any = None,
        policies: Any = None,
        config: Any = None,
        transport: Any = None,
        **kwargs: Any,
    ):
        if nodes is None and config is None:
            nodes = DEFAULT_NODES
        fake = transport if transport is not None else FakeTransport(handler)
        secret = kwargs.pop("secret", "test-secret")
        key_id = kwargs.pop("key_id", "test-key")
        clock = kwargs.pop("clock", None)
        rng = kwargs.pop("rng", None)
        sleep = kwargs.pop("sleep", lambda seconds: None)
        nonce_factory = kwargs.pop("nonce_factory", None)
        proxy = SpiderProxy(
            config=config,
            nodes=nodes,
            policies=policies,
            secret=secret,
            transport=fake,
            key_id=key_id,
            clock=clock,
            rng=rng,
            sleep=sleep,
            nonce_factory=nonce_factory,
            **kwargs,
        )
        return proxy, fake

    return _factory


@pytest.fixture
def async_proxy_factory():
    def _factory(handler: Any = None, *, nodes: Any = None, policies: Any = None, config: Any = None, **kwargs: Any):
        if nodes is None and config is None:
            nodes = DEFAULT_NODES
        fake = kwargs.pop("transport", None) or AsyncFakeTransport(handler)
        proxy = AsyncSpiderProxy(
            config=config,
            nodes=nodes,
            policies=policies,
            secret=kwargs.pop("secret", "test-secret"),
            transport=fake,
            key_id=kwargs.pop("key_id", "test-key"),
            clock=kwargs.pop("clock", None),
            rng=kwargs.pop("rng", None),
            sleep=kwargs.pop("sleep", lambda seconds: None),
            nonce_factory=kwargs.pop("nonce_factory", None),
            **kwargs,
        )
        return proxy, fake

    return _factory

def pytest_configure(config):
    """Allow tests/contract/*/test-python.py to be collected alongside this suite.

    Pytest's default "prepend" import mode imports every same-named
    `test-python.py` as the same module name, causing an ImportPathMismatchError.
    Use importlib mode only for those contract files; all other tests keep the
    default behaviour (and can import `conftest` helpers).
    """

    from pathlib import Path

    import _pytest.python as pytest_python
    from _pytest.pathlib import ImportMode, import_path

    if getattr(pytest_python.import_path, "_sp_import_path_patched", False):
        return

    def _import_path(path, *, mode, root, consider_namespace_packages):
        if Path(path).name == "test-python.py":
            mode = ImportMode.importlib
        return import_path(
            path,
            mode=mode,
            root=root,
            consider_namespace_packages=consider_namespace_packages,
        )

    _import_path._sp_import_path_patched = True
    pytest_python.import_path = _import_path
