"""Node health state machine and scoring (protocol/scheduler/health-state.md)."""

from __future__ import annotations

import math
from collections import deque
from dataclasses import dataclass
from typing import Any

from .models import ProxyNode

STATE_HEALTHY = "healthy"
STATE_DEGRADED = "degraded"
STATE_OPEN = "open"
STATE_HALF_OPEN = "half_open"
STATE_DISABLED = "disabled"

ELIGIBLE_STATES = frozenset({STATE_HEALTHY, STATE_DEGRADED, STATE_HALF_OPEN})


@dataclass
class SchedulerConfig:
    min_samples: int = 5
    sample_window: int = 100
    failure_threshold: float = 0.5
    cooldown_ms: int = 30000
    recovery_successes: int = 3
    target_latency_ms: float = 1000.0
    latency_alpha: float = 0.2
    beta_alpha: float = 1.0
    beta_beta: float = 1.0
    open_after_consecutive_failures: int = 3

    @classmethod
    def from_dict(cls, data: dict[str, Any] | None) -> SchedulerConfig:
        d = data or {}
        return cls(
            min_samples=int(d.get("minSamples", 5)),
            sample_window=int(d.get("sampleWindow", 100)),
            failure_threshold=float(d.get("failureThreshold", 0.5)),
            cooldown_ms=int(d.get("cooldownMs", 30000)),
            recovery_successes=int(d.get("recoverySuccesses", 3)),
            target_latency_ms=float(d.get("targetLatencyMs", 1000)),
            latency_alpha=float(d.get("latencyAlpha", 0.2)),
            beta_alpha=float(d.get("betaAlpha", 1)),
            beta_beta=float(d.get("betaBeta", 1)),
            open_after_consecutive_failures=int(d.get("openAfterConsecutiveFailures", 3)),
        )


@dataclass
class NodeHealth:
    node_id: str
    requests: int
    successes: int
    failures: int
    latency_ewma_ms: float
    success_rate: float
    consecutive_failures: int
    consecutive_successes: int
    state: str
    cooldown_until: int | None = None
    last_success_at: int | None = None
    last_failure_at: int | None = None

    def to_dict(self) -> dict[str, Any]:
        return {
            "nodeId": self.node_id,
            "requests": self.requests,
            "successes": self.successes,
            "failures": self.failures,
            "latencyEwmaMs": self.latency_ewma_ms,
            "successRate": self.success_rate,
            "consecutiveFailures": self.consecutive_failures,
            "consecutiveSuccesses": self.consecutive_successes,
            "state": self.state,
            "cooldownUntil": self.cooldown_until,
            "lastSuccessAt": self.last_success_at,
            "lastFailureAt": self.last_failure_at,
        }


class NodeHealthState:
    """Mutable in-memory health state for one gateway node."""

    def __init__(self, node: ProxyNode, config: SchedulerConfig) -> None:
        self.node_id = node.id
        self.endpoint = node.endpoint
        self.enabled = bool(node.enabled)
        self.weight = node.weight
        self.region = node.region
        self._config = config
        self._window: deque[bool] = deque(maxlen=max(1, int(config.sample_window)))
        self.requests = 0
        self.successes = 0
        self.failures = 0
        self.latency_ewma_ms = 0.0
        self.success_rate = 0.0
        self.consecutive_failures = 0
        self.consecutive_successes = 0
        self.state = STATE_HEALTHY if self.enabled else STATE_DISABLED
        self.cooldown_until: int | None = None
        self.last_success_at: int | None = None
        self.last_failure_at: int | None = None

    @property
    def id(self) -> str:
        return self.node_id

    @classmethod
    def from_metrics(
        cls,
        node: ProxyNode,
        config: SchedulerConfig,
        metrics: dict[str, Any],
    ) -> NodeHealthState:
        state = cls(node, config)

        def get(*names: str, default: Any = None) -> Any:
            for name in names:
                if name in metrics:
                    return metrics[name]
            return default

        state.requests = int(get("requests", default=0) or 0)
        state.successes = int(get("successes", default=0) or 0)
        state.failures = int(get("failures", default=0) or 0)
        latency = get("latencyEwmaMs", "latency_ewma_ms")
        if latency is not None:
            state.latency_ewma_ms = float(latency)
        total = min(int(config.sample_window), state.successes + state.failures)
        if total > 0:
            success_count = min(state.successes, total)
            failure_count = total - success_count
            for _ in range(success_count):
                state._window.append(True)
            for _ in range(failure_count):
                state._window.append(False)
            state._recompute_success_rate()
        success_rate = get("successRate", "success_rate")
        if success_rate is not None:
            state.success_rate = float(success_rate)
        state.consecutive_failures = int(
            get("consecutiveFailures", "consecutive_failures", default=0) or 0
        )
        state.consecutive_successes = int(
            get("consecutiveSuccesses", "consecutive_successes", default=0) or 0
        )
        st = get("state")
        if st is not None:
            state.state = str(st)
        cooldown = get("cooldownUntil", "cooldown_until")
        if cooldown is not None:
            state.cooldown_until = int(cooldown)
        last_success = get("lastSuccessAt", "last_success_at")
        if last_success is not None:
            state.last_success_at = int(last_success)
        last_failure = get("lastFailureAt", "last_failure_at")
        if last_failure is not None:
            state.last_failure_at = int(last_failure)
        return state

    def _recompute_success_rate(self) -> None:
        if not self._window:
            self.success_rate = 0.0
            return
        self.success_rate = sum(1 for value in self._window if value) / len(self._window)

    def has_enough_samples(self) -> bool:
        return self.requests >= self._config.min_samples

    def record_success(self, latency_ms: float, now: int) -> None:
        cfg = self._config
        self._window.append(True)
        self._recompute_success_rate()
        self.requests += 1
        self.successes += 1
        self.consecutive_failures = 0
        self.consecutive_successes += 1
        latency = float(latency_ms)
        if self.requests == 1:
            self.latency_ewma_ms = latency
        else:
            self.latency_ewma_ms = (
                (1.0 - cfg.latency_alpha) * self.latency_ewma_ms + cfg.latency_alpha * latency
            )
        self.last_success_at = int(now)
        if self.state == STATE_HALF_OPEN:
            self.state = STATE_HEALTHY
            self.cooldown_until = None
        elif (
            self.state == STATE_DEGRADED
            and len(self._window) >= cfg.min_samples
            and self.success_rate >= cfg.failure_threshold
            and self.consecutive_successes >= cfg.recovery_successes
        ):
            self.state = STATE_HEALTHY

    def record_failure(self, now: int) -> None:
        cfg = self._config
        self._window.append(False)
        self._recompute_success_rate()
        self.requests += 1
        self.failures += 1
        self.consecutive_failures += 1
        self.consecutive_successes = 0
        self.last_failure_at = int(now)
        if self.state == STATE_HALF_OPEN:
            self.state = STATE_OPEN
            self.cooldown_until = int(now) + cfg.cooldown_ms
        elif self.state in (STATE_HEALTHY, STATE_DEGRADED):
            if self.consecutive_failures >= cfg.open_after_consecutive_failures or (
                len(self._window) >= cfg.min_samples
                and self.success_rate < cfg.failure_threshold / 2.0
            ):
                self.state = STATE_OPEN
                self.cooldown_until = int(now) + cfg.cooldown_ms
            elif (
                len(self._window) >= cfg.min_samples
                and self.success_rate < cfg.failure_threshold
                and self.state == STATE_HEALTHY
            ):
                self.state = STATE_DEGRADED
        # open stays open, disabled stays disabled.

    def refresh(self, now: int) -> None:
        if (
            self.state == STATE_OPEN
            and self.cooldown_until is not None
            and int(now) >= self.cooldown_until
        ):
            self.state = STATE_HALF_OPEN

    def disable(self, now: int | None = None) -> None:
        del now
        self.state = STATE_DISABLED
        self.cooldown_until = None

    def score(self) -> float:
        cfg = self._config
        denominator = self.requests + cfg.beta_alpha + cfg.beta_beta
        s_component = (self.successes + cfg.beta_alpha) / denominator if denominator != 0 else 0.0
        latency = (
            self.latency_ewma_ms
            if self.latency_ewma_ms > 0
            else cfg.target_latency_ms
        )
        l_component = math.exp(-(latency / cfg.target_latency_ms))
        r_component = (
            min(1.0, self.consecutive_successes / cfg.recovery_successes)
            if cfg.recovery_successes > 0
            else 1.0
        )
        w_component = min(max(float(self.weight), 0.0), 100.0) / 100.0
        return (
            0.45 * s_component
            + 0.30 * l_component
            + 0.15 * r_component
            + 0.10 * w_component
        )

    def snapshot(self) -> NodeHealth:
        return NodeHealth(
            node_id=self.node_id,
            requests=self.requests,
            successes=self.successes,
            failures=self.failures,
            latency_ewma_ms=self.latency_ewma_ms,
            success_rate=self.success_rate,
            consecutive_failures=self.consecutive_failures,
            consecutive_successes=self.consecutive_successes,
            state=self.state,
            cooldown_until=self.cooldown_until,
            last_success_at=self.last_success_at,
            last_failure_at=self.last_failure_at,
        )
