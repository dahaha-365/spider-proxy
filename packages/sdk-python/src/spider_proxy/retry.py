"""Unified retry decision table and backoff (protocol/scheduler/retry.md)."""

from __future__ import annotations

import math
import random
from collections.abc import Callable
from dataclasses import dataclass, field
from typing import Any

from .exceptions import ERROR_TABLE

DEFAULT_RETRYABLE_METHODS = ("GET", "HEAD", "OPTIONS")
DEFAULT_RETRYABLE_STATUSES = (408, 425, 429, 500, 502, 503, 504)


@dataclass
class RetryConfig:
    retryable_methods: list[str] = field(default_factory=lambda: list(DEFAULT_RETRYABLE_METHODS))
    retryable_statuses: list[int] = field(default_factory=lambda: list(DEFAULT_RETRYABLE_STATUSES))
    max_attempts: int = 3
    backoff_base_ms: int = 200
    backoff_max_ms: int = 3000
    jitter: bool = True

    @classmethod
    def from_dict(cls, data: dict[str, Any] | None) -> RetryConfig:
        d = data or {}
        return cls(
            retryable_methods=[str(m) for m in d.get("retryableMethods", list(DEFAULT_RETRYABLE_METHODS))],
            retryable_statuses=[int(s) for s in d.get("retryableStatuses", list(DEFAULT_RETRYABLE_STATUSES))],
            max_attempts=int(d.get("maxAttempts", 3)),
            backoff_base_ms=int(d.get("backoffBaseMs", 200)),
            backoff_max_ms=int(d.get("backoffMaxMs", 3000)),
            jitter=bool(d.get("jitter", True)),
        )


@dataclass
class RetryOutcome:
    kind: str = "success"
    code: str | None = None
    status: int | None = None

    @classmethod
    def from_value(cls, value: RetryOutcome | dict[str, Any]) -> RetryOutcome:
        if isinstance(value, cls):
            return value
        kind = str(value.get("kind", "success"))
        code = value.get("code")
        status = value.get("status")
        return cls(kind=kind, code=code, status=status)

    from_dict = from_value


def should_retry(
    method: str,
    outcome: RetryOutcome | dict[str, Any],
    attempt: int,
    max_attempts: int | None = None,
    idempotent: bool = False,
    deadline_exceeded: bool = False,
    config: RetryConfig | None = None,
) -> bool:
    cfg = config or RetryConfig()
    if max_attempts is None:
        max_attempts = cfg.max_attempts
    parsed = RetryOutcome.from_value(outcome)
    retryable_methods = {str(m).upper() for m in cfg.retryable_methods}
    secure_replay = str(method).upper() in retryable_methods or bool(idempotent)
    if attempt >= max_attempts:
        return False
    if deadline_exceeded:
        return False
    if parsed.kind == "gateway_error":
        info = ERROR_TABLE.get(parsed.code or "")
        if info is None:
            return False
        return secure_replay and info.retryable and info.can_retry
    if parsed.kind == "target_status":
        return secure_replay and parsed.status in cfg.retryable_statuses
    return False


def max_total_attempts(effective_max_retries: int, config: RetryConfig | None = None) -> int:
    cfg = config or RetryConfig()
    return min(1 + int(effective_max_retries), cfg.max_attempts)


def compute_backoff_ms(
    attempt: int,
    config: RetryConfig | None = None,
    *,
    rng: Callable[[], float] | None = None,
) -> int:
    cfg = config or RetryConfig()
    attempt = max(attempt, 1)
    base = min(cfg.backoff_max_ms, cfg.backoff_base_ms * (2 ** (attempt - 1)))
    if base <= 0:
        return 0
    if cfg.jitter:
        random_value = float(rng()) if rng is not None else random.random()
        return math.floor(random_value * base)
    return base
