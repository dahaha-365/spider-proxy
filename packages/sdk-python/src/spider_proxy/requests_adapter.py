"""Optional requests-library adapter.

Requires the optional `requests` dependency (`pip install spider-proxy[requests]`).
Every call goes through the SpiderProxy gateway; there is no direct fallback.
"""

from __future__ import annotations

import contextlib
import datetime
from collections.abc import Mapping
from typing import Any
from urllib.parse import urlencode

from .client import SpiderProxy
from .models import ProxyResponse

try:  # pragma: no cover - import guard
    import requests
except ImportError:  # pragma: no cover
    requests = None  # type: ignore[assignment]


class _MultiHeaders:
    def __init__(self, headers: Any) -> None:
        self._headers = headers

    def getlist(self, name: str) -> list[str]:
        return self._headers.get_list(name)

    def get_all(self, name: str) -> list[str]:
        return self._headers.get_list(name)

    def items(self) -> list[tuple[str, str]]:
        return self._headers.multi_items()

    def __getitem__(self, name: str) -> str:
        return self._headers[name]


class _RawResponse:
    def __init__(self, headers: Any) -> None:
        self.headers = _MultiHeaders(headers)


def _require_requests() -> Any:
    if requests is None:
        raise ImportError(
            "requests is required for spider_proxy.requests_adapter; "
            "install it with: pip install 'spider-proxy[requests]'"
        )
    return requests


def _normalize_timeout(timeout: Any) -> float | None:
    if timeout is None:
        return None
    if isinstance(timeout, (tuple, list)):
        values = [float(item) for item in timeout if item is not None]
        return max(values) if values else None
    return float(timeout)


def _cookies_to_header(cookies: Any) -> str:
    if cookies is None:
        return ""
    if isinstance(cookies, Mapping):
        return "; ".join(f"{key}={value}" for key, value in cookies.items())
    get_dict = getattr(cookies, "get_dict", None)
    if callable(get_dict):
        return "; ".join(f"{key}={value}" for key, value in get_dict().items())
    return str(cookies)


class RequestsAdapter:
    """Drop-in-ish requests wrapper that always routes through SpiderProxy."""

    def __init__(self, proxy: SpiderProxy) -> None:
        self.proxy = proxy

    def request(self, method: str, url: str, **kwargs: Any) -> Any:
        return send_via_proxy(self.proxy, method, url, **kwargs)

    def get(self, url: str, **kwargs: Any) -> Any:
        return self.request("GET", url, **kwargs)

    def post(self, url: str, data: Any = None, json: Any = None, **kwargs: Any) -> Any:
        return self.request("POST", url, data=data, json=json, **kwargs)

    def put(self, url: str, data: Any = None, **kwargs: Any) -> Any:
        return self.request("PUT", url, data=data, **kwargs)

    def patch(self, url: str, data: Any = None, **kwargs: Any) -> Any:
        return self.request("PATCH", url, data=data, **kwargs)

    def delete(self, url: str, **kwargs: Any) -> Any:
        return self.request("DELETE", url, **kwargs)

    def head(self, url: str, **kwargs: Any) -> Any:
        return self.request("HEAD", url, **kwargs)

    def options(self, url: str, **kwargs: Any) -> Any:
        return self.request("OPTIONS", url, **kwargs)


def send_via_proxy(
    proxy: SpiderProxy,
    method: str,
    url: str,
    *,
    headers: Any = None,
    data: Any = None,
    json: Any = None,
    params: Any = None,
    cookies: Any = None,
    timeout: Any = None,
    allow_redirects: bool | None = None,
    max_redirects: int | None = None,
    max_response_bytes: int | None = None,
    idempotent: bool = False,
    **options: Any,
) -> Any:
    reqs = _require_requests()
    if data is not None and json is not None:
        raise ValueError("Provide either data or json, not both")

    merged_headers = dict(headers) if isinstance(headers, Mapping) else dict(headers or [])
    lowered_keys = {str(key).lower() for key in merged_headers}
    cookie_header = _cookies_to_header(cookies)
    if cookie_header:
        existing = None
        for key in merged_headers:
            if str(key).lower() == "cookie":
                existing = merged_headers[key]
                break
        merged_headers["cookie"] = (
            f"{existing}; {cookie_header}" if existing else cookie_header
        )

    body = None
    if data is not None:
        if isinstance(data, Mapping) or (
            isinstance(data, (list, tuple))
            and all(isinstance(item, (list, tuple)) and len(item) == 2 for item in data)
        ):
            body = urlencode(data, doseq=True).encode("utf-8")
            if "content-type" not in lowered_keys:
                merged_headers["content-type"] = "application/x-www-form-urlencoded"
                lowered_keys.add("content-type")
        else:
            body = data

    proxy_response: ProxyResponse = proxy.request(
        method,
        url,
        headers=merged_headers,
        body=body,
        json=json,
        params=params,
        timeout=_normalize_timeout(timeout),
        idempotent=idempotent,
        follow_redirects=allow_redirects,
        max_redirects=max_redirects,
        max_response_bytes=max_response_bytes,
        **options,
    )

    response = reqs.Response()
    response.status_code = proxy_response.status_code
    response._content = proxy_response.content
    response._content_consumed = True
    response.url = proxy_response.url
    combined: dict[str, str] = {}
    for key in proxy_response.headers:
        combined[key] = ", ".join(proxy_response.headers.get_list(key))
    ci = reqs.structures.CaseInsensitiveDict(combined)
    response.headers = ci
    response.encoding = reqs.utils.get_encoding_from_headers(ci)
    with contextlib.suppress(Exception):
        response.request = reqs.Request(method.upper(), proxy_response.url).prepare()
    if proxy_response.elapsed_ms is not None:
        response.elapsed = datetime.timedelta(milliseconds=float(proxy_response.elapsed_ms))
    response.raw = _RawResponse(proxy_response.headers)
    response.sp_proxy_response = proxy_response
    response.sp_request_id = proxy_response.request_id
    response.sp_gateway_version = proxy_response.gateway_version
    response.sp_node_id = proxy_response.node_id
    return response
