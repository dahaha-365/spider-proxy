"""Domain policy matching, effective request settings and session affinity."""

from __future__ import annotations

import hashlib
from collections.abc import Mapping
from dataclasses import dataclass, field
from typing import Any
from urllib.parse import urlsplit

from .exceptions import ConfigError

STRATEGIES = (
    "auto",
    "round_robin",
    "random",
    "weighted_random",
    "lowest_latency",
    "highest_success_rate",
)


def normalize_hostname(hostname: str) -> str:
    if not hostname:
        return ""
    host = hostname.strip().lower()
    while host.endswith("."):
        host = host[:-1]
    return host


def hostname_from_url(url: str) -> str:
    try:
        parts = urlsplit(url)
    except ValueError:
        return ""
    return normalize_hostname(parts.hostname or "")


def match_policy(hostname: str, policies: list[dict[str, Any]]) -> dict[str, Any] | None:
    """Match a hostname against resolved policy entries.

    Exact matches take precedence over suffix matches; among suffix matches the
    longest domain wins; remaining ties keep the first policy in file order.
    The DNS label boundary is mandatory (`notexample.com` != `example.com`).
    """

    host = normalize_hostname(hostname)
    if not host:
        return None
    exact: dict[str, Any] | None = None
    best_suffix: dict[str, Any] | None = None
    best_suffix_len = -1
    for policy in policies:
        domain = normalize_hostname(str(policy.get("domain", "")))
        if not domain:
            continue
        mode = policy.get("match") or "suffix"
        if mode == "exact":
            if exact is None and host == domain:
                exact = policy
        elif mode == "suffix":
            if (host == domain or host.endswith("." + domain)) and len(domain) > best_suffix_len:
                best_suffix = policy
                best_suffix_len = len(domain)
        else:
            raise ConfigError(f"Unknown policy match mode: {mode}")
    if exact is not None:
        return exact
    return best_suffix


@dataclass
class EffectiveSettings:
    strategy: str
    timeout_ms: int
    max_retries: int
    affinity: bool
    preferred_regions: list[str] = field(default_factory=list)
    matched_policy: dict[str, Any] | None = None


def resolve_request_settings(
    policy_defaults: Mapping[str, Any],
    policies: list[dict[str, Any]],
    hostname: str,
    *,
    strategy: str | None = None,
    timeout_ms: int | None = None,
    max_retries: int | None = None,
    affinity: bool | None = None,
) -> EffectiveSettings:
    matched = match_policy(hostname, policies)
    eff_strategy = (
        strategy
        if strategy is not None
        else (matched.get("strategy") if matched is not None else None)
    )
    if eff_strategy is None:
        eff_strategy = policy_defaults.get("strategy", "auto")
    if eff_strategy not in STRATEGIES:
        raise ConfigError(f"Unknown strategy: {eff_strategy}")

    eff_timeout = (
        timeout_ms
        if timeout_ms is not None
        else (matched.get("timeoutMs") if matched is not None else None)
    )
    if eff_timeout is None:
        eff_timeout = policy_defaults.get("timeoutMs", 25000)
    eff_timeout = int(eff_timeout)

    eff_retries = (
        max_retries
        if max_retries is not None
        else (matched.get("maxRetries") if matched is not None else None)
    )
    if eff_retries is None:
        eff_retries = policy_defaults.get("maxRetries", 2)
    eff_retries = int(eff_retries)

    if affinity is not None:
        eff_affinity = bool(affinity)
    elif matched is not None and matched.get("affinity") is not None:
        eff_affinity = bool(matched.get("affinity"))
    else:
        eff_affinity = bool(policy_defaults.get("affinity", False))

    preferred: list[str] = []
    if matched is not None:
        preferred = list(matched.get("preferredRegions") or [])

    return EffectiveSettings(
        strategy=eff_strategy,
        timeout_ms=eff_timeout,
        max_retries=eff_retries,
        affinity=eff_affinity,
        preferred_regions=preferred,
        matched_policy=matched,
    )


def affinity_bucket(session_key: str, domain: str, policy_version: int, candidate_count: int) -> int:
    if candidate_count <= 0:
        raise ValueError("candidate_count must be positive")
    material = f"{session_key}\n{domain}\n{int(policy_version)}".encode()
    digest = hashlib.sha256(material).digest()
    value = int.from_bytes(digest[:4], "big")
    return value % candidate_count
