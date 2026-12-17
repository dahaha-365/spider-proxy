export type Strategy =
  | "auto"
  | "round_robin"
  | "random"
  | "weighted_random"
  | "lowest_latency"
  | "highest_success_rate";

export const STRATEGIES: readonly Strategy[] = [
  "auto",
  "round_robin",
  "random",
  "weighted_random",
  "lowest_latency",
  "highest_success_rate",
] as const;

export function isStrategy(value: unknown): value is Strategy {
  return typeof value === "string" && (STRATEGIES as readonly string[]).includes(value);
}

export const SUPPORTED_METHODS = [
  "GET",
  "HEAD",
  "POST",
  "PUT",
  "PATCH",
  "DELETE",
  "OPTIONS",
] as const;

export type SupportedMethod = (typeof SUPPORTED_METHODS)[number];

export function isSupportedMethod(value: unknown): value is SupportedMethod {
  return typeof value === "string" && (SUPPORTED_METHODS as readonly string[]).includes(value.toUpperCase());
}

export type NodeState = "healthy" | "degraded" | "open" | "half_open" | "disabled";

export interface ProxyNode {
  id: string;
  region: string | null;
  endpoint: string;
  enabled: boolean;
  weight: number;
}

export interface ProxyNodeInput {
  id: string;
  endpoint: string;
  region?: string | null;
  enabled?: boolean;
  weight?: number;
}

export interface NodeMetricsSnapshot {
  nodeId: string;
  requests: number;
  successes: number;
  failures: number;
  latencyEwmaMs: number;
  successRate: number;
  consecutiveFailures: number;
  consecutiveSuccesses: number;
  state: NodeState;
  cooldownUntil: number | null;
  lastSuccessAt: number | null;
  lastFailureAt: number | null;
}

export type NodeHealth = NodeMetricsSnapshot;

export interface ProxyStats {
  requests: number;
  successes: number;
  failures: number;
  retries: number;
  attempts: number;
  gatewayErrors: number;
  targetErrors: number;
}

export interface SchedulerConfig {
  minSamples: number;
  sampleWindow: number;
  failureThreshold: number;
  cooldownMs: number;
  recoverySuccesses: number;
  targetLatencyMs: number;
  latencyAlpha: number;
  betaAlpha: number;
  betaBeta: number;
  openAfterConsecutiveFailures: number;
}

export const DEFAULT_SCHEDULER_CONFIG: SchedulerConfig = {
  minSamples: 5,
  sampleWindow: 100,
  failureThreshold: 0.5,
  cooldownMs: 30000,
  recoverySuccesses: 3,
  targetLatencyMs: 1000,
  latencyAlpha: 0.2,
  betaAlpha: 1,
  betaBeta: 1,
  openAfterConsecutiveFailures: 3,
};

export interface RetryConfig {
  retryableMethods: string[];
  retryableStatuses: number[];
  maxAttempts: number;
  backoffBaseMs: number;
  backoffMaxMs: number;
  jitter: boolean;
}

export const DEFAULT_RETRY_CONFIG: RetryConfig = {
  retryableMethods: ["GET", "HEAD", "OPTIONS"],
  retryableStatuses: [408, 425, 429, 500, 502, 503, 504],
  maxAttempts: 3,
  backoffBaseMs: 200,
  backoffMaxMs: 3000,
  jitter: true,
};
