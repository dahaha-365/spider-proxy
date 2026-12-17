import { errorInfo } from "./errors.js";
import type { RetryConfig } from "./models.js";

export type RetryOutcome =
  | { kind: "gateway_error"; code: string }
  | { kind: "target_status"; status: number }
  | { kind: "success"; status?: number };

export function shouldRetry(
  method: string,
  outcome: RetryOutcome,
  attempt: number,
  maxAttempts: number,
  idempotent: boolean,
  deadlineExceeded: boolean,
  config: RetryConfig,
): boolean {
  const upperMethod = String(method).toUpperCase();
  const retryableMethods = config.retryableMethods.map((m) => String(m).toUpperCase());
  const secureReplay = idempotent === true || retryableMethods.includes(upperMethod);
  if (attempt >= maxAttempts) return false;
  if (deadlineExceeded) return false;
  if (outcome.kind === "success") return false;
  if (outcome.kind === "gateway_error") {
    if (!secureReplay) return false;
    const info = errorInfo(outcome.code);
    return Boolean(info && info.retryable && info.canRetry);
  }
  if (outcome.kind === "target_status") {
    return secureReplay && config.retryableStatuses.includes(outcome.status);
  }
  return false;
}

export function computeBackoffMs(
  attempt: number,
  config: Pick<RetryConfig, "backoffBaseMs" | "backoffMaxMs" | "jitter">,
  rng: () => number = Math.random,
): number {
  const exponent = Math.max(0, attempt - 1);
  const base = Math.min(config.backoffMaxMs, config.backoffBaseMs * Math.pow(2, exponent));
  if (!config.jitter) return base;
  const raw = rng();
  const r = Number.isFinite(raw) ? Math.max(0, Math.min(raw, 0.9999999999999999)) : 0;
  return Math.floor(r * base);
}
