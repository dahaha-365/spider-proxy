# Unified Node Scheduling Specification

All four SDKs MUST implement identical observable scheduling behaviour. The shared
vectors in `packages/protocol/test-vectors/scheduler.json` are authoritative.

## Scope

Scheduling is local to each SDK. The gateway is stateless and never selects nodes.
The SDK maintains node health/metrics in memory. No database, Redis, or central
scheduler service is used. There is **no** automatic direct-connection bypass when
all nodes are unavailable: the SDK raises `NoHealthyNodesError` instead.

## Configuration

Node (`nodes.yaml`):

| Field | Default | Notes |
| --- | --- | --- |
| `id` | required | unique string |
| `region` | `null` | e.g. `us-east-1` |
| `endpoint` | required | gateway base URL |
| `enabled` | `true` | `false` → node state `disabled` |
| `weight` | `100` | number 0–1000 |

Scheduler config defaults:

| Key | Default |
| --- | --- |
| `minSamples` | 5 |
| `sampleWindow` | 100 |
| `failureThreshold` | 0.5 |
| `cooldownMs` | 30000 |
| `recoverySuccesses` | 3 |
| `targetLatencyMs` | 1000 |
| `latencyAlpha` | 0.2 |
| `betaAlpha` | 1 |
| `betaBeta` | 1 |
| `openAfterConsecutiveFailures` | 3 |

## Aggregation and scoring

Each node tracks:

- `requests`, `successes`, `failures`: cumulative counters.
- `window`: rolling list of the last `sampleWindow` outcomes (`true` success / `false` failure).
- `successRate`: success rate over the rolling window; `0.0` when the window is empty.
- `latencyEwmaMs`: EWMA of successful attempt latency. First sample sets it to the
  sample value; later samples use `(1 - latencyAlpha) * prev + latencyAlpha * sample`.
- `consecutiveFailures`, `consecutiveSuccesses`.
- `state`: `healthy | degraded | open | half_open | disabled`.
- `cooldownUntil`, `lastSuccessAt`, `lastFailureAt` (millisecond epoch timestamps).

State transitions are specified in `health-state.md`.

### Score

```
S = (successes + betaAlpha) / (requests + betaAlpha + betaBeta)
L = exp( -(latencyEwmaMs > 0 ? latencyEwmaMs : targetLatencyMs) / targetLatencyMs )
R = min(1, consecutiveSuccesses / recoverySuccesses)
W = clamp(weight, 0, 100) / 100
Score = 0.45 * S + 0.30 * L + 0.15 * R + 0.10 * W
```

Weights above 100 saturate at 1.0 for `W` (raw weights are still used by
`weighted_random`). This is the value used by every implementation and vector.

All components are in `[0, 1]`. Score is computed left-to-right in IEEE-754 double
precision using the exact expression above.

A node has **enough samples** when `requests >= minSamples` (the exploration guard
from the architecture spec: nodes without enough samples are never ranked purely
by latency; selection falls back to weight-first exploration).

## Eligibility

1. `refresh(now)`: a node in `open` whose `now >= cooldownUntil` becomes `half_open`.
2. Eligible = node `enabled` is true, `weight > 0`, and state is `healthy`, `degraded`
   or `half_open`. Nodes in `open` or `disabled` are not eligible.
3. If the request specifies `region`, keep only nodes whose `region` equals it.
4. Domain policy `preferredRegions`: if non-empty and at least one remaining
   eligible node's `region` is in the list, keep only those preferred nodes.
   If none are in the list, keep all remaining eligible nodes.

Candidates are always ordered by `id` ascending (byte-wise UTF-8) before every
selection strategy, so results are deterministic across languages.

## Strategies

Let `candidates` be the ordered eligible list. If empty → `NoHealthyNodesError`.

- `round_robin`: SDK keeps an integer cursor starting at 0. Pick
  `candidates[cursor % candidates.length]`, then increment cursor by 1.
  Ineligible nodes are skipped naturally.
- `random`: pick `candidates[floor(rng() * n)]` using the injected RNG
  (returns a float in `[0, 1)`; clamp the index to `n - 1`).
- `weighted_random`: `total = sum(weight)`; `r = rng() * total`; iterate candidates
  in order accumulating weights; pick the first node where `r < cumulative`; fall
  back to the last candidate. Probability of a node is `weight / total`.
- `lowest_latency`: consider only candidates with enough samples. If any exist,
  pick the one with the smallest `latencyEwmaMs` (ties: higher weight, then
  smaller `id`). If none has enough samples, pick the candidate with the highest
  weight (ties: smaller `id`).
- `highest_success_rate`: consider only candidates with enough samples. If any
  exist, pick the one with the highest `successRate` (ties: smaller
  `latencyEwmaMs`, then higher weight, then smaller `id`). If none has enough
  samples, pick the highest weight (ties: smaller `id`).
- `auto`: if at least one candidate has enough samples, pick the sampled candidate
  with the highest `Score` (ties: smaller `id`). If none has enough samples, pick
  the candidate with the highest weight (ties: smaller `id`).

Unknown strategy names are a configuration error (`ConfigError`).

## Domain policies

Hostname is the URL host, lowercased, with any trailing dot removed.

- `match: exact`: matches when `hostname == domain`.
- `match: suffix`: matches when `hostname == domain` or
  `hostname.endsWith("." + domain)`. **DNS label boundary is mandatory**, so
  `notexample.com` does NOT match `example.com`.

Matching policy selection: exact matches take precedence over suffix matches;
among suffix matches the longest `domain` wins; remaining ties keep the first
policy in file order. If none matches, `defaults` applies.

Effective request settings (full normalisation rules in `docs/configuration.md`):

```
strategy   = request.strategy   ?? matchedPolicy.strategy   ?? policyDefaults.strategy
timeoutMs  = request.timeoutMs  ?? matchedPolicy.timeoutMs  ?? policyDefaults.timeoutMs
maxRetries = request.maxRetries ?? matchedPolicy.maxRetries ?? policyDefaults.maxRetries
affinity   = matchedPolicy.affinity ?? policyDefaults.affinity
```

`matchedPolicy` is `null` when no policy matched. `policyDefaults` resolve
`policies.defaults.*` with fallback to the client settings (`strategy`, `timeoutMs`,
`maxRetries`) and `affinity: false`.

## Session affinity

If `affinity` is true and the caller provided `sessionKey`, then **after**
eligibility/region filtering (and before any strategy):

```
digest  = SHA-256( UTF8( sessionKey + "\n" + hostname + "\n" + str(policyVersion) ) )
bucket  = uint32_be(digest[0..4]) % candidates.length
chosen  = candidates[bucket]
```

`policyVersion` is the integer `version` of the policies file (1 by default).
Candidates are ordered by `id` ascending. Recompute on every request, so when the
mapped node becomes ineligible (open/disabled/region filtered) the key is
automatically remapped to another eligible node. Affinity is best-effort, not an
IP guarantee.
