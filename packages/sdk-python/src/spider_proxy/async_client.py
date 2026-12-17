"""Asynchronous SpiderProxy client."""

from __future__ import annotations

import asyncio
import inspect
from collections.abc import Callable, Mapping
from pathlib import Path
from types import TracebackType
from typing import Any, Self

from .config import Config
from .core import (
    BaseClient,
    ProxyRequestInput,
    build_proxy_response,
    is_gateway_error_response,
    parse_gateway_error,
)
from .exceptions import (
    ERROR_TABLE,
    ConfigError,
    InvalidRequestError,
    NoHealthyNodesError,
    SpiderProxyError,
    exception_for_code,
)
from .models import ProxyResponse
from .retry import RetryOutcome
from .transport import HttpxAsyncTransport, TransportRequest, TransportResponse


class AsyncSpiderProxy(BaseClient):
    """Asynchronous Spider Proxy Protocol V1 client."""

    def __init__(
        self,
        config: Config | Mapping[str, Any] | str | Path | None = None,
        *,
        config_file: str | Path | None = None,
        nodes: Any = None,
        policies: Any = None,
        secret: str | None = None,
        transport: Any = None,
        logger: Any = None,
        metrics: Any = None,
        clock: Callable[[], int] | None = None,
        rng: Callable[[], float] | None = None,
        key_id: str | None = None,
        strict: bool | None = None,
        sleep: Callable[[float], Any] | None = None,
        nonce_factory: Callable[[], str] | None = None,
    ) -> None:
        super().__init__(
            config=config,
            config_file=config_file,
            nodes=nodes,
            policies=policies,
            secret=secret,
            key_id=key_id,
            strict=strict,
            logger=logger,
            metrics=metrics,
            clock=clock,
            rng=rng,
            nonce_factory=nonce_factory,
        )
        self._transport = transport if transport is not None else HttpxAsyncTransport()
        self._sleep = sleep

    @classmethod
    def from_file(cls, path: str | Path, **kwargs: Any) -> AsyncSpiderProxy:
        return cls(config_file=path, **kwargs)

    async def _send_transport(self, request: TransportRequest) -> TransportResponse:
        send = getattr(self._transport, "send", None)
        if send is None:
            if callable(self._transport):
                result = self._transport(request)
            else:
                raise ConfigError("Transport must provide a send(request) method")
        else:
            result = send(request)
        if inspect.isawaitable(result):
            return await result
        return result

    async def _sleep_for(self, delay_s: float) -> None:
        if self._sleep is not None:
            result = self._sleep(delay_s)
            if inspect.isawaitable(result):
                await result
            return
        await asyncio.sleep(delay_s)

    async def aclose(self) -> None:
        if self._closed:
            return
        self._closed = True
        aclose = getattr(self._transport, "aclose", None)
        if callable(aclose):
            result = aclose()
            if inspect.isawaitable(result):
                await result
            return
        close = getattr(self._transport, "close", None)
        if callable(close):
            result = close()
            if inspect.isawaitable(result):
                await result

    async def __aenter__(self) -> Self:
        return self

    async def __aexit__(
        self,
        exc_type: type[BaseException] | None,
        exc: BaseException | None,
        tb: TracebackType | None,
    ) -> None:
        await self.aclose()

    async def request(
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
    ) -> ProxyResponse:
        request_input = self._prepare_request_input(
            method,
            url,
            headers=headers,
            body=body,
            content=content,
            json=json,
            params=params,
            query=query,
            region=region,
            strategy=strategy,
            session_key=session_key,
            timeout=timeout,
            timeout_ms=timeout_ms,
            max_retries=max_retries,
            idempotent=idempotent,
            follow_redirects=follow_redirects,
            max_redirects=max_redirects,
            max_response_bytes=max_response_bytes,
            affinity=affinity,
        )
        return await self._execute(request_input)

    async def _execute(self, request_input: ProxyRequestInput) -> ProxyResponse:
        hostname, settings = self._resolve_effective(request_input)
        start_ms = int(self._clock())
        deadline = start_ms + int(settings.timeout_ms)
        max_attempts = self._max_attempts(settings)
        self._metric("request_start", method=request_input.method, hostname=hostname)
        failed_nodes: set[str] = set()
        last_error: SpiderProxyError | None = None
        attempt = 0

        while attempt < max_attempts:
            attempt += 1
            now = start_ms if attempt == 1 else int(self._clock())
            if deadline - now <= 0:
                if last_error is not None:
                    self._metric("result_failure", code=last_error.code)
                    raise last_error
                err = exception_for_code("TARGET_TIMEOUT", "Request deadline exceeded")
                self._metric("result_failure", code=err.code)
                raise err

            try:
                node = self._scheduler.select(
                    strategy=settings.strategy,
                    region=request_input.region,
                    preferred_regions=settings.preferred_regions,
                    session_key=request_input.session_key,
                    affinity=settings.affinity,
                    domain=hostname,
                    policy_version=self._policy_version,
                    now=now,
                    exclude=failed_nodes or None,
                )
            except NoHealthyNodesError as exc:
                self._metric("result_failure", code=exc.code)
                self._log("warning", f"no healthy gateway nodes available host={hostname}")
                raise

            self._metric("attempt", node_id=node.id)
            attempt_started = now
            transport_request = self._build_transport_request(
                request_input,
                settings,
                node,
                now=attempt_started,
                deadline=deadline,
            )
            if transport_request is None:
                if last_error is not None:
                    self._metric("result_failure", code=last_error.code)
                    raise last_error
                err = exception_for_code("TARGET_TIMEOUT", "Request deadline exceeded")
                self._metric("result_failure", code=err.code)
                raise err

            try:
                response = await self._send_transport(transport_request)
            except Exception as exc:  # noqa: BLE001 - transport errors become gateway errors
                if isinstance(exc, SpiderProxyError) and exc.code in ERROR_TABLE:
                    err = exc
                    if err.node_id is None:
                        err.node_id = node.id
                else:
                    err = exception_for_code(
                        "GATEWAY_INTERNAL_ERROR",
                        f"Gateway request failed: {exc}",
                        node_id=node.id,
                    )
                fail_now = int(self._clock())
                self._handle_gateway_error_health(err, node.id, fail_now)
                last_error = err
                failed_nodes.add(node.id)
                self._log(
                    "warning",
                    f"gateway transport error node={node.id} code={err.code}",
                )
                retryable, delay_s = self._plan_retry(
                    method=request_input.method,
                    outcome=RetryOutcome("gateway_error", code=err.code),
                    attempt=attempt,
                    max_attempts=max_attempts,
                    idempotent=request_input.idempotent,
                    deadline=deadline,
                    node_id=node.id,
                )
                if retryable:
                    if delay_s > 0:
                        await self._sleep_for(delay_s)
                    continue
                self._metric("result_failure", node_id=node.id, code=err.code)
                raise err

            end_now = int(self._clock())
            if is_gateway_error_response(response):
                err = parse_gateway_error(response, node_id=node.id)
                self._handle_gateway_error_health(err, node.id, end_now)
                last_error = err
                failed_nodes.add(node.id)
                self._log(
                    "info",
                    f"gateway error node={node.id} code={err.code} status={response.status_code}",
                )
                retryable, delay_s = self._plan_retry(
                    method=request_input.method,
                    outcome=RetryOutcome("gateway_error", code=err.code),
                    attempt=attempt,
                    max_attempts=max_attempts,
                    idempotent=request_input.idempotent,
                    deadline=deadline,
                    node_id=node.id,
                )
                if retryable:
                    if delay_s > 0:
                        await self._sleep_for(delay_s)
                    continue
                self._metric("result_failure", node_id=node.id, code=err.code)
                raise err

            status = int(response.status_code)
            elapsed_ms = max(0, end_now - attempt_started)
            proxy_response = build_proxy_response(
                response,
                target_url=request_input.url,
                node_id=node.id,
                elapsed_ms=elapsed_ms,
            )
            if status in self._retry_config.retryable_statuses:
                self._scheduler.record_failure(node.id, end_now)
                failed_nodes.add(node.id)
                retryable, delay_s = self._plan_retry(
                    method=request_input.method,
                    outcome=RetryOutcome("target_status", status=status),
                    attempt=attempt,
                    max_attempts=max_attempts,
                    idempotent=request_input.idempotent,
                    deadline=deadline,
                    node_id=node.id,
                )
                if retryable:
                    if delay_s > 0:
                        await self._sleep_for(delay_s)
                    continue
            else:
                self._scheduler.record_success(node.id, elapsed_ms, end_now)

            self._metric(
                "result_success",
                node_id=node.id,
                status_code=status,
                elapsed_ms=elapsed_ms,
            )
            self._log(
                "info",
                f"proxy request completed node={node.id} method={request_input.method} "
                f"host={hostname} status={status} durationMs={elapsed_ms}",
            )
            return proxy_response

        if last_error is not None:
            self._metric("result_failure", code=last_error.code)
            raise last_error
        err = exception_for_code("GATEWAY_INTERNAL_ERROR", "Request failed")
        self._metric("result_failure", code=err.code)
        raise err

    async def get(self, url: str, **options: Any) -> ProxyResponse:
        return await self.request("GET", url, **options)

    async def post(
        self,
        url: str,
        data: Any = None,
        json: Any = None,
        headers: Any = None,
        **options: Any,
    ) -> ProxyResponse:
        if data is not None and json is not None:
            raise InvalidRequestError(
                "Provide either data or json, not both", code="INVALID_REQUEST"
            )
        return await self.request(
            "POST", url, body=data, json=json, headers=headers, **options
        )

    async def put(
        self,
        url: str,
        data: Any = None,
        json: Any = None,
        headers: Any = None,
        **options: Any,
    ) -> ProxyResponse:
        if data is not None and json is not None:
            raise InvalidRequestError(
                "Provide either data or json, not both", code="INVALID_REQUEST"
            )
        return await self.request(
            "PUT", url, body=data, json=json, headers=headers, **options
        )

    async def patch(
        self,
        url: str,
        data: Any = None,
        json: Any = None,
        headers: Any = None,
        **options: Any,
    ) -> ProxyResponse:
        if data is not None and json is not None:
            raise InvalidRequestError(
                "Provide either data or json, not both", code="INVALID_REQUEST"
            )
        return await self.request(
            "PATCH", url, body=data, json=json, headers=headers, **options
        )

    async def delete(self, url: str, **options: Any) -> ProxyResponse:
        return await self.request("DELETE", url, **options)

    async def head(self, url: str, **options: Any) -> ProxyResponse:
        return await self.request("HEAD", url, **options)

    async def options(self, url: str, **options: Any) -> ProxyResponse:
        return await self.request("OPTIONS", url, **options)
