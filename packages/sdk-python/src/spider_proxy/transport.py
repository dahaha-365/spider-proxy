"""Transport interface and default HTTPX-based transports."""

from __future__ import annotations

from dataclasses import dataclass
from typing import Any

import httpx


@dataclass
class TransportRequest:
    method: str
    url: str
    headers: dict[str, str]
    content: bytes
    timeout_s: float
    node_id: str | None = None


@dataclass
class TransportResponse:
    status_code: int
    headers: Any
    content: bytes

    def __post_init__(self) -> None:
        if isinstance(self.headers, dict):
            pairs: list[tuple[str, str]] = []
            for key, value in self.headers.items():
                if value is None:
                    continue
                if isinstance(value, (list, tuple)):
                    pairs.extend((str(key), str(item)) for item in value)
                else:
                    pairs.append((str(key), str(value)))
            self.headers = pairs
        else:
            self.headers = [(str(k), str(v)) for k, v in self.headers]
        if not isinstance(self.content, (bytes, bytearray)):
            raise TypeError("TransportResponse.content must be bytes")
        self.content = bytes(self.content)

    def header_values(self, name: str) -> list[str]:
        key = name.lower()
        return [value for header, value in self.headers if header.lower() == key]

    def header(self, name: str) -> str | None:
        values = self.header_values(name)
        return values[0] if values else None


class HttpxTransport:
    """Synchronous HTTPX transport for gateway calls."""

    def __init__(self, *, client: httpx.Client | None = None) -> None:
        self._client = client
        self._owns_client = client is None
        self.closed = False

    def _get_client(self) -> httpx.Client:
        if self._client is None:
            self._client = httpx.Client()
        return self._client

    def send(self, request: TransportRequest) -> TransportResponse:
        client = self._get_client()
        response = client.post(
            request.url,
            headers=request.headers,
            content=request.content,
            timeout=max(0.001, float(request.timeout_s)),
        )
        headers = [(key, value) for key, value in response.headers.multi_items()]
        return TransportResponse(
            status_code=response.status_code,
            headers=headers,
            content=response.content,
        )

    def close(self) -> None:
        if self.closed:
            return
        self.closed = True
        if self._client is not None and self._owns_client:
            self._client.close()
        self._client = None


class HttpxAsyncTransport:
    """Asynchronous HTTPX transport for gateway calls."""

    def __init__(self, *, client: httpx.AsyncClient | None = None) -> None:
        self._client = client
        self._owns_client = client is None
        self.closed = False

    def _get_client(self) -> httpx.AsyncClient:
        if self._client is None:
            self._client = httpx.AsyncClient()
        return self._client

    async def send(self, request: TransportRequest) -> TransportResponse:
        client = self._get_client()
        response = await client.post(
            request.url,
            headers=request.headers,
            content=request.content,
            timeout=max(0.001, float(request.timeout_s)),
        )
        headers = [(key, value) for key, value in response.headers.multi_items()]
        return TransportResponse(
            status_code=response.status_code,
            headers=headers,
            content=response.content,
        )

    async def aclose(self) -> None:
        if self.closed:
            return
        self.closed = True
        if self._client is not None and self._owns_client:
            await self._client.aclose()
        self._client = None
