import assert from "node:assert/strict";
import { readJson, test } from "./harness.ts";
import { computeBackoffMs, shouldRetry, type RetryConfig, type RetryOutcome } from "../src/index.ts";

test("retry: retry.json decision table", () => {
  const data = readJson("packages/protocol/test-vectors/retry.json") as {
    config: RetryConfig;
    cases: Array<{
      id: string;
      method: string;
      outcome: { kind: string; code?: string; status?: number };
      attempt: number;
      maxAttempts: number;
      idempotent: boolean;
      deadlineExceeded: boolean;
      expected: boolean;
    }>;
  };
  for (const entry of data.cases) {
    let outcome: RetryOutcome;
    if (entry.outcome.kind === "gateway_error") {
      outcome = { kind: "gateway_error", code: entry.outcome.code! };
    } else if (entry.outcome.kind === "target_status") {
      outcome = { kind: "target_status", status: entry.outcome.status! };
    } else {
      outcome = { kind: "success", status: entry.outcome.status };
    }
    const actual = shouldRetry(
      entry.method,
      outcome,
      entry.attempt,
      entry.maxAttempts,
      entry.idempotent,
      entry.deadlineExceeded,
      data.config,
    );
    assert.equal(actual, entry.expected, entry.id);
  }
});

test("retry: retry.json backoffCases", () => {
  const data = readJson("packages/protocol/test-vectors/retry.json") as {
    backoffCases: Array<{
      id: string;
      attempt: number;
      backoffBaseMs: number;
      backoffMaxMs: number;
      jitter: boolean;
      rng: number;
      expectedMs: number;
    }>;
  };
  for (const entry of data.backoffCases) {
    const actual = computeBackoffMs(
      entry.attempt,
      { backoffBaseMs: entry.backoffBaseMs, backoffMaxMs: entry.backoffMaxMs, jitter: entry.jitter },
      () => entry.rng,
    );
    assert.equal(actual, entry.expectedMs, entry.id);
  }
});

test("retry: unknown gateway error codes are never retried", () => {
  const config: RetryConfig = {
    retryableMethods: ["GET"],
    retryableStatuses: [503],
    maxAttempts: 3,
    backoffBaseMs: 200,
    backoffMaxMs: 3000,
    jitter: false,
  };
  assert.equal(
    shouldRetry("GET", { kind: "gateway_error", code: "NOT_A_REAL_CODE" }, 1, 3, false, false, config),
    false,
  );
  assert.equal(shouldRetry("GET", { kind: "target_status", status: 503 }, 2, 3, false, false, config), true);
  assert.equal(shouldRetry("GET", { kind: "target_status", status: 503 }, 3, 3, false, false, config), false);
});
