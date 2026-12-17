"""Data models returned by the SDK."""

from __future__ import annotations

import json as _json
from collections.abc import Iterator, Mapping
from dataclasses import dataclass
from typing import Any


class Headers:
    """Case-insensitive multi-valued header container.

    Duplicate header names (for example multiple `Set-Cookie` headers) are
    preserved in insertion order and accessible through `get_list()`.
    """

    def __init__(self, items: Any = None) -> None:
        self._items: list[tuple[str, str]] = []
        if items is None:
            return
        if isinstance(items, Headers):
            self._items = list(items._items)
            return
        if isinstance(items, Mapping):
            for key, value in items.items():
                if value is None:
                    continue
                if isinstance(value, (list, tuple)):
                    self._items.extend((str(key).lower(), str(v)) for v in value)
                else:
                    self._items.append((str(key).lower(), str(value)))
            return
        for pair in items:
            try:
                key, value = pair
            except (TypeError, ValueError):
                continue
            if value is None:
                continue
            self._items.append((str(key).lower(), str(value)))

    @staticmethod
    def _key(name: str) -> str:
        return str(name).lower()

    def get_list(self, name: str) -> list[str]:
        key = self._key(name)
        return [value for k, value in self._items if k == key]

    get_all = get_list

    def get(self, name: str, default: str | None = None) -> str | None:
        values = self.get_list(name)
        return values[0] if values else default

    def __getitem__(self, name: str) -> str:
        values = self.get_list(name)
        if not values:
            raise KeyError(name)
        return values[0]

    def __contains__(self, name: object) -> bool:
        key = self._key(str(name))
        return any(k == key for k, _ in self._items)

    def keys(self) -> list[str]:
        seen: set[str] = set()
        out: list[str] = []
        for key, _ in self._items:
            if key not in seen:
                seen.add(key)
                out.append(key)
        return out

    def items(self) -> list[tuple[str, str | None]]:
        return [(key, self.get(key)) for key in self.keys()]

    def multi_items(self) -> list[tuple[str, str]]:
        return list(self._items)

    def to_dict(self) -> dict[str, str]:
        return {key: ", ".join(self.get_list(key)) for key in self.keys()}

    def copy(self) -> Headers:
        return Headers(self._items)

    def __iter__(self) -> Iterator[str]:
        return iter(self.keys())

    def __len__(self) -> int:
        return len(self.keys())

    def __repr__(self) -> str:
        return f"Headers({self._items!r})"


@dataclass
class ProxyNode:
    id: str
    endpoint: str
    region: str | None = None
    enabled: bool = True
    weight: float | int = 100

    @classmethod
    def from_dict(cls, data: Mapping[str, Any]) -> ProxyNode:
        return cls(
            id=str(data["id"]),
            endpoint=str(data["endpoint"]),
            region=data.get("region"),
            enabled=bool(data.get("enabled", True)),
            weight=data.get("weight", 100),
        )

    def to_dict(self) -> dict[str, Any]:
        return {
            "id": self.id,
            "region": self.region,
            "endpoint": self.endpoint,
            "enabled": self.enabled,
            "weight": self.weight,
        }


class ProxyResponse:
    """A target response returned through the proxy gateway."""

    def __init__(
        self,
        *,
        status_code: int,
        headers: Any = None,
        content: bytes = b"",
        url: str = "",
        request_id: str | None = None,
        gateway_version: str | None = None,
        node_id: str | None = None,
        elapsed_ms: float | None = None,
    ) -> None:
        self.status_code = int(status_code)
        self.headers = headers if isinstance(headers, Headers) else Headers(headers)
        self.content = bytes(content) if content is not None else b""
        self.url = url
        self.request_id = request_id
        self.gateway_version = gateway_version
        self.node_id = node_id
        self.elapsed_ms = elapsed_ms

    @property
    def status(self) -> int:
        return self.status_code

    @property
    def body(self) -> bytes:
        return self.content

    @property
    def ok(self) -> bool:
        return 200 <= self.status_code < 400

    def text(self, encoding: str = "utf-8", errors: str = "replace") -> str:
        return self.content.decode(encoding, errors=errors)

    def json(self) -> Any:
        return _json.loads(self.content.decode("utf-8"))

    def get_list(self, name: str) -> list[str]:
        return self.headers.get_list(name)

    def __repr__(self) -> str:
        return (
            f"ProxyResponse(status_code={self.status_code!r}, url={self.url!r}, "
            f"node_id={self.node_id!r}, request_id={self.request_id!r})"
        )
