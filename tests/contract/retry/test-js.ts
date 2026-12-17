import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { computeBackoffMs, shouldRetry, type RetryConfig, type RetryOutcome } from "../../../packages/sdk-js/src/index.ts";

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "../../..");
const data = JSON.parse(
  readFileSync(resolve(repoRoot, "packages/protocol/test-vectors/retry.json"), "utf8"),
) as {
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

let checks = 0;
for (const entry of data.cases) {
  const outcome: RetryOutcome =
    entry.outcome.kind === "gateway_error"
      ? { kind: "gateway_error", code: entry.outcome.code! }
      : entry.outcome.kind === "target_status"
        ? { kind: "target_status", status: entry.outcome.status! }
        : { kind: "success", status: entry.outcome.status };
  assert.equal(
    shouldRetry(
      entry.method,
      outcome,
      entry.attempt,
      entry.maxAttempts,
      entry.idempotent,
      entry.deadlineExceeded,
      data.config,
    ),
    entry.expected,
    entry.id,
  );
  checks += 1;
}
for (const entry of data.backoffCases) {
  assert.equal(
    computeBackoffMs(
      entry.attempt,
      { backoffBaseMs: entry.backoffBaseMs, backoffMaxMs: entry.backoffMaxMs, jitter: entry.jitter },
      () => entry.rng,
    ),
    entry.expectedMs,
    entry.id,
  );
  checks += 1;
}
console.log(
  "contract retry (js): " +
    String(checks) +
    " checks passed (" +
    String(data.cases.length) +
    " decision cases, " +
    String(data.backoffCases.length) +
    " backoff cases)",
);
