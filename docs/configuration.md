# Configuration

All SDKs read the same YAML configuration format and apply the same defaults
(see `packages/protocol/schemas/config.schema.json`). Example files live in `config/`.

```yaml
version: 1
client:
  timeoutMs: 25000
  maxRetries: 2
  strict: true
  strategy: auto        # auto | round_robin | random | weighted_random | lowest_latency | highest_success_rate
  concurrency:
    maxGlobal: 20
    maxPerNode: 5
auth:
  keyId: personal-01
  secretEnv: SPIDER_PROXY_SECRET   # default
nodesFile: ./nodes.yaml            # relative to the config file
policiesFile: ./policies.yaml      # relative to the config file
scheduler: ...                     # defaults in protocol/scheduler/scoring.md
health: ...
retry: ...
logging: ...
```

The secret is read from the environment variable named by `auth.secretEnv`
(default `SPIDER_PROXY_SECRET`). A literal `auth.secret` may be supplied in code
or config for local testing but must not be committed.

## Defaults

| Section | Key | Default |
| --- | --- | --- |
| client | timeoutMs | 25000 |
| client | maxRetries | 2 |
| client | strict | true |
| client | strategy | auto |
| client | concurrency.maxGlobal | 20 |
| client | concurrency.maxPerNode | 5 |
| auth | secretEnv | SPIDER_PROXY_SECRET |
| scheduler | minSamples | 5 |
| scheduler | sampleWindow | 100 |
| scheduler | failureThreshold | 0.5 |
| scheduler | cooldownMs | 30000 |
| scheduler | recoverySuccesses | 3 |
| scheduler | targetLatencyMs | 1000 |
| scheduler | latencyAlpha | 0.2 |
| scheduler | betaAlpha | 1 |
| scheduler | betaBeta | 1 |
| scheduler | openAfterConsecutiveFailures | 3 |
| health | activeProbe | false |
| health | passiveTracking | true |
| retry | retryableMethods | [GET, HEAD, OPTIONS] |
| retry | retryableStatuses | [408, 425, 429, 500, 502, 503, 504] |
| retry | maxAttempts | 3 |
| retry | backoffBaseMs | 200 |
| retry | backoffMaxMs | 3000 |
| retry | jitter | true |
| logging | level | INFO |
| logging | requestMetrics | true |
| logging | sensitiveHeaders | false |

Node defaults: `enabled: true`, `weight: 100`, `region: null`.

## Normalisation used by config contract tests

`tests/fixtures/config` plus `tests/fixtures/config/expected.json` define the
cross-language interpretation contract.

1. Parse the main config file, apply the defaults above, and require
   `version == 1` and a non-empty `auth.keyId`. `nodesFile` and `policiesFile`
   default to `null`. When resolving files, relative paths are resolved against
   the directory of the main config file. `auth.secret` stays `null` in the
   normalised output unless a literal secret was provided in config.
2. Nodes file: require `version == 1`; each node gets `enabled: true` and
   `weight: 100` defaults; `region` is kept as written (or `null`); node ids must
   be unique.
3. Policies file: require `version == 1`. Resolve effective policy defaults:

   ```
   policyDefaults.strategy   = policies.defaults.strategy   ?? client.strategy
   policyDefaults.timeoutMs  = policies.defaults.timeoutMs  ?? client.timeoutMs
   policyDefaults.maxRetries = policies.defaults.maxRetries ?? client.maxRetries
   policyDefaults.affinity   = policies.defaults.affinity   ?? false
   ```

   Resolve each policy entry against the effective defaults (and builtin values
   `match: "suffix"`, `preferredRegions: []`):

   ```
   strategy         = entry.strategy   ?? policyDefaults.strategy
   timeoutMs        = entry.timeoutMs  ?? policyDefaults.timeoutMs
   maxRetries       = entry.maxRetries ?? policyDefaults.maxRetries
   affinity         = entry.affinity   ?? policyDefaults.affinity
   preferredRegions = entry.preferredRegions ?? []
   ```

   When no `policiesFile` is configured, effective defaults equal the client
   settings (`affinity: false`) and `policies` is empty.

## Effective request settings

```
strategy   = request.strategy   ?? matchedPolicy.strategy   ?? policyDefaults.strategy
timeoutMs  = request.timeoutMs  ?? matchedPolicy.timeoutMs  ?? policyDefaults.timeoutMs
maxRetries = request.maxRetries ?? matchedPolicy.maxRetries ?? policyDefaults.maxRetries
affinity   = matchedPolicy.affinity ?? policyDefaults.affinity
```

where `matchedPolicy` is `null` when no domain policy matched. The resulting
values are the ones used for node selection, retry and affinity.
