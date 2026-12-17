# Node Health State Machine

States: `healthy`, `degraded`, `open`, `half_open`, `disabled`.

Initial state: `disabled` when the node config has `enabled: false`, otherwise `healthy`.

All timestamps are integer milliseconds since the Unix epoch.

## recordSuccess(latencyMs, now)

1. Append `true` to the rolling window (keep at most `sampleWindow` newest entries).
2. `requests += 1`, `successes += 1`.
3. `consecutiveFailures = 0`, `consecutiveSuccesses += 1`.
4. If this was the first success sample (`requests == 1`), `latencyEwmaMs = latencyMs`;
   otherwise `latencyEwmaMs = (1 - latencyAlpha) * latencyEwmaMs + latencyAlpha * latencyMs`.
5. `lastSuccessAt = now`.
6. State transitions:
   - `half_open` → `healthy` (and clear `cooldownUntil`).
   - `degraded` → `healthy` only if `window.length >= minSamples`,
     `successRate >= failureThreshold` and `consecutiveSuccesses >= recoverySuccesses`.
   - `healthy`, `disabled` → unchanged.

## recordFailure(now)

1. Append `false` to the rolling window (keep at most `sampleWindow` entries).
2. `requests += 1`, `failures += 1`.
3. `consecutiveFailures += 1`, `consecutiveSuccesses = 0`.
4. `lastFailureAt = now`.
5. State transitions:
   - If state is `half_open`: a failed probe always re-opens the circuit:
     → `open`, `cooldownUntil = now + cooldownMs`.
   - If state is `healthy` or `degraded`:
     - If `consecutiveFailures >= openAfterConsecutiveFailures`
       OR (`window.length >= minSamples` and `successRate < failureThreshold / 2`):
       → `open`, `cooldownUntil = now + cooldownMs`.
     - Else if `window.length >= minSamples` and `successRate < failureThreshold`
       and state is `healthy`: → `degraded`.
     - Otherwise unchanged.
   - `open` stays `open` (no metrics recorded while open, except half-open probes).
   - `disabled` stays `disabled`.

## refresh(now)

- `open` and `now >= cooldownUntil` → `half_open`. (Otherwise unchanged.)
- A `half_open` node is eligible for exactly one probe in a single-threaded model;
  concurrent callers may race the probe, which is acceptable for v1.

## disable(now)

Sets state to `disabled` and clears `cooldownUntil`. A disabled node is never eligible.

## Metrics snapshot fields

`nodeId, requests, successes, failures, latencyEwmaMs, successRate, consecutiveFailures,
consecutiveSuccesses, state, cooldownUntil?, lastSuccessAt?, lastFailureAt?`.
`successRate` is computed over the rolling window (0 when empty).
