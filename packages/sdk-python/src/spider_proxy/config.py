"""YAML configuration loading, validation and normalisation.

Defaults and the cross-language normalisation contract are defined in
docs/configuration.md and packages/protocol/schemas/config.schema.json.
"""

from __future__ import annotations

import copy
import os
from collections.abc import Mapping
from pathlib import Path
from typing import Any

import yaml

from .exceptions import ConfigError
from .models import ProxyNode
from .policy import STRATEGIES

DEFAULT_STRATEGY = "auto"

DEFAULT_SCHEDULER: dict[str, Any] = {
    "minSamples": 5,
    "sampleWindow": 100,
    "failureThreshold": 0.5,
    "cooldownMs": 30000,
    "recoverySuccesses": 3,
    "targetLatencyMs": 1000,
    "latencyAlpha": 0.2,
    "betaAlpha": 1,
    "betaBeta": 1,
    "openAfterConsecutiveFailures": 3,
}

DEFAULT_HEALTH: dict[str, Any] = {"activeProbe": False, "passiveTracking": True}

DEFAULT_RETRY: dict[str, Any] = {
    "retryableMethods": ["GET", "HEAD", "OPTIONS"],
    "retryableStatuses": [408, 425, 429, 500, 502, 503, 504],
    "maxAttempts": 3,
    "backoffBaseMs": 200,
    "backoffMaxMs": 3000,
    "jitter": True,
}

DEFAULT_LOGGING: dict[str, Any] = {
    "level": "INFO",
    "requestMetrics": True,
    "sensitiveHeaders": False,
}


def _fail(path: str, message: str) -> None:
    raise ConfigError(f"{path}: {message}")


def _is_int(value: Any) -> bool:
    return isinstance(value, int) and not isinstance(value, bool)


def _is_number(value: Any) -> bool:
    return isinstance(value, (int, float)) and not isinstance(value, bool)


def _mapping(value: Any, path: str) -> dict[str, Any]:
    if value is None:
        return {}
    if not isinstance(value, dict):
        _fail(path, "must be an object")
    return value


def _check_keys(raw: Mapping[str, Any], allowed: set[str], path: str, strict: bool) -> None:
    if not strict:
        return
    extra = sorted(set(raw.keys()) - allowed)
    if extra:
        _fail(path, f"unknown key(s): {', '.join(extra)}")


def _require_str(value: Any, path: str, *, non_empty: bool = True) -> str:
    if not isinstance(value, str):
        _fail(path, "must be a string")
    if non_empty and value.strip() == "":
        _fail(path, "must not be empty")
    return value


def _optional_bool(value: Any, path: str, default: bool) -> bool:
    if value is None:
        return default
    if not isinstance(value, bool):
        _fail(path, "must be a boolean")
    return value


def _optional_int(
    value: Any,
    path: str,
    default: int | None,
    *,
    minimum: int | None = None,
    maximum: int | None = None,
) -> int | None:
    if value is None:
        return default
    if not _is_int(value):
        _fail(path, "must be an integer")
    if minimum is not None and value < minimum:
        _fail(path, f"must be >= {minimum}")
    if maximum is not None and value > maximum:
        _fail(path, f"must be <= {maximum}")
    return value


def _optional_number(
    value: Any,
    path: str,
    default: float | None,
    *,
    minimum: float | None = None,
    maximum: float | None = None,
    exclusive_minimum: float | None = None,
) -> int | float | None:
    if value is None:
        return default
    if not _is_number(value):
        _fail(path, "must be a number")
    if minimum is not None and value < minimum:
        _fail(path, f"must be >= {minimum}")
    if maximum is not None and value > maximum:
        _fail(path, f"must be <= {maximum}")
    if exclusive_minimum is not None and value <= exclusive_minimum:
        _fail(path, f"must be > {exclusive_minimum}")
    return value


def _validate_strategy(value: Any, path: str) -> str:
    if not isinstance(value, str):
        _fail(path, "must be a string")
    if value not in STRATEGIES:
        _fail(path, f"unknown strategy {value!r}")
    return value


def _normalize_client(raw: Any, strict: bool) -> dict[str, Any]:
    data = _mapping(raw, "client")
    _check_keys(
        data,
        {"timeoutMs", "maxRetries", "strict", "strategy", "concurrency"},
        "client",
        strict,
    )
    timeout = _optional_int(data.get("timeoutMs"), "client.timeoutMs", 25000, minimum=100)
    max_retries = _optional_int(data.get("maxRetries"), "client.maxRetries", 2, minimum=0)
    strategy_raw = data.get("strategy", DEFAULT_STRATEGY)
    strategy = _validate_strategy(strategy_raw, "client.strategy")
    concurrency_raw = _mapping(data.get("concurrency"), "client.concurrency")
    _check_keys(concurrency_raw, {"maxGlobal", "maxPerNode"}, "client.concurrency", strict)
    max_global = _optional_int(
        concurrency_raw.get("maxGlobal"), "client.concurrency.maxGlobal", 20, minimum=1
    )
    max_per_node = _optional_int(
        concurrency_raw.get("maxPerNode"), "client.concurrency.maxPerNode", 5, minimum=1
    )
    return {
        "timeoutMs": timeout,
        "maxRetries": max_retries,
        "strict": strict,
        "strategy": strategy,
        "concurrency": {"maxGlobal": max_global, "maxPerNode": max_per_node},
    }


def _normalize_auth(raw: Any, key_id_override: str | None, strict: bool) -> dict[str, Any]:
    data = _mapping(raw, "auth")
    _check_keys(data, {"keyId", "secretEnv", "secret"}, "auth", strict)
    key_id = key_id_override if key_id_override is not None else data.get("keyId")
    if key_id is None:
        _fail("auth.keyId", "is required")
    key_id = _require_str(key_id, "auth.keyId")
    secret_env = data.get("secretEnv", "SPIDER_PROXY_SECRET")
    if secret_env is None:
        secret_env = "SPIDER_PROXY_SECRET"
    secret_env = _require_str(secret_env, "auth.secretEnv")
    secret_raw = data.get("secret")
    if secret_raw is not None and not isinstance(secret_raw, str):
        _fail("auth.secret", "must be a string")
    return {"keyId": key_id, "secretEnv": secret_env, "secret": secret_raw}


def _normalize_scheduler(raw: Any, strict: bool) -> dict[str, Any]:
    data = _mapping(raw, "scheduler")
    _check_keys(data, set(DEFAULT_SCHEDULER.keys()), "scheduler", strict)
    return {
        "minSamples": _optional_int(
            data.get("minSamples"), "scheduler.minSamples", 5, minimum=1
        ),
        "sampleWindow": _optional_int(
            data.get("sampleWindow"), "scheduler.sampleWindow", 100, minimum=1
        ),
        "failureThreshold": _optional_number(
            data.get("failureThreshold"),
            "scheduler.failureThreshold",
            0.5,
            minimum=0,
            maximum=1,
        ),
        "cooldownMs": _optional_int(
            data.get("cooldownMs"), "scheduler.cooldownMs", 30000, minimum=0
        ),
        "recoverySuccesses": _optional_int(
            data.get("recoverySuccesses"), "scheduler.recoverySuccesses", 3, minimum=1
        ),
        "targetLatencyMs": _optional_number(
            data.get("targetLatencyMs"),
            "scheduler.targetLatencyMs",
            1000,
            exclusive_minimum=0,
        ),
        "latencyAlpha": _optional_number(
            data.get("latencyAlpha"),
            "scheduler.latencyAlpha",
            0.2,
            exclusive_minimum=0,
            maximum=1,
        ),
        "betaAlpha": _optional_number(
            data.get("betaAlpha"), "scheduler.betaAlpha", 1, minimum=0
        ),
        "betaBeta": _optional_number(
            data.get("betaBeta"), "scheduler.betaBeta", 1, minimum=0
        ),
        "openAfterConsecutiveFailures": _optional_int(
            data.get("openAfterConsecutiveFailures"),
            "scheduler.openAfterConsecutiveFailures",
            3,
            minimum=1,
        ),
    }


def _normalize_health(raw: Any, strict: bool) -> dict[str, Any]:
    data = _mapping(raw, "health")
    _check_keys(data, set(DEFAULT_HEALTH.keys()), "health", strict)
    return {
        "activeProbe": _optional_bool(
            data.get("activeProbe"), "health.activeProbe", False
        ),
        "passiveTracking": _optional_bool(
            data.get("passiveTracking"), "health.passiveTracking", True
        ),
    }


def _normalize_retry(raw: Any, strict: bool) -> dict[str, Any]:
    data = _mapping(raw, "retry")
    _check_keys(data, set(DEFAULT_RETRY.keys()), "retry", strict)
    methods_raw = data.get("retryableMethods", list(DEFAULT_RETRY["retryableMethods"]))
    if not isinstance(methods_raw, list) or not all(isinstance(m, str) for m in methods_raw):
        _fail("retry.retryableMethods", "must be an array of strings")
    statuses_raw = data.get("retryableStatuses", list(DEFAULT_RETRY["retryableStatuses"]))
    if not isinstance(statuses_raw, list) or not all(_is_int(s) for s in statuses_raw):
        _fail("retry.retryableStatuses", "must be an array of integers")
    return {
        "retryableMethods": list(methods_raw),
        "retryableStatuses": list(statuses_raw),
        "maxAttempts": _optional_int(
            data.get("maxAttempts"), "retry.maxAttempts", 3, minimum=1
        ),
        "backoffBaseMs": _optional_int(
            data.get("backoffBaseMs"), "retry.backoffBaseMs", 200, minimum=0
        ),
        "backoffMaxMs": _optional_int(
            data.get("backoffMaxMs"), "retry.backoffMaxMs", 3000, minimum=0
        ),
        "jitter": _optional_bool(data.get("jitter"), "retry.jitter", True),
    }


def _normalize_logging(raw: Any, strict: bool) -> dict[str, Any]:
    data = _mapping(raw, "logging")
    _check_keys(data, set(DEFAULT_LOGGING.keys()), "logging", strict)
    level = data.get("level", "INFO")
    if not isinstance(level, str):
        _fail("logging.level", "must be a string")
    return {
        "level": level,
        "requestMetrics": _optional_bool(
            data.get("requestMetrics"), "logging.requestMetrics", True
        ),
        "sensitiveHeaders": _optional_bool(
            data.get("sensitiveHeaders"), "logging.sensitiveHeaders", False
        ),
    }


def normalize_nodes_data(raw: Any, strict: bool, path: str = "nodes") -> list[dict[str, Any]]:
    data = _mapping(raw, path)
    _check_keys(data, {"version", "nodes"}, path, strict)
    version = data.get("version")
    if not _is_int(version) or version != 1:
        _fail(f"{path}.version", "must equal 1")
    nodes_raw = data.get("nodes")
    if not isinstance(nodes_raw, list):
        _fail(f"{path}.nodes", "must be an array")
    out: list[dict[str, Any]] = []
    seen: set[str] = set()
    for index, entry in enumerate(nodes_raw):
        entry_path = f"{path}.nodes[{index}]"
        node = _mapping(entry, entry_path)
        _check_keys(
            node,
            {"id", "region", "endpoint", "enabled", "weight"},
            entry_path,
            strict,
        )
        if "id" not in node:
            _fail(f"{entry_path}.id", "is required")
        node_id = _require_str(node.get("id"), f"{entry_path}.id")
        if node_id in seen:
            _fail(f"{entry_path}.id", f"duplicate node id {node_id!r}")
        seen.add(node_id)
        if "endpoint" not in node:
            _fail(f"{entry_path}.endpoint", "is required")
        endpoint = _require_str(node.get("endpoint"), f"{entry_path}.endpoint")
        if not endpoint.startswith(("http://", "https://")):
            _fail(f"{entry_path}.endpoint", "must start with http:// or https://")
        region = node.get("region")
        if region is not None and not isinstance(region, str):
            _fail(f"{entry_path}.region", "must be a string or null")
        enabled = _optional_bool(node.get("enabled"), f"{entry_path}.enabled", True)
        weight = _optional_number(
            node.get("weight"), f"{entry_path}.weight", 100, minimum=0, maximum=1000
        )
        out.append(
            {
                "id": node_id,
                "region": region,
                "endpoint": endpoint,
                "enabled": enabled,
                "weight": weight,
            }
        )
    return out


def normalize_policies_data(
    raw: Any,
    client_cfg: Mapping[str, Any],
    strict: bool,
    path: str = "policies",
) -> tuple[dict[str, Any], list[dict[str, Any]], int]:
    data = _mapping(raw, path)
    _check_keys(data, {"version", "defaults", "policies"}, path, strict)
    version = data.get("version", 1)
    if not _is_int(version) or version != 1:
        _fail(f"{path}.version", "must equal 1")
    defaults = _mapping(data.get("defaults"), f"{path}.defaults")
    _check_keys(
        defaults,
        {"strategy", "timeoutMs", "maxRetries", "affinity"},
        f"{path}.defaults",
        strict,
    )
    defaults_strategy = (
        _validate_strategy(defaults["strategy"], f"{path}.defaults.strategy")
        if defaults.get("strategy") is not None
        else None
    )
    defaults_timeout = _optional_int(
        defaults.get("timeoutMs"),
        f"{path}.defaults.timeoutMs",
        None,
        minimum=1000,
        maximum=24000,
    )
    defaults_max_retries = _optional_int(
        defaults.get("maxRetries"),
        f"{path}.defaults.maxRetries",
        None,
        minimum=0,
        maximum=10,
    )
    defaults_affinity = (
        _optional_bool(defaults.get("affinity"), f"{path}.defaults.affinity", False)
        if defaults.get("affinity") is not None
        else None
    )
    policy_defaults = {
        "strategy": defaults_strategy if defaults_strategy is not None else client_cfg["strategy"],
        "timeoutMs": (
            defaults_timeout if defaults_timeout is not None else client_cfg["timeoutMs"]
        ),
        "maxRetries": (
            defaults_max_retries
            if defaults_max_retries is not None
            else client_cfg["maxRetries"]
        ),
        "affinity": defaults_affinity if defaults_affinity is not None else False,
    }

    entries = data.get("policies")
    if entries is None:
        entries = []
    if not isinstance(entries, list):
        _fail(f"{path}.policies", "must be an array")
    resolved: list[dict[str, Any]] = []
    for index, raw_entry in enumerate(entries):
        entry_path = f"{path}.policies[{index}]"
        entry = _mapping(raw_entry, entry_path)
        _check_keys(
            entry,
            {
                "domain",
                "match",
                "strategy",
                "timeoutMs",
                "maxRetries",
                "affinity",
                "preferredRegions",
            },
            entry_path,
            strict,
        )
        if "domain" not in entry:
            _fail(f"{entry_path}.domain", "is required")
        domain = _require_str(entry.get("domain"), f"{entry_path}.domain")
        match = entry.get("match", "suffix")
        if match not in ("exact", "suffix"):
            _fail(f"{entry_path}.match", "must be exact or suffix")
        strategy = (
            _validate_strategy(entry["strategy"], f"{entry_path}.strategy")
            if entry.get("strategy") is not None
            else policy_defaults["strategy"]
        )
        timeout_ms = (
            _optional_int(
                entry.get("timeoutMs"),
                f"{entry_path}.timeoutMs",
                None,
                minimum=1000,
                maximum=24000,
            )
            if entry.get("timeoutMs") is not None
            else policy_defaults["timeoutMs"]
        )
        max_retries = (
            _optional_int(
                entry.get("maxRetries"),
                f"{entry_path}.maxRetries",
                None,
                minimum=0,
                maximum=10,
            )
            if entry.get("maxRetries") is not None
            else policy_defaults["maxRetries"]
        )
        affinity = (
            _optional_bool(entry.get("affinity"), f"{entry_path}.affinity", False)
            if entry.get("affinity") is not None
            else policy_defaults["affinity"]
        )
        preferred = entry.get("preferredRegions", [])
        if preferred is None:
            preferred = []
        if not isinstance(preferred, list) or not all(isinstance(r, str) for r in preferred):
            _fail(f"{entry_path}.preferredRegions", "must be an array of strings")
        resolved.append(
            {
                "domain": domain,
                "match": match,
                "strategy": strategy,
                "timeoutMs": timeout_ms,
                "maxRetries": max_retries,
                "affinity": affinity,
                "preferredRegions": list(preferred),
            }
        )
    return policy_defaults, resolved, version


class Config:
    """Normalised SDK configuration."""

    def __init__(
        self,
        *,
        config: dict[str, Any],
        nodes: list[ProxyNode],
        policy_defaults: dict[str, Any],
        policies: list[dict[str, Any]],
        policy_version: int,
        secret: str | None,
        base_dir: Path | None,
    ) -> None:
        self.config = config
        self.nodes = nodes
        self.policy_defaults = policy_defaults
        self.policies = policies
        self.policy_version = policy_version
        self.secret = secret
        self.base_dir = base_dir

    @property
    def key_id(self) -> str:
        return self.config["auth"]["keyId"]

    @property
    def secret_env(self) -> str:
        return self.config["auth"]["secretEnv"]

    def to_dict(self) -> dict[str, Any]:
        return copy.deepcopy(self.config)

    def to_contract_dict(self) -> dict[str, Any]:
        return {
            "config": copy.deepcopy(self.config),
            "nodes": [node.to_dict() for node in self.nodes],
            "policyDefaults": copy.deepcopy(self.policy_defaults),
            "policies": copy.deepcopy(self.policies),
        }


def _read_yaml_file(path: Path, label: str) -> Any:
    try:
        text = path.read_text(encoding="utf-8")
    except FileNotFoundError:
        raise ConfigError(f"{label} file not found: {path}") from None
    except OSError as exc:
        raise ConfigError(f"Unable to read {label} file {path}: {exc}") from None
    try:
        return yaml.safe_load(text)
    except yaml.YAMLError as exc:
        raise ConfigError(f"Invalid YAML in {label} file {path}: {exc}") from None


def load_config(
    config_file: str | Path | None = None,
    *,
    data: dict[str, Any] | None = None,
    base_dir: str | Path | None = None,
    nodes: Any = None,
    policies: Any = None,
    secret: str | None = None,
    key_id: str | None = None,
    strict: bool | None = None,
) -> Config:
    if config_file is not None and data is not None:
        raise ConfigError("Provide either config_file or data, not both")

    resolved_base_dir: Path | None
    if config_file is not None:
        path = Path(config_file).expanduser()
        resolved_base_dir = path.parent
        raw_main = _read_yaml_file(path, "config")
        if raw_main is None:
            raw_main = {}
        if not isinstance(raw_main, dict):
            raise ConfigError("config: root must be an object")
        main = raw_main
    elif data is not None:
        if not isinstance(data, dict):
            raise ConfigError("config: root must be an object")
        main = data
        resolved_base_dir = Path(base_dir) if base_dir is not None else Path.cwd()
    else:
        main = {
            "version": 1,
            "auth": {"keyId": key_id if key_id is not None else "default"},
        }
        resolved_base_dir = Path(base_dir) if base_dir is not None else Path.cwd()

    # Determine strictness from client.strict (unless explicitly overridden).
    raw_client = main.get("client")
    if raw_client is not None and not isinstance(raw_client, dict):
        raise ConfigError("client: must be an object")
    if strict is not None:
        effective_strict = bool(strict)
    else:
        raw_strict = (raw_client or {}).get("strict", True)
        if not isinstance(raw_strict, bool):
            raise ConfigError("client.strict: must be a boolean")
        effective_strict = raw_strict

    _check_keys(
        main,
        {
            "version",
            "client",
            "auth",
            "nodesFile",
            "policiesFile",
            "scheduler",
            "health",
            "retry",
            "logging",
        },
        "config",
        effective_strict,
    )
    version = main.get("version")
    if not _is_int(version) or version != 1:
        raise ConfigError("config.version: must equal 1")

    client_cfg = _normalize_client(raw_client, effective_strict)
    auth_cfg = _normalize_auth(main.get("auth"), key_id, effective_strict)
    scheduler_cfg = _normalize_scheduler(main.get("scheduler"), effective_strict)
    health_cfg = _normalize_health(main.get("health"), effective_strict)
    retry_cfg = _normalize_retry(main.get("retry"), effective_strict)
    logging_cfg = _normalize_logging(main.get("logging"), effective_strict)

    nodes_file = main.get("nodesFile")
    if nodes_file is not None:
        if not isinstance(nodes_file, str):
            raise ConfigError("nodesFile: must be a string")
        if nodes_file == "":
            nodes_file = None
    policies_file = main.get("policiesFile")
    if policies_file is not None:
        if not isinstance(policies_file, str):
            raise ConfigError("policiesFile: must be a string")
        if policies_file == "":
            policies_file = None

    # Nodes.
    nodes_source: Any = None
    if nodes is not None:
        if isinstance(nodes, list):
            nodes_source = {
                "version": 1,
                "nodes": [
                    node.to_dict() if isinstance(node, ProxyNode) else node
                    for node in nodes
                ],
            }
        else:
            nodes_source = nodes
    elif nodes_file is not None:
        node_path = Path(nodes_file)
        if not node_path.is_absolute():
            node_path = (resolved_base_dir or Path.cwd()) / node_path
        loaded_nodes = _read_yaml_file(node_path, "nodes")
        nodes_source = loaded_nodes if loaded_nodes is not None else {}
    if nodes_source is not None:
        normalized_nodes = normalize_nodes_data(nodes_source, effective_strict)
    else:
        normalized_nodes = []
    node_models = [ProxyNode.from_dict(item) for item in normalized_nodes]

    # Policies.
    policies_source: Any = None
    if policies is not None:
        if isinstance(policies, list):
            policies_source = {"version": 1, "defaults": {}, "policies": policies}
        else:
            policies_source = policies
    elif policies_file is not None:
        policy_path = Path(policies_file)
        if not policy_path.is_absolute():
            policy_path = (resolved_base_dir or Path.cwd()) / policy_path
        loaded_policies = _read_yaml_file(policy_path, "policies")
        policies_source = loaded_policies if loaded_policies is not None else {}
    if policies_source is not None:
        policy_defaults, resolved_policies, policy_version = normalize_policies_data(
            policies_source, client_cfg, effective_strict
        )
    else:
        policy_defaults = {
            "strategy": client_cfg["strategy"],
            "timeoutMs": client_cfg["timeoutMs"],
            "maxRetries": client_cfg["maxRetries"],
            "affinity": False,
        }
        resolved_policies = []
        policy_version = 1

    # Resolve the runtime secret without mutating the normalised output.
    literal_secret = auth_cfg["secret"]
    if secret is not None:
        resolved_secret: str | None = secret
    elif literal_secret is not None:
        resolved_secret = literal_secret
    else:
        resolved_secret = os.environ.get(auth_cfg["secretEnv"])
    if resolved_secret == "":
        resolved_secret = None

    normalized_config = {
        "version": 1,
        "client": client_cfg,
        "auth": auth_cfg,
        "nodesFile": nodes_file,
        "policiesFile": policies_file,
        "scheduler": scheduler_cfg,
        "health": health_cfg,
        "retry": retry_cfg,
        "logging": logging_cfg,
    }
    return Config(
        config=normalized_config,
        nodes=node_models,
        policy_defaults=policy_defaults,
        policies=resolved_policies,
        policy_version=policy_version,
        secret=resolved_secret,
        base_dir=resolved_base_dir,
    )
