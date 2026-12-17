import {
  DEFAULT_SCHEDULER_CONFIG,
  type NodeHealth,
  type NodeMetricsSnapshot,
  type NodeState,
  type ProxyNode,
  type SchedulerConfig,
} from "./models.js";

export interface NodeRuntimeInit {
  id: string;
  region?: string | null;
  endpoint?: string;
  enabled?: boolean;
  weight?: number;
  state?: NodeState;
  cooldownUntil?: number | null;
  requests?: number;
  successes?: number;
  failures?: number;
  latencyEwmaMs?: number;
  successRate?: number;
  consecutiveFailures?: number;
  consecutiveSuccesses?: number;
  lastSuccessAt?: number | null;
  lastFailureAt?: number | null;
  metrics?: {
    requests?: number;
    successes?: number;
    failures?: number;
    latencyEwmaMs?: number;
    successRate?: number;
    consecutiveFailures?: number;
    consecutiveSuccesses?: number;
    state?: NodeState;
    cooldownUntil?: number | null;
    lastSuccessAt?: number | null;
    lastFailureAt?: number | null;
    window?: boolean[];
    samples?: boolean[];
  };
}

export class NodeRuntime {
  readonly id: string;
  readonly region: string | null;
  readonly endpoint: string;
  readonly enabled: boolean;
  readonly weight: number;
  readonly config: SchedulerConfig;

  requests = 0;
  successes = 0;
  failures = 0;
  latencyEwmaMs = 0;
  consecutiveFailures = 0;
  consecutiveSuccesses = 0;
  state: NodeState;
  cooldownUntil: number | null = null;
  lastSuccessAt: number | null = null;
  lastFailureAt: number | null = null;
  window: boolean[] = [];

  constructor(init: NodeRuntimeInit, config: SchedulerConfig = DEFAULT_SCHEDULER_CONFIG) {
    this.config = config;
    this.id = init.id;
    this.region = init.region ?? null;
    this.endpoint = init.endpoint ?? "";
    this.enabled = init.enabled ?? true;
    this.weight = init.weight ?? 100;

    const metrics = init.metrics ?? {};
    const requests = metrics.requests ?? init.requests ?? 0;
    const successes = metrics.successes ?? init.successes ?? 0;
    const failures = metrics.failures ?? init.failures ?? (requests > 0 ? Math.max(0, requests - successes) : 0);
    const successRate = metrics.successRate ?? init.successRate;
    this.requests = requests;
    this.successes = successes;
    this.failures = failures;
    this.latencyEwmaMs = metrics.latencyEwmaMs ?? init.latencyEwmaMs ?? 0;
    this.consecutiveFailures = metrics.consecutiveFailures ?? init.consecutiveFailures ?? 0;
    this.consecutiveSuccesses = metrics.consecutiveSuccesses ?? init.consecutiveSuccesses ?? 0;
    this.lastSuccessAt = metrics.lastSuccessAt ?? init.lastSuccessAt ?? null;
    this.lastFailureAt = metrics.lastFailureAt ?? init.lastFailureAt ?? null;
    this.cooldownUntil = metrics.cooldownUntil ?? init.cooldownUntil ?? null;

    const explicitState = metrics.state ?? init.state;
    this.state = explicitState ?? (this.enabled ? "healthy" : "disabled");

    const providedWindow = metrics.window ?? metrics.samples;
    if (Array.isArray(providedWindow)) {
      this.window = providedWindow.map((v) => v === true);
    } else if (requests > 0 || successes > 0 || failures > 0) {
      const length = Math.min(requests, Math.max(1, config.sampleWindow));
      let successCount = Math.min(length, Math.max(0, successes));
      if (successRate !== undefined && requests > config.sampleWindow) {
        successCount = Math.round(Math.max(0, Math.min(1, successRate)) * length);
      }
      const entries: boolean[] = [];
      for (let i = 0; i < length; i += 1) entries.push(i < successCount);
      this.window = entries;
    }
  }

  get successRate(): number {
    if (this.window.length === 0) return 0;
    let count = 0;
    for (const outcome of this.window) {
      if (outcome) count += 1;
    }
    return count / this.window.length;
  }

  enoughSamples(): boolean {
    return this.requests >= this.config.minSamples;
  }

  private pushOutcome(outcome: boolean): void {
    this.window.push(outcome);
    const limit = Math.max(1, this.config.sampleWindow);
    if (this.window.length > limit) {
      this.window.splice(0, this.window.length - limit);
    }
  }

  recordSuccess(latencyMs: number, now: number): void {
    this.pushOutcome(true);
    this.requests += 1;
    this.successes += 1;
    this.consecutiveFailures = 0;
    this.consecutiveSuccesses += 1;
    if (this.requests === 1) {
      this.latencyEwmaMs = latencyMs;
    } else {
      this.latencyEwmaMs =
        (1 - this.config.latencyAlpha) * this.latencyEwmaMs + this.config.latencyAlpha * latencyMs;
    }
    this.lastSuccessAt = now;

    if (this.state === "half_open") {
      this.state = "healthy";
      this.cooldownUntil = null;
    } else if (this.state === "degraded") {
      if (
        this.window.length >= this.config.minSamples &&
        this.successRate >= this.config.failureThreshold &&
        this.consecutiveSuccesses >= this.config.recoverySuccesses
      ) {
        this.state = "healthy";
      }
    }
  }

  recordFailure(now: number): void {
    this.pushOutcome(false);
    this.requests += 1;
    this.failures += 1;
    this.consecutiveFailures += 1;
    this.consecutiveSuccesses = 0;
    this.lastFailureAt = now;

    if (this.state === "half_open") {
      this.state = "open";
      this.cooldownUntil = now + this.config.cooldownMs;
      return;
    }
    if (this.state === "healthy" || this.state === "degraded") {
      const rate = this.successRate;
      if (
        this.consecutiveFailures >= this.config.openAfterConsecutiveFailures ||
        (this.window.length >= this.config.minSamples && rate < this.config.failureThreshold / 2)
      ) {
        this.state = "open";
        this.cooldownUntil = now + this.config.cooldownMs;
      } else if (
        this.state === "healthy" &&
        this.window.length >= this.config.minSamples &&
        rate < this.config.failureThreshold
      ) {
        this.state = "degraded";
      }
    }
  }

  refresh(now: number): void {
    if (this.state === "open" && this.cooldownUntil !== null && now >= this.cooldownUntil) {
      this.state = "half_open";
    }
  }

  disable(_now?: number): void {
    this.state = "disabled";
    this.cooldownUntil = null;
  }

  computeScore(config: SchedulerConfig = this.config): number {
    const S = (this.successes + config.betaAlpha) / (this.requests + config.betaAlpha + config.betaBeta);
    const latency = this.latencyEwmaMs > 0 ? this.latencyEwmaMs : config.targetLatencyMs;
    const L = Math.exp(-latency / config.targetLatencyMs);
    const R = Math.min(1, this.consecutiveSuccesses / config.recoverySuccesses);
    const W = Math.min(100, Math.max(0, this.weight)) / 100;
    return 0.45 * S + 0.30 * L + 0.15 * R + 0.10 * W;
  }

  snapshot(): NodeHealth {
    return {
      nodeId: this.id,
      requests: this.requests,
      successes: this.successes,
      failures: this.failures,
      latencyEwmaMs: this.latencyEwmaMs,
      successRate: this.successRate,
      consecutiveFailures: this.consecutiveFailures,
      consecutiveSuccesses: this.consecutiveSuccesses,
      state: this.state,
      cooldownUntil: this.cooldownUntil,
      lastSuccessAt: this.lastSuccessAt,
      lastFailureAt: this.lastFailureAt,
    };
  }

  toNode(): ProxyNode {
    return {
      id: this.id,
      region: this.region,
      endpoint: this.endpoint,
      enabled: this.enabled,
      weight: this.weight,
    };
  }
}
