# SDK Scheduler

Exact algorithms live in `packages/protocol/scheduler/`; shared vectors in
`packages/protocol/test-vectors/scheduler.json` must pass in all four SDKs.

- **State model**: each node tracks cumulative counters, a rolling outcome window
  (`sampleWindow`), EWMA latency (`latencyAlpha`), consecutive failures/successes
  and state `healthy | degraded | open | half_open | disabled`.
- **State machine**: enough samples below `failureThreshold` → degraded;
  `openAfterConsecutiveFailures` consecutive failures or rate below half the
  threshold → open with cooldown; cooldown expiry → half_open; probe success →
  healthy; probe failure → open again. See `health-state.md`.
- **Scoring**: `Score = 0.45*S + 0.30*L + 0.15*R + 0.10*W` with Beta-smoothed
  success rate, exponential latency score, recovery score and normalised weight.
  Nodes with fewer than `minSamples` requests are never ranked purely by latency;
  strategies fall back to weight-first exploration.
- **Strategies**: `auto`, `round_robin`, `random`, `weighted_random`,
  `lowest_latency`, `highest_success_rate`. Candidate order and tie-breakers
  are defined in `scoring.md`.
- **Domain policies**: exact/suffix matching with DNS label boundaries, longest
  suffix wins, exact beats suffix, `preferredRegions` applied after eligibility.
- **Session affinity**: SHA-256 of `sessionKey\nhostname\npolicyVersion`,
  first 4 bytes big-endian modulo eligible node count, recomputed per request so
  open/disabled nodes are automatically remapped. Best-effort only.
- **Retry**: shared `retry.json` vectors; only replay-safe methods (configured
  `retryableMethods` or caller-declared `idempotent`) are retried; target
  statuses in `retryableStatuses` are retriable; gateway error table decides
  `retryable`/`canRetry`; one total deadline for the whole logical request;
  exponential backoff with full jitter capped by `backoffMaxMs` and remaining
  deadline; failed node avoided when another eligible node exists.
- **No bypass**: if no node is eligible after filtering, `NoHealthyNodesError`
  is raised. SDKs never contact the target directly.

Health recording in SDK clients: gateway/transport errors record failures;
retryable target statuses record failures; other target responses record
success with latency; local/non-retryable validation errors do not change node
health.

## Current limitations (v1)

- `client.concurrency.maxGlobal` and `client.concurrency.maxPerNode` are parsed,
  validated and exposed in every SDK's normalised configuration, but v1 SDK
  clients do not yet enforce an internal concurrency semaphore; callers should
  bound concurrency in their crawler/download layer. Enforcement semantics
  (queue vs. reject) are left for a future protocol-compatible revision.
- Retry on retryable target statuses returns the last target response (not a
  gateway error) once attempts/deadline are exhausted.
- Health state is in-memory per client instance; process restarts reset
  circuits and metrics.
