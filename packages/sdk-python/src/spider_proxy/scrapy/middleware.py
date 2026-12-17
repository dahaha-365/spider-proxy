"""Scrapy downloader middleware that routes requests through SpiderProxy.

Never silently bypasses the proxy: transport/gateway failures raise (the
Deferred errbacks) instead of falling back to a direct request. The legacy
per-request switch `request.meta["use_spider_proxy"] = False` remains supported
as an explicit opt-out.
"""

from __future__ import annotations

from typing import Any

from scrapy import signals
from scrapy.http import Headers as ScrapyHeaders
from scrapy.http import Response, TextResponse
from twisted.internet.threads import deferToThread

from ..client import SpiderProxy
from ..models import ProxyResponse

_TEXTUAL_EXACT = {
    "application/json",
    "application/xml",
    "application/javascript",
    "application/x-javascript",
    "application/ecmascript",
    "application/x-www-form-urlencoded",
    "application/graphql",
    "application/xhtml+xml",
}


def _headers_to_dict(headers: Any) -> dict[str, str]:
    if headers is None:
        return {}
    to_tuple_list = getattr(headers, "to_tuple_list", None)
    if callable(to_tuple_list):
        try:
            out: dict[str, str] = {}
            for key, value in to_tuple_list():
                key_str = (
                    key.decode("utf-8", "replace")
                    if isinstance(key, bytes)
                    else str(key)
                ).lower()
                rendered = (
                    value.decode("utf-8", "replace")
                    if isinstance(value, bytes)
                    else str(value)
                )
                if key_str in out:
                    out[key_str] = f"{out[key_str]}, {rendered}"
                else:
                    out[key_str] = rendered
            return out
        except (AttributeError, TypeError, ValueError):
            out = {}
    out = {}
    try:
        items = headers.items()
    except (AttributeError, TypeError, ValueError):
        return out
    for key, value in items:
        key_str = key.decode("utf-8", "replace") if isinstance(key, bytes) else str(key)
        if isinstance(value, (list, tuple)):
            rendered = ", ".join(
                item.decode("utf-8", "replace") if isinstance(item, bytes) else str(item)
                for item in value
            )
        elif isinstance(value, bytes):
            rendered = value.decode("utf-8", "replace")
        else:
            rendered = str(value)
        out[key_str.lower()] = rendered
    return out


def _response_is_textual(proxy_response: ProxyResponse) -> tuple[bool, str]:
    content_type = proxy_response.headers.get("content-type") or ""
    mime = content_type.split(";")[0].strip().lower()
    charset = "utf-8"
    for part in content_type.split(";")[1:]:
        part = part.strip()
        if part.lower().startswith("charset="):
            charset = part.split("=", 1)[1].strip().strip('"') or "utf-8"
    if content_type:
        textual = (
            mime.startswith("text/")
            or mime in _TEXTUAL_EXACT
            or mime.endswith(("+json", "+xml"))
        )
        if not textual:
            return False, charset
    if b"\x00" in proxy_response.content:
        return False, charset
    try:
        proxy_response.content.decode(charset)
    except (UnicodeDecodeError, LookupError):
        return False, charset
    return True, charset


class SpiderProxyMiddleware:
    def __init__(self, proxy: SpiderProxy, *, enabled: bool = True, strict: bool = True) -> None:
        self.proxy = proxy
        self.enabled = bool(enabled)
        self.strict = bool(strict)

    @classmethod
    def from_crawler(cls, crawler: Any) -> SpiderProxyMiddleware:
        settings = crawler.settings
        if hasattr(settings, "getbool"):
            enabled = bool(settings.getbool("SPIDER_PROXY_ENABLED", True))
        else:
            enabled = bool(settings.get("SPIDER_PROXY_ENABLED", True))
        strict_setting = settings.get("SPIDER_PROXY_STRICT", None)
        strict = True if strict_setting is None else bool(strict_setting)
        config_path = settings.get("SPIDER_PROXY_CONFIG", "./spider-proxy.yaml")
        kwargs: dict[str, Any] = {}
        if strict_setting is not None:
            kwargs["strict"] = strict
        nodes_setting = (
            settings.getlist("SPIDER_PROXY_NODES")
            if hasattr(settings, "getlist")
            else settings.get("SPIDER_PROXY_NODES", None)
        )
        if nodes_setting:
            normalized_nodes = []
            for index, entry in enumerate(nodes_setting):
                if isinstance(entry, dict):
                    normalized_nodes.append(entry)
                else:
                    normalized_nodes.append(
                        {"id": f"node-{index}", "endpoint": str(entry)}
                    )
            kwargs["nodes"] = normalized_nodes
        secret_setting = settings.get("SPIDER_PROXY_SECRET", None)
        if secret_setting:
            kwargs["secret"] = str(secret_setting)
        proxy = SpiderProxy.from_file(config_path, **kwargs)
        middleware = cls(proxy, enabled=enabled, strict=strict)
        crawler.signals.connect(
            middleware.spider_closed, signal=signals.spider_closed
        )
        return middleware

    def spider_closed(self, spider: Any = None, reason: str | None = None) -> None:
        del spider, reason
        self.close()

    def close(self) -> None:
        close = getattr(self.proxy, "close", None)
        if callable(close):
            close()

    def process_request(self, request: Any, spider: Any = None) -> Any:
        del spider
        use_proxy = request.meta.get("use_spider_proxy", self.enabled)
        if not use_proxy:
            return None
        return deferToThread(self._fetch, request)

    def _fetch(self, request: Any) -> Response:
        headers = _headers_to_dict(request.headers)
        body = request.body if request.body else None
        meta_options = request.meta.get("spider_proxy_options") or {}
        if not isinstance(meta_options, dict):
            meta_options = {}
        proxy_response = self.proxy.request(
            request.method,
            request.url,
            headers=headers,
            body=body,
            **meta_options,
        )
        return self._build_response(request, proxy_response)

    def _build_response(self, request: Any, proxy_response: ProxyResponse) -> Response:
        header_items = [
            (
                str(name).encode("latin-1", "replace"),
                str(value).encode("latin-1", "replace"),
            )
            for name, value in proxy_response.headers.multi_items()
        ]
        headers = ScrapyHeaders(header_items)
        textual, charset = _response_is_textual(proxy_response)
        kwargs: dict[str, Any] = {
            "url": request.url,
            "status": proxy_response.status_code,
            "headers": headers,
            "body": proxy_response.content,
            "request": request,
        }
        if textual:
            response: Response = TextResponse(encoding=charset, **kwargs)
        else:
            response = Response(**kwargs)
        request.meta["spider_proxy"] = {
            "node_id": proxy_response.node_id,
            "request_id": proxy_response.request_id,
            "gateway_version": proxy_response.gateway_version,
            "elapsed_ms": proxy_response.elapsed_ms,
            "status_code": proxy_response.status_code,
            "url": proxy_response.url,
        }
        request.meta["spider_proxy_response"] = proxy_response
        return response

    def process_response(self, request: Any, response: Any, spider: Any = None) -> Any:
        del request, spider
        return response
