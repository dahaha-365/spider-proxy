//! Node health state machine and scoring per
//! `packages/protocol/scheduler/health-state.md` and `scoring.md`.

use std::collections::VecDeque;

use serde::{Deserialize, Serialize};

use crate::config::SchedulerConfig;

/// Node health state.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize, Default)]
#[serde(rename_all = "snake_case")]
pub enum NodeState {
    #[default]
    Healthy,
    Degraded,
    Open,
    HalfOpen,
    Disabled,
}

impl NodeState {
    pub fn as_str(&self) -> &'static str {
        match self {
            NodeState::Healthy => "healthy",
            NodeState::Degraded => "degraded",
            NodeState::Open => "open",
            NodeState::HalfOpen => "half_open",
            NodeState::Disabled => "disabled",
        }
    }
}

/// Snapshot of node metrics and state. Field names match the shared vectors.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct NodeHealth {
    #[serde(default)]
    pub node_id: String,
    pub requests: u64,
    pub successes: u64,
    pub failures: u64,
    pub latency_ewma_ms: f64,
    pub success_rate: f64,
    pub consecutive_failures: u32,
    pub consecutive_successes: u32,
    pub state: NodeState,
    #[serde(default)]
    pub cooldown_until: Option<u64>,
    #[serde(default)]
    pub last_success_at: Option<u64>,
    #[serde(default)]
    pub last_failure_at: Option<u64>,
}

impl Default for NodeHealth {
    fn default() -> Self {
        NodeHealth {
            node_id: String::new(),
            requests: 0,
            successes: 0,
            failures: 0,
            latency_ewma_ms: 0.0,
            success_rate: 0.0,
            consecutive_failures: 0,
            consecutive_successes: 0,
            state: NodeState::Healthy,
            cooldown_until: None,
            last_success_at: None,
            last_failure_at: None,
        }
    }
}

impl NodeHealth {
    /// Score formula from `scoring.md` for this snapshot with the given node
    /// weight and scheduler configuration.
    pub fn score(&self, weight: f64, config: &SchedulerConfig) -> f64 {
        calculate_score(weight, self, config)
    }
}

/// Compute the deterministic node score:
/// `0.45*S + 0.30*L + 0.15*R + 0.10*W`.
pub fn calculate_score(weight: f64, health: &NodeHealth, config: &SchedulerConfig) -> f64 {
    let s = (health.successes as f64 + config.beta_alpha)
        / (health.requests as f64 + config.beta_alpha + config.beta_beta);
    let target_latency = if config.target_latency_ms > 0.0 {
        config.target_latency_ms
    } else {
        1.0
    };
    let latency = if health.latency_ewma_ms > 0.0 {
        health.latency_ewma_ms
    } else {
        target_latency
    };
    let l = (-latency / target_latency).exp();
    let recovery = config.recovery_successes.max(1) as f64;
    let r = (health.consecutive_successes as f64 / recovery).min(1.0);
    let w = weight.clamp(0.0, 100.0) / 100.0;
    0.45 * s + 0.30 * l + 0.15 * r + 0.10 * w
}

/// Mutable health tracker for one node implementing the health state machine.
#[derive(Debug, Clone)]
pub struct NodeHealthTracker {
    node_id: String,
    config: SchedulerConfig,
    window: VecDeque<bool>,
    requests: u64,
    successes: u64,
    failures: u64,
    latency_ewma_ms: f64,
    consecutive_failures: u32,
    consecutive_successes: u32,
    state: NodeState,
    cooldown_until: Option<u64>,
    last_success_at: Option<u64>,
    last_failure_at: Option<u64>,
}

impl NodeHealthTracker {
    /// Create a tracker in the given initial state.
    pub fn new(
        node_id: impl Into<String>,
        initial_state: NodeState,
        config: SchedulerConfig,
    ) -> Self {
        NodeHealthTracker {
            node_id: node_id.into(),
            config,
            window: VecDeque::new(),
            requests: 0,
            successes: 0,
            failures: 0,
            latency_ewma_ms: 0.0,
            consecutive_failures: 0,
            consecutive_successes: 0,
            state: initial_state,
            cooldown_until: None,
            last_success_at: None,
            last_failure_at: None,
        }
    }

    /// Reconstruct a tracker from a metrics snapshot. The rolling window is
    /// approximated from `requests`, `successes` and `success_rate`; state and
    /// timestamps are preserved exactly.
    pub fn from_snapshot(snapshot: &NodeHealth, config: SchedulerConfig) -> Self {
        let window_len = (snapshot.requests as usize).min(config.sample_window);
        let mut window = VecDeque::with_capacity(window_len);
        let success_count = if snapshot.success_rate > 0.0 {
            ((snapshot.success_rate * window_len as f64).round() as usize).min(window_len)
        } else {
            (snapshot.successes as usize).min(window_len)
        };
        for index in 0..window_len {
            window.push_back(index < success_count);
        }
        NodeHealthTracker {
            node_id: snapshot.node_id.clone(),
            config,
            window,
            requests: snapshot.requests,
            successes: snapshot.successes,
            failures: snapshot.failures,
            latency_ewma_ms: snapshot.latency_ewma_ms,
            consecutive_failures: snapshot.consecutive_failures,
            consecutive_successes: snapshot.consecutive_successes,
            state: snapshot.state,
            cooldown_until: snapshot.cooldown_until,
            last_success_at: snapshot.last_success_at,
            last_failure_at: snapshot.last_failure_at,
        }
    }

    pub fn state(&self) -> NodeState {
        self.state
    }

    pub fn node_id(&self) -> &str {
        &self.node_id
    }

    /// Success rate over the rolling window (0.0 when empty).
    pub fn success_rate(&self) -> f64 {
        if self.window.is_empty() {
            return 0.0;
        }
        let successes = self.window.iter().filter(|is_success| **is_success).count();
        successes as f64 / self.window.len() as f64
    }

    pub fn enough_samples(&self, min_samples: u32) -> bool {
        self.requests >= min_samples as u64
    }

    fn push_window(&mut self, success: bool) {
        self.window.push_back(success);
        while self.window.len() > self.config.sample_window.max(1) {
            self.window.pop_front();
        }
    }

    /// Record a successful attempt with latency in milliseconds.
    pub fn record_success(&mut self, latency_ms: f64, now_ms: u64) {
        self.push_window(true);
        self.requests += 1;
        self.successes += 1;
        self.consecutive_failures = 0;
        self.consecutive_successes = self.consecutive_successes.saturating_add(1);
        if self.requests == 1 {
            self.latency_ewma_ms = latency_ms;
        } else {
            let alpha = self.config.latency_alpha;
            self.latency_ewma_ms = (1.0 - alpha) * self.latency_ewma_ms + alpha * latency_ms;
        }
        self.last_success_at = Some(now_ms);

        match self.state {
            NodeState::HalfOpen => {
                self.state = NodeState::Healthy;
                self.cooldown_until = None;
            }
            NodeState::Degraded => {
                if self.window.len() >= self.config.min_samples as usize
                    && self.success_rate() >= self.config.failure_threshold
                    && self.consecutive_successes >= self.config.recovery_successes
                {
                    self.state = NodeState::Healthy;
                }
            }
            NodeState::Healthy | NodeState::Open | NodeState::Disabled => {}
        }
    }

    /// Record a failed attempt.
    pub fn record_failure(&mut self, now_ms: u64) {
        self.push_window(false);
        self.requests += 1;
        self.failures += 1;
        self.consecutive_failures = self.consecutive_failures.saturating_add(1);
        self.consecutive_successes = 0;
        self.last_failure_at = Some(now_ms);

        match self.state {
            NodeState::HalfOpen => {
                self.state = NodeState::Open;
                self.cooldown_until = Some(now_ms.saturating_add(self.config.cooldown_ms));
            }
            NodeState::Healthy | NodeState::Degraded => {
                let window_len = self.window.len();
                let rate = self.success_rate();
                let enough = window_len >= self.config.min_samples as usize;
                if self.consecutive_failures >= self.config.open_after_consecutive_failures
                    || (enough && rate < self.config.failure_threshold / 2.0)
                {
                    self.state = NodeState::Open;
                    self.cooldown_until = Some(now_ms.saturating_add(self.config.cooldown_ms));
                } else if enough
                    && rate < self.config.failure_threshold
                    && self.state == NodeState::Healthy
                {
                    self.state = NodeState::Degraded;
                }
            }
            NodeState::Open | NodeState::Disabled => {}
        }
    }

    /// Apply the cooldown transition: open -> half_open once cooldown elapsed.
    pub fn refresh(&mut self, now_ms: u64) {
        if self.state == NodeState::Open {
            if let Some(cooldown_until) = self.cooldown_until {
                if now_ms >= cooldown_until {
                    self.state = NodeState::HalfOpen;
                }
            }
        }
    }

    /// Disable the node permanently (until re-enabled in config).
    pub fn disable(&mut self, _now_ms: u64) {
        self.state = NodeState::Disabled;
        self.cooldown_until = None;
    }

    /// Snapshot of the current metrics.
    pub fn metrics(&self) -> NodeHealth {
        NodeHealth {
            node_id: self.node_id.clone(),
            requests: self.requests,
            successes: self.successes,
            failures: self.failures,
            latency_ewma_ms: self.latency_ewma_ms,
            success_rate: self.success_rate(),
            consecutive_failures: self.consecutive_failures,
            consecutive_successes: self.consecutive_successes,
            state: self.state,
            cooldown_until: self.cooldown_until,
            last_success_at: self.last_success_at,
            last_failure_at: self.last_failure_at,
        }
    }

    /// Score from the current metrics.
    pub fn score(&self, weight: f64, config: &SchedulerConfig) -> f64 {
        calculate_score(weight, &self.metrics(), config)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn scoring_uses_expression_from_spec() {
        let config = SchedulerConfig::default();
        let health = NodeHealth {
            node_id: "a".into(),
            requests: 10,
            successes: 9,
            failures: 1,
            latency_ewma_ms: 200.0,
            success_rate: 0.9,
            consecutive_failures: 0,
            consecutive_successes: 5,
            state: NodeState::Healthy,
            cooldown_until: None,
            last_success_at: None,
            last_failure_at: None,
        };
        let score = calculate_score(100.0, &health, &config);
        assert!((score - 0.870619225923).abs() < 1e-9);
    }

    #[test]
    fn disable_and_refresh_edge_cases() {
        let mut tracker = NodeHealthTracker::new("n", NodeState::Open, SchedulerConfig::default());
        tracker.disable(10);
        assert_eq!(tracker.state(), NodeState::Disabled);
        assert_eq!(tracker.node_id(), "n");
        tracker.refresh(1_000_000);
        assert_eq!(tracker.state(), NodeState::Disabled);
        assert_eq!(tracker.success_rate(), 0.0);
        assert!(!tracker.enough_samples(1));
    }

    #[test]
    fn tracker_success_rate_score_and_snapshot_reconstruction() {
        let config = SchedulerConfig::default();
        let mut tracker = NodeHealthTracker::new("a", NodeState::Healthy, config.clone());
        assert!(!tracker.enough_samples(1));
        tracker.record_success(100.0, 1);
        tracker.record_failure(2);
        assert_eq!(tracker.success_rate(), 0.5);
        assert_eq!(tracker.metrics().requests, 2);
        assert!(tracker.enough_samples(2));
        let score = tracker.score(100.0, &config);
        assert!((score - calculate_score(100.0, &tracker.metrics(), &config)).abs() < 1e-12);

        let snapshot = tracker.metrics();
        let restored = NodeHealthTracker::from_snapshot(&snapshot, config);
        assert_eq!(restored.node_id(), "a");
        assert_eq!(restored.state(), NodeState::Healthy);
        assert_eq!(restored.metrics().requests, 2);
        assert_eq!(restored.metrics().successes, 1);
        assert_eq!(restored.metrics().failures, 1);
        assert!((restored.success_rate() - 0.5).abs() < 1e-12);
    }
}
