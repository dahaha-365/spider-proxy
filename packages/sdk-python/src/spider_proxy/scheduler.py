"""Deterministic node scheduling (protocol/scheduler/scoring.md)."""

from __future__ import annotations

import math
import random
import threading
from collections.abc import Callable, Iterable

from .exceptions import ConfigError, NoHealthyNodesError
from .health import (
    ELIGIBLE_STATES,
    NodeHealth,
    NodeHealthState,
    SchedulerConfig,
)
from .models import ProxyNode
from .policy import STRATEGIES, affinity_bucket


def _id_key(node_id: str) -> bytes:
    return node_id.encode("utf-8")


class Scheduler:
    def __init__(
        self,
        nodes: Iterable[ProxyNode],
        config: SchedulerConfig | None = None,
        *,
        rng: Callable[[], float] | None = None,
    ) -> None:
        self.config = config or SchedulerConfig()
        self._rng: Callable[[], float] = rng or random.random
        self._states: dict[str, NodeHealthState] = {
            node.id: NodeHealthState(node, self.config) for node in nodes
        }
        self._order = sorted(self._states.keys(), key=_id_key)
        self._cursor = 0
        self._lock = threading.RLock()

    @classmethod
    def from_states(
        cls,
        states: Iterable[NodeHealthState],
        config: SchedulerConfig | None = None,
        *,
        rng: Callable[[], float] | None = None,
    ) -> Scheduler:
        obj = cls.__new__(cls)
        obj.config = config or SchedulerConfig()
        obj._rng = rng or random.random
        obj._states = {state.node_id: state for state in states}
        obj._order = sorted(obj._states.keys(), key=_id_key)
        obj._cursor = 0
        obj._lock = threading.RLock()
        return obj

    def state(self, node_id: str) -> NodeHealthState:
        return self._states[node_id]

    def refresh(self, now: int) -> None:
        with self._lock:
            for node_id in self._order:
                self._states[node_id].refresh(now)

    def record_success(self, node_id: str, latency_ms: float, now: int) -> None:
        with self._lock:
            state = self._states.get(node_id)
            if state is None:
                return
            state.record_success(latency_ms, now)

    def record_failure(self, node_id: str, now: int) -> None:
        with self._lock:
            state = self._states.get(node_id)
            if state is None:
                return
            state.record_failure(now)

    def health(self) -> list[NodeHealth]:
        with self._lock:
            return [self._states[node_id].snapshot() for node_id in self._order]

    def score(self, state: NodeHealthState) -> float:
        return state.score()

    def eligible(
        self,
        *,
        region: str | None = None,
        preferred_regions: Iterable[str] | None = None,
        exclude: Iterable[str] | None = None,
    ) -> list[NodeHealthState]:
        """Return eligible candidate states ordered by node id (UTF-8 byte-wise).

        Callers normally call refresh(now) first. Eligibility requires the node
        to be enabled, weight > 0 and in healthy/degraded/half_open state; an
        explicit region then narrows the eligible set, followed by preferred
        regions (falling back to all remaining eligible nodes).
        """

        with self._lock:
            excluded = set(exclude) if exclude else set()
            candidates = [
                self._states[node_id]
                for node_id in self._order
                if self._states[node_id].enabled
                and self._states[node_id].weight > 0
                and self._states[node_id].state in ELIGIBLE_STATES
                and node_id not in excluded
            ]
            if region is not None:
                candidates = [state for state in candidates if state.region == region]
            if preferred_regions:
                preferred_set = set(preferred_regions)
                preferred = [
                    state for state in candidates if state.region in preferred_set
                ]
                if preferred:
                    candidates = preferred
            return candidates

    def select(
        self,
        strategy: str = "auto",
        *,
        region: str | None = None,
        preferred_regions: Iterable[str] | None = None,
        session_key: str | None = None,
        affinity: bool = False,
        domain: str | None = None,
        policy_version: int = 1,
        now: int | None = None,
        exclude: Iterable[str] | None = None,
    ) -> NodeHealthState:
        if strategy not in STRATEGIES:
            raise ConfigError(f"Unknown strategy: {strategy}")
        with self._lock:
            if now is not None:
                self.refresh(now)
            exclude_set = set(exclude) if exclude else None
            candidates = self.eligible(
                region=region,
                preferred_regions=preferred_regions,
                exclude=exclude_set,
            )
            if not candidates and exclude_set:
                # Retry: reuse the failed node only when no alternative exists.
                candidates = self.eligible(
                    region=region,
                    preferred_regions=preferred_regions,
                    exclude=None,
                )
            if not candidates:
                raise NoHealthyNodesError("No healthy gateway nodes are available")
            if affinity and session_key:
                bucket = affinity_bucket(
                    session_key, domain or "", policy_version, len(candidates)
                )
                return candidates[bucket]
            return self._select_strategy(strategy, candidates)

    def _select_strategy(
        self, strategy: str, candidates: list[NodeHealthState]
    ) -> NodeHealthState:
        count = len(candidates)
        if strategy == "round_robin":
            index = self._cursor % count
            self._cursor += 1
            return candidates[index]
        if strategy == "random":
            value = float(self._rng())
            index = math.floor(value * count)
            index = max(0, min(index, count - 1))
            return candidates[index]
        if strategy == "weighted_random":
            total = sum(float(candidate.weight) for candidate in candidates)
            if total <= 0:
                return candidates[0]
            threshold = float(self._rng()) * total
            cumulative = 0.0
            for candidate in candidates:
                cumulative += float(candidate.weight)
                if threshold < cumulative:
                    return candidate
            return candidates[-1]
        if strategy == "lowest_latency":
            enough = [c for c in candidates if c.has_enough_samples()]
            if enough:
                return min(
                    enough,
                    key=lambda c: (
                        c.latency_ewma_ms,
                        -float(c.weight),
                        _id_key(c.node_id),
                    ),
                )
            return min(
                candidates,
                key=lambda c: (-float(c.weight), _id_key(c.node_id)),
            )
        if strategy == "highest_success_rate":
            enough = [c for c in candidates if c.has_enough_samples()]
            if enough:
                return min(
                    enough,
                    key=lambda c: (
                        -c.success_rate,
                        c.latency_ewma_ms,
                        -float(c.weight),
                        _id_key(c.node_id),
                    ),
                )
            return min(
                candidates,
                key=lambda c: (-float(c.weight), _id_key(c.node_id)),
            )
        if strategy == "auto":
            enough = [c for c in candidates if c.has_enough_samples()]
            if enough:
                return min(
                    enough,
                    key=lambda c: (-self.score(c), _id_key(c.node_id)),
                )
            return min(
                candidates,
                key=lambda c: (-float(c.weight), _id_key(c.node_id)),
            )
        raise ConfigError(f"Unknown strategy: {strategy}")
