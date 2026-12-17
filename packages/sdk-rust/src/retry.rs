//! Retry decision table and backoff computation per
//! `packages/protocol/scheduler/retry.md`.

use crate::config::RetryConfig;
use crate::error::error_info;

/// Outcome of a single attempt used by the retry decision.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum RetryOutcome {
    GatewayError { code: String },
    TargetStatus { status: u16 },
    Success,
}

/// Deterministic retry decision matching `retry.json` cases.
#[allow(clippy::too_many_arguments)]
pub fn should_retry(
    method: &str,
    outcome: &RetryOutcome,
    attempt: u32,
    max_attempts: u32,
    idempotent: bool,
    deadline_exceeded: bool,
    config: &RetryConfig,
) -> bool {
    if attempt >= max_attempts {
        return false;
    }
    if deadline_exceeded {
        return false;
    }
    let method_upper = method.trim().to_ascii_uppercase();
    let method_retryable = config
        .retryable_methods
        .iter()
        .any(|allowed| allowed.eq_ignore_ascii_case(&method_upper));
    let secure_replay = method_retryable || idempotent;
    if !secure_replay {
        return false;
    }
    match outcome {
        RetryOutcome::Success => false,
        RetryOutcome::GatewayError { code } => error_info(code)
            .map(|info| info.retryable && info.can_retry)
            .unwrap_or(false),
        RetryOutcome::TargetStatus { status } => config.retryable_statuses.contains(status),
    }
}

/// Compute backoff for a failed attempt (1-based):
/// `base = min(backoffMaxMs, backoffBaseMs * 2^(attempt-1))`;
/// with jitter, `floor(rng * base)`.
pub fn compute_backoff_ms(attempt: u32, config: &RetryConfig, rng_value: f64) -> u64 {
    let exponent = attempt.saturating_sub(1).min(63);
    let scaled = config.backoff_base_ms.saturating_mul(1u64 << exponent);
    let base = scaled.min(config.backoff_max_ms);
    if config.jitter {
        let value = if rng_value.is_finite() {
            rng_value.clamp(0.0, 1.0)
        } else {
            0.0
        };
        ((value * base as f64).floor() as u64).min(base)
    } else {
        base
    }
}
