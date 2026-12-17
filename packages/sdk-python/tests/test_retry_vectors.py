from __future__ import annotations

import json

from conftest import VECTORS_DIR
from spider_proxy.retry import (
    RetryConfig,
    RetryOutcome,
    compute_backoff_ms,
    max_total_attempts,
    should_retry,
)


def test_retry_decision_vectors():
    data = json.loads((VECTORS_DIR / "retry.json").read_text(encoding="utf-8"))
    config = RetryConfig.from_dict(data["config"])
    for case in data["cases"]:
        outcome = RetryOutcome.from_dict(case["outcome"])
        actual = should_retry(
            case["method"],
            outcome,
            case["attempt"],
            case["maxAttempts"],
            idempotent=case["idempotent"],
            deadline_exceeded=case["deadlineExceeded"],
            config=config,
        )
        assert actual is case["expected"], case["id"]


def test_backoff_vectors():
    data = json.loads((VECTORS_DIR / "retry.json").read_text(encoding="utf-8"))
    for case in data["backoffCases"]:
        config = RetryConfig(
            backoff_base_ms=case["backoffBaseMs"],
            backoff_max_ms=case["backoffMaxMs"],
            jitter=case["jitter"],
        )
        actual = compute_backoff_ms(
            case["attempt"], config, rng=lambda value=case["rng"]: value
        )
        assert actual == case["expectedMs"], case["id"]


def test_max_total_attempts_caps_max_retries_and_max_attempts():
    config = RetryConfig(max_attempts=3)
    assert max_total_attempts(0, config) == 1
    assert max_total_attempts(1, config) == 2
    assert max_total_attempts(2, config) == 3
    assert max_total_attempts(10, config) == 3
    assert max_total_attempts(1, RetryConfig(max_attempts=2)) == 2


def test_unknown_error_code_is_not_retried():
    config = RetryConfig()
    outcome = RetryOutcome("gateway_error", code="UNKNOWN_CODE")
    assert should_retry("GET", outcome, 1, 3, config=config) is False


def test_target_status_retry_respects_retryable_statuses():
    config = RetryConfig(retryable_statuses=[503])
    assert should_retry("GET", RetryOutcome("target_status", status=503), 1, 3, config=config)
    assert not should_retry("GET", RetryOutcome("target_status", status=500), 1, 3, config=config)
