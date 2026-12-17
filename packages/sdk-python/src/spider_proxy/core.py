"""Shared request building, gateway response parsing and client base."""

from __future__ import annotations

import base64
import contextlib
import json as _json
import logging
import math
import os
import random
import secrets
import time
from collections.abc import Callable, Mapping
from dataclasses import dataclass
from pathlib import Path
from typing import Any
from urllib.parse import urlencode, urlsplit, urlunsplit

from .config import Config, load_config
from .exceptions import (
    HEALTH_NEUTRAL_CODES,
    ConfigError,
    InvalidRequestError,
    SpiderProxyError,
    exception_for_code,
)
from .health import SchedulerConfig
from .metrics import InMemoryMetrics
from .models import Headers, ProxyNode, ProxyResponse
from .policy import (
    STRATEGIES,
    EffectiveSettings,
    hostname_from_url,
    resolve_request_settings,
)
from .retry import (
    RetryConfig,
    RetryOutcome,
    compute_backoff_ms,
    max_total_attempts,
    should_retry,
)
from .scheduler import Scheduler
from .signer import build_auth_headers
from .transport import TransportRequest, TransportResponse

GATEWAY_PATH = "/v1/proxy"
SUPPORTED_METHODS = ("GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS")
MIN_TIMEOUT_MS = 1000
MAX_TIMEOUT_MS = 24000
MAX_REDIRECTS_LIMIT = 5
MAX_RESPONSE_BYTES_LIMIT = 4_194_304
DEFAULT_FOLLOW_REDIRECTS = True
DEFAULT_MAX_REDIRECTS = 5
DEFAULT_MAX_RESPONSE_BYTES = 4_194_304
MAX_URL_LENGTH = 8192


def now_ms() -> int:
    return int(time.time() * 1000)


@dataclass
class ProxyRequestInput:
    method: str
    url: str
    headers: dict[str, str]
    body_bytes: bytes | None
    region: str | None = None
    strategy: str | None = None
    session_key: str | None = None
    timeout_ms: int | None = None
    max_retries: int | None = None
    idempotent: bool = False
    follow_redirects: bool | None = None
    max_redirects: int | None = None
    max_response_bytes: int | None = None
    affinity: bool | None = None


def validate_method(method: str) -> str:
    if not isinstance(method, str):
        raise InvalidRequestError(
            "HTTP method must be a string", code="UNSUPPORTED_METHOD"
        )
    upper = method.upper()
    if upper not in SUPPORTED_METHODS:
        raise InvalidRequestError(
            f"Unsupported HTTP method: {method}", code="UNSUPPORTED_METHOD"
        )
    return upper


def validate_url(url: str) -> str:
    if not isinstance(url, str) or not url or len(url) > MAX_URL_LENGTH:
        raise InvalidRequestError(
            "URL must be a non-empty string of at most 8192 characters",
            code="INVALID_URL",
        )
    try:
        parts = urlsplit(url)
        hostname = parts.hostname
    except ValueError:
        raise InvalidRequestError("Invalid URL", code="INVALID_URL") from None
    if parts.scheme not in ("http", "https") or not hostname:
        raise InvalidRequestError(
            "URL must be an absolute http(s) URL", code="INVALID_URL"
        )
    return url


def normalize_headers(headers: Any = None) -> dict[str, str]:
    if headers is None:
        return {}
    out: dict[str, str] = {}
    if isinstance(headers, Headers):
        pairs = headers.multi_items()
    elif isinstance(headers, Mapping):
        pairs = list(headers.items())
    else:
        pairs = list(headers)
    for key, value in pairs:
        if value is None:
            continue
        if isinstance(value, (list, tuple)):
            rendered = ", ".join(str(item) for item in value)
        else:
            rendered = str(value)
        out[str(key).lower()] = rendered
    return out


def apply_params(url: str, params: Any) -> str:
    if params is None:
        return url
    if isinstance(params, str):
        encoded = params.lstrip("?")
    elif isinstance(params, (bytes, bytearray)):
        encoded = bytes(params).decode("utf-8").lstrip("?")
    elif isinstance(params, Mapping):
        filtered = {k: v for k, v in params.items() if v is not None}
        encoded = urlencode(filtered, doseq=True)
    elif isinstance(params, (list, tuple)):
        encoded = urlencode(list(params), doseq=True)
    else:
        raise InvalidRequestError(
            "params must be a mapping, sequence of pairs or string",
            code="INVALID_REQUEST",
        )
    if not encoded:
        return url
    parts = urlsplit(url)
    query = parts.query
    new_query = f"{query}&{encoded}" if query else encoded
    return urlunsplit((parts.scheme, parts.netloc, parts.path, new_query, parts.fragment))


def _to_bytes(value: Any) -> bytes:
    if isinstance(value, (bytes, bytearray, memoryview)):
        return bytes(value)
    return str(value).encode("utf-8")


def build_request_body(
    *,
    headers: Any = None,
    body: Any = None,
    content: Any = None,
    json_value: Any = None,
) -> tuple[bytes | None, dict[str, str]]:
    out_headers = normalize_headers(headers)
    raw: bytes | None = None
    if json_value is not None:
        raw = _json.dumps(
            json_value, separators=(",", ":"), ensure_ascii=False
        ).encode("utf-8")
        if "content-type" not in out_headers:
            out_headers["content-type"] = "application/json"
    elif content is not None:
        raw = _to_bytes(content)
    elif body is not None:
        if isinstance(body, (dict, list)):
            raw = _json.dumps(
                body, separators=(",", ":"), ensure_ascii=False
            ).encode("utf-8")
            if "content-type" not in out_headers:
                out_headers["content-type"] = "application/json"
        else:
            raw = _to_bytes(body)
    if raw is not None and len(raw) == 0:
        raw = None
    return raw, out_headers


def clamp_options(
    *,
    timeout_ms: Any,
    follow_redirects: Any = None,
    max_redirects: Any = None,
    max_response_bytes: Any = None,
) -> dict[str, Any]:
    try:
        timeout_number = float(timeout_ms)
    except (TypeError, ValueError):
        raise InvalidRequestError(
            "timeoutMs must be a number", code="INVALID_REQUEST"
        ) from None
    timeout_int = math.floor(timeout_number)
    timeout_int = max(MIN_TIMEOUT_MS, min(MAX_TIMEOUT_MS, timeout_int))
    follow = DEFAULT_FOLLOW_REDIRECTS if follow_redirects is None else bool(follow_redirects)
    try:
        redirects = DEFAULT_MAX_REDIRECTS if max_redirects is None else int(max_redirects)
    except (TypeError, ValueError):
        raise InvalidRequestError(
            "maxRedirects must be an integer", code="INVALID_REQUEST"
        ) from None
    redirects = max(0, min(MAX_REDIRECTS_LIMIT, redirects))
    try:
        max_bytes = (
            DEFAULT_MAX_RESPONSE_BYTES
            if max_response_bytes is None
            else int(max_response_bytes)
        )
    except (TypeError, ValueError):
        raise InvalidRequestError(
            "maxResponseBytes must be an integer", code="INVALID_REQUEST"
        ) from None
    max_bytes = max(1, min(MAX_RESPONSE_BYTES_LIMIT, max_bytes))
    return {
        "timeoutMs": timeout_int,
        "followRedirects": follow,
        "maxRedirects": redirects,
        "maxResponseBytes": max_bytes,
    }


def serialize_request_payload(
    *,
    url: str,
    method: str,
    headers: Mapping[str, str],
    body_bytes: bytes | None,
    options: Mapping[str, Any],
) -> bytes:
    headers_dict = {str(key).lower(): str(headers[key]) for key in sorted(headers.keys())}
    body_field: dict[str, str] | None = None
    if body_bytes:
        body_field = {
            "encoding": "base64",
            "data": base64.b64encode(body_bytes).decode("ascii"),
        }
    payload = {
        "url": url,
        "method": method,
        "headers": headers_dict,
        "body": body_field,
        "options": {
            "timeoutMs": int(options["timeoutMs"]),
            "followRedirects": bool(options["followRedirects"]),
            "maxRedirects": int(options["maxRedirects"]),
            "maxResponseBytes": int(options["maxResponseBytes"]),
        },
    }
    return _json.dumps(payload, separators=(",", ":"), ensure_ascii=False).encode("utf-8")


def is_gateway_error_response(response: TransportResponse) -> bool:
    code = response.header("X-SP-Error-Code")
    return bool(code and code.strip())


def parse_gateway_error(
    response: TransportResponse, *, node_id: str | None = None
) -> SpiderProxyError:
    header_code = (response.header("X-SP-Error-Code") or "GATEWAY_INTERNAL_ERROR").strip()
    envelope: dict[str, Any] | None = None
    if response.content:
        try:
            parsed = _json.loads(response.content.decode("utf-8"))
            if isinstance(parsed, dict) and isinstance(parsed.get("error"), dict):
                envelope = parsed["error"]
        except (ValueError, UnicodeDecodeError):
            envelope = None
    code = header_code
    message: str | None = None
    request_id: str | None = None
    retryable: bool | None = None
    if envelope is not None:
        raw_code = envelope.get("code")
        if isinstance(raw_code, str) and raw_code:
            code = raw_code
        raw_message = envelope.get("message")
        if isinstance(raw_message, str) and raw_message:
            message = raw_message
        raw_request_id = envelope.get("requestId")
        if isinstance(raw_request_id, str) and raw_request_id:
            request_id = raw_request_id
        raw_retryable = envelope.get("retryable")
        if isinstance(raw_retryable, bool):
            retryable = raw_retryable
    if request_id is None:
        request_id = response.header("X-SP-Request-Id")
    if message is None:
        message = code
    http_status: int | None = response.status_code if response.status_code else None
    return exception_for_code(
        code,
        message,
        request_id=request_id,
        retryable=retryable,
        http_status=http_status,
        node_id=node_id,
    )


def build_proxy_response(
    response: TransportResponse,
    *,
    target_url: str,
    node_id: str | None,
    elapsed_ms: float | None,
) -> ProxyResponse:
    headers = Headers(response.headers)
    return ProxyResponse(
        status_code=response.status_code,
        headers=headers,
        content=response.content,
        url=target_url,
        request_id=headers.get("x-sp-request-id"),
        gateway_version=headers.get("x-sp-gateway-version"),
        node_id=node_id,
        elapsed_ms=elapsed_ms,
    )


def _resolve_logger(logger: Any, level_name: str) -> Any:
    if logger is not None:
        return logger
    log = logging.getLogger("spider_proxy")
    if log.level == logging.NOTSET:
        level = getattr(logging, str(level_name).upper(), logging.INFO)
        if isinstance(level, int):
            log.setLevel(level)
    return log


class BaseClient:
    """Shared configuration, signing, scheduling and retry decision logic."""

    def __init__(
        self,
        config: Config | Mapping[str, Any] | str | Path | None = None,
        *,
        config_file: str | Path | None = None,
        nodes: Any = None,
        policies: Any = None,
        secret: str | None = None,
        key_id: str | None = None,
        strict: bool | None = None,
        logger: Any = None,
        metrics: Any = None,
        clock: Callable[[], int] | None = None,
        rng: Callable[[], float] | None = None,
        nonce_factory: Callable[[], str] | None = None,
    ) -> None:
        if isinstance(config, Config):
            cfg = config
            if secret is not None:
                cfg.secret = secret
            if key_id is not None:
                cfg.config["auth"]["keyId"] = key_id
            if strict is not None:
                cfg.config["client"]["strict"] = bool(strict)
        elif isinstance(config, (str, Path)):
            if config_file is not None:
                raise ConfigError("Provide either config or config_file, not both")
            cfg = load_config(
                config,
                nodes=nodes,
                policies=policies,
                secret=secret,
                key_id=key_id,
                strict=strict,
            )
        else:
            cfg = load_config(
                config_file=config_file,
                data=config,
                nodes=nodes,
                policies=policies,
                secret=secret,
                key_id=key_id,
                strict=strict,
            )
        self._config = cfg
        self._clock: Callable[[], int] = clock or now_ms
        self._rng: Callable[[], float] = rng or random.random
        self._nonce_factory: Callable[[], str] = nonce_factory or (
            lambda: secrets.token_hex(16)
        )
        self._scheduler = Scheduler(
            cfg.nodes,
            SchedulerConfig.from_dict(cfg.config["scheduler"]),
            rng=self._rng,
        )
        self._retry_config = RetryConfig.from_dict(cfg.config["retry"])
        self._logger = _resolve_logger(logger, cfg.config["logging"].get("level", "INFO"))
        self._metrics = InMemoryMetrics()
        self._custom_metrics = metrics
        self._policy_version = cfg.policy_version
        self._key_id = cfg.config["auth"]["keyId"]
        self._closed = False

    @property
    def config(self) -> Config:
        return self._config

    def _get_secret(self) -> str:
        resolved = self._config.secret
        if resolved:
            return resolved
        env_name = self._config.secret_env
        if env_name:
            env_value = os.environ.get(env_name)
            if env_value:
                return env_value
        raise ConfigError(
            "Authentication secret is missing; set environment variable "
            f"{env_name or 'SPIDER_PROXY_SECRET'} or pass secret="
        )

    def _metric(self, event_type: str, **fields: Any) -> None:
        self._metrics.record_event(event_type, **fields)
        if self._custom_metrics is not None:
            payload = {"type": event_type, **fields}
            record = getattr(self._custom_metrics, "record", None)
            if callable(record):
                record(payload)
            elif callable(self._custom_metrics):
                self._custom_metrics(payload)

    def _log(self, level: str, message: str) -> None:
        method = getattr(self._logger, level, None)
        if callable(method):
            with contextlib.suppress(Exception):
                method(message)

    def _prepare_request_input(
        self,
        method: str,
        url: str,
        *,
        headers: Any = None,
        body: Any = None,
        content: Any = None,
        json: Any = None,
        params: Any = None,
        query: Any = None,
        region: str | None = None,
        strategy: str | None = None,
        session_key: str | None = None,
        timeout: float | None = None,
        timeout_ms: int | None = None,
        max_retries: int | None = None,
        idempotent: bool = False,
        follow_redirects: bool | None = None,
        max_redirects: int | None = None,
        max_response_bytes: int | None = None,
        affinity: bool | None = None,
    ) -> ProxyRequestInput:
        method_upper = validate_method(method)
        url_valid = validate_url(url)
        params_value = params if params is not None else query
        if params_value is not None:
            url_valid = apply_params(url_valid, params_value)
        if strategy is not None and strategy not in STRATEGIES:
            raise ConfigError(f"Unknown strategy: {strategy}")
        if timeout_ms is not None:
            if isinstance(timeout_ms, bool) or not isinstance(timeout_ms, (int, float)):
                raise InvalidRequestError(
                    "timeout_ms must be a number", code="INVALID_REQUEST"
                )
            effective_timeout_ms = int(timeout_ms)
        elif timeout is not None:
            if isinstance(timeout, bool) or not isinstance(timeout, (int, float)):
                raise InvalidRequestError(
                    "timeout must be a number of seconds", code="INVALID_REQUEST"
                )
            effective_timeout_ms = round(float(timeout) * 1000)
        else:
            effective_timeout_ms = None
        if effective_timeout_ms is not None and effective_timeout_ms < 0:
            raise InvalidRequestError(
                "timeout must not be negative", code="INVALID_REQUEST"
            )
        if max_retries is not None and (
            isinstance(max_retries, bool)
            or not isinstance(max_retries, int)
            or max_retries < 0
        ):
            raise InvalidRequestError(
                "max_retries must be a non-negative integer",
                code="INVALID_REQUEST",
            )
        raw_body, out_headers = build_request_body(
            headers=headers,
            body=body,
            content=content,
            json_value=json,
        )
        return ProxyRequestInput(
            method=method_upper,
            url=url_valid,
            headers=out_headers,
            body_bytes=raw_body,
            region=region,
            strategy=strategy,
            session_key=session_key,
            timeout_ms=effective_timeout_ms,
            max_retries=max_retries,
            idempotent=bool(idempotent),
            follow_redirects=follow_redirects,
            max_redirects=max_redirects,
            max_response_bytes=max_response_bytes,
            affinity=affinity,
        )

    def _resolve_effective(
        self, request_input: ProxyRequestInput
    ) -> tuple[str, EffectiveSettings]:
        hostname = hostname_from_url(request_input.url)
        settings = resolve_request_settings(
            self._config.policy_defaults,
            self._config.policies,
            hostname,
            strategy=request_input.strategy,
            timeout_ms=request_input.timeout_ms,
            max_retries=request_input.max_retries,
            affinity=request_input.affinity,
        )
        return hostname, settings

    def _max_attempts(self, settings: EffectiveSettings) -> int:
        return max_total_attempts(settings.max_retries, self._retry_config)

    def _build_transport_request(
        self,
        request_input: ProxyRequestInput,
        settings: EffectiveSettings,
        node: ProxyNode,
        *,
        now: int,
        deadline: int,
    ) -> TransportRequest | None:
        del settings
        remaining_ms = deadline - now
        if remaining_ms <= 0:
            return None
        protocol_timeout = math.floor(remaining_ms)
        options = clamp_options(
            timeout_ms=protocol_timeout,
            follow_redirects=(
                DEFAULT_FOLLOW_REDIRECTS
                if request_input.follow_redirects is None
                else request_input.follow_redirects
            ),
            max_redirects=(
                DEFAULT_MAX_REDIRECTS
                if request_input.max_redirects is None
                else request_input.max_redirects
            ),
            max_response_bytes=(
                DEFAULT_MAX_RESPONSE_BYTES
                if request_input.max_response_bytes is None
                else request_input.max_response_bytes
            ),
        )
        payload_bytes = serialize_request_payload(
            url=request_input.url,
            method=request_input.method,
            headers=request_input.headers,
            body_bytes=request_input.body_bytes,
            options=options,
        )
        secret = self._get_secret()
        timestamp = str(int(now // 1000))
        nonce = self._nonce_factory()
        auth_headers = build_auth_headers(
            key_id=self._key_id,
            secret=secret,
            method="POST",
            path=GATEWAY_PATH,
            timestamp=timestamp,
            nonce=nonce,
            body=payload_bytes,
        )
        transport_headers = {"Content-Type": "application/json"}
        transport_headers.update(auth_headers)
        gateway_url = node.endpoint.rstrip("/") + GATEWAY_PATH
        timeout_s = max(0.001, remaining_ms / 1000.0)
        return TransportRequest(
            method="POST",
            url=gateway_url,
            headers=transport_headers,
            content=payload_bytes,
            timeout_s=timeout_s,
            node_id=node.id,
        )

    def _plan_retry(
        self,
        *,
        method: str,
        outcome: RetryOutcome,
        attempt: int,
        max_attempts: int,
        idempotent: bool,
        deadline: int,
        node_id: str | None = None,
    ) -> tuple[bool, float]:
        now = int(self._clock())
        deadline_exceeded = now >= deadline
        if not should_retry(
            method,
            outcome,
            attempt,
            max_attempts,
            idempotent=idempotent,
            deadline_exceeded=deadline_exceeded,
            config=self._retry_config,
        ):
            return False, 0.0
        delay_ms = compute_backoff_ms(attempt, self._retry_config, rng=self._rng)
        remaining = deadline - int(self._clock())
        if delay_ms >= remaining:
            return False, 0.0
        self._metric("retry", node_id=node_id, attempt=attempt)
        return True, delay_ms / 1000.0

    def _handle_gateway_error_health(
        self, error: SpiderProxyError, node_id: str, now: int
    ) -> None:
        if error.code in HEALTH_NEUTRAL_CODES:
            return
        self._scheduler.record_failure(node_id, now)

    def nodes(self) -> list[ProxyNode]:
        return [
            ProxyNode.from_dict(node.to_dict()) for node in self._config.nodes
        ]

    def health(self) -> list[Any]:
        return self._scheduler.health()

    def stats(self) -> Any:
        return self._metrics.snapshot()
