"""Contract test: retry decision table and backoff against shared vectors."""

from __future__ import annotations

import json
import pathlib

from spider_proxy import RetryConfig, RetryOutcome, compute_backoff_ms, should_retry

ROOT = pathlib.Path(__file__).resolve().parents[3]
VECTORS = ROOT / "packages" / "protocol" / "test-vectors" / "retry.json"


def test_retry_cases():
    data = json.loads(VECTORS.read_text(encoding="utf-8"))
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


def test_backoff_cases():
    data = json.loads(VECTORS.read_text(encoding="utf-8"))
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
