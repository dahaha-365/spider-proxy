"""In-memory request metrics and pluggable custom collector support."""

from __future__ import annotations

import threading
from dataclasses import dataclass, field
from typing import Any


@dataclass
class ProxyStats:
    requests: int = 0
    successes: int = 0
    failures: int = 0
    retries: int = 0
    attempts: int = 0
    errors_by_code: dict[str, int] = field(default_factory=dict)
    requests_by_node: dict[str, int] = field(default_factory=dict)

    def to_dict(self) -> dict[str, Any]:
        return {
            "requests": self.requests,
            "successes": self.successes,
            "failures": self.failures,
            "retries": self.retries,
            "attempts": self.attempts,
            "errorsByCode": dict(self.errors_by_code),
            "requestsByNode": dict(self.requests_by_node),
        }


class InMemoryMetrics:
    def __init__(self) -> None:
        self._lock = threading.Lock()
        self._requests = 0
        self._successes = 0
        self._failures = 0
        self._retries = 0
        self._attempts = 0
        self._errors_by_code: dict[str, int] = {}
        self._requests_by_node: dict[str, int] = {}

    def record_event(self, event_type: str, **fields: Any) -> None:
        with self._lock:
            if event_type == "request_start":
                self._requests += 1
            elif event_type == "attempt":
                self._attempts += 1
                node_id = fields.get("node_id")
                if node_id is not None:
                    key = str(node_id)
                    self._requests_by_node[key] = self._requests_by_node.get(key, 0) + 1
            elif event_type == "retry":
                self._retries += 1
            elif event_type == "result_success":
                self._successes += 1
            elif event_type == "result_failure":
                self._failures += 1
                code = fields.get("code")
                if code is not None:
                    key = str(code)
                    self._errors_by_code[key] = self._errors_by_code.get(key, 0) + 1

    def snapshot(self) -> ProxyStats:
        with self._lock:
            return ProxyStats(
                requests=self._requests,
                successes=self._successes,
                failures=self._failures,
                retries=self._retries,
                attempts=self._attempts,
                errors_by_code=dict(self._errors_by_code),
                requests_by_node=dict(self._requests_by_node),
            )
