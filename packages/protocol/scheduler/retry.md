# Unified Retry Specification

The shared decision table lives in `packages/protocol/test-vectors/retry.json`.
Gateway-level errors are identified by the `X-SP-Error-Code` response header (or by
the SDK's own transport error mapping). A target website returning 4xx/5xx **without**
`X-SP-Error-Code` is a normal target response and is handled by the target-status
rules below.

## Attempts and deadline

- Total attempts = `min(1 + effectiveMaxRetries, retry.maxAttempts)`.
  `effectiveMaxRetries = request.maxRetries ?? policy.maxRetries ?? client.maxRetries`
  (default 2). `retry.maxAttempts` default is 3.
- The client enforces one total deadline for the whole logical request:
  `deadline = startMs + timeoutMs` (effective timeout from request/policy/client,
  default 25000 ms). Every attempt, backoff sleep and node switch shares that
  deadline. No attempt receives a fresh full timeout.
- If the remaining time before an attempt is `<= 0`, stop and surface the last error
  (or a timeout error if none).

## Decision

`shouldRetry(method, outcome, attempt, maxAttempts, idempotent, deadlineExceeded, config)`

- `secureReplay = (UPPERCASE(method) in retry.retryableMethods) OR idempotent == true`.
  Callers declare idempotency explicitly via the SDK request option `idempotent`.
- If `attempt >= maxAttempts` → `false`.
- If `deadlineExceeded` → `false`.
- If outcome is a gateway error `code`:
  return `secureReplay` AND the error table entry for `code` has
  `retryable == true` AND `canRetry == true`.
- If outcome is a target status `status`:
  return `secureReplay` AND `status in retry.retryableStatuses`.
- Success → `false`.

Non-retryable gateway errors include `AUTH_FAILED`, `AUTH_TIMESTAMP_EXPIRED`,
`INVALID_REQUEST`, `INVALID_URL`, `SSRF_BLOCKED`, `UNSUPPORTED_METHOD`,
`REQUEST_TOO_LARGE`, `RESPONSE_TOO_LARGE`, `TARGET_TLS_FAILED`,
`TARGET_REDIRECT_BLOCKED`, `LEGACY_DISABLED`.

## Node switching

When a retry is allowed, the next attempt MUST avoid the node that just failed
when another eligible node exists. Selection is recomputed through the scheduler
with the failed node excluded for that retry. When no alternative node exists,
the retry may reuse the same node. Retries NEVER bypass the proxy to reach the
target directly.

## Backoff

For failed attempt number `attempt` (1-based):

```
base  = min(backoffMaxMs, backoffBaseMs * 2^(attempt - 1))
delay = jitter ? floor(rng() * base) : base      # full jitter in [0, base)
```

Defaults: `backoffBaseMs = 200`, `backoffMaxMs = 3000`, `jitter = true`.
The sleep is capped to the remaining deadline; if the delay is greater than or
equal to the remaining time, do not sleep past the deadline and stop retrying.
