//! Deterministic node eligibility, affinity and selection strategies per
//! `packages/protocol/scheduler/scoring.md`.

use std::collections::HashSet;

use sha2::{Digest, Sha256};

use crate::config::{SchedulerConfig, Strategy};
use crate::error::ProxyError;
use crate::health::{NodeHealth, NodeHealthTracker, NodeState, calculate_score};
use crate::models::ProxyNode;

/// Injectable random source returning floats in `[0, 1)`.
pub trait Rng: Send + Sync {
    fn next_f64(&self) -> f64;
}

/// Default RNG backed by thread-local randomness.
#[derive(Debug, Default, Clone, Copy)]
pub struct DefaultRng;

impl Rng for DefaultRng {
    fn next_f64(&self) -> f64 {
        rand::random::<f64>()
    }
}

/// A schedulable node snapshot: node configuration plus health metrics.
#[derive(Debug, Clone)]
pub struct Candidate {
    pub node: ProxyNode,
    pub health: NodeHealth,
}

fn health_eligible(node: &ProxyNode, health: &NodeHealth) -> bool {
    node.enabled
        && node.weight > 0.0
        && matches!(
            health.state,
            NodeState::Healthy | NodeState::Degraded | NodeState::HalfOpen
        )
}

fn sort_by_id(candidates: &mut [Candidate]) {
    candidates.sort_by(|a, b| a.node.id.cmp(&b.node.id));
}

/// Apply eligibility, explicit region, preferredRegions filtering and
/// deterministic id ordering. Candidates are assumed to have been refreshed.
pub fn filter_candidates(
    candidates: &[Candidate],
    region: Option<&str>,
    preferred_regions: &[String],
) -> Vec<Candidate> {
    let base: Vec<Candidate> = candidates
        .iter()
        .filter(|candidate| health_eligible(&candidate.node, &candidate.health))
        .cloned()
        .collect();

    let mut selected: Vec<Candidate> = match region {
        Some(region) => base
            .iter()
            .filter(|candidate| candidate.node.region.as_deref() == Some(region))
            .cloned()
            .collect(),
        None => base,
    };

    if !preferred_regions.is_empty() && !selected.is_empty() {
        let has_preferred = selected.iter().any(|candidate| {
            candidate
                .node
                .region
                .as_deref()
                .map(|region| {
                    preferred_regions
                        .iter()
                        .any(|preferred| preferred == region)
                })
                .unwrap_or(false)
        });
        if has_preferred {
            selected.retain(|candidate| {
                candidate
                    .node
                    .region
                    .as_deref()
                    .map(|region| {
                        preferred_regions
                            .iter()
                            .any(|preferred| preferred == region)
                    })
                    .unwrap_or(false)
            });
        }
    }

    sort_by_id(&mut selected);
    selected
}

/// Session affinity bucket:
/// `uint32_be(SHA-256(sessionKey + "\n" + hostname + "\n" + policyVersion)[0..4]) % count`.
pub fn affinity_bucket(
    session_key: &str,
    hostname: &str,
    policy_version: u32,
    candidate_count: usize,
) -> usize {
    if candidate_count == 0 {
        return 0;
    }
    let mut hasher = Sha256::new();
    hasher.update(format!("{session_key}\n{hostname}\n{policy_version}").as_bytes());
    let digest = hasher.finalize();
    let value = u32::from_be_bytes([digest[0], digest[1], digest[2], digest[3]]);
    (value as usize) % candidate_count
}

fn pick_random_index(rng_value: f64, count: usize) -> usize {
    if count == 0 {
        return 0;
    }
    let scaled = if rng_value.is_finite() {
        rng_value * count as f64
    } else {
        0.0
    };
    let index = scaled.floor() as i64;
    if index < 0 {
        0
    } else if index >= count as i64 {
        count - 1
    } else {
        index as usize
    }
}

fn pick_highest_weight(candidates: &[Candidate]) -> &Candidate {
    let mut best = &candidates[0];
    for candidate in &candidates[1..] {
        if candidate.node.weight > best.node.weight {
            best = candidate;
        }
    }
    best
}

/// Stateful selection helper. Candidates are sorted by id before every pick.
#[derive(Debug, Clone, Default)]
pub struct Selector {
    cursor: usize,
}

impl Selector {
    pub fn new() -> Self {
        Selector { cursor: 0 }
    }

    /// Select one candidate according to the strategy.
    pub fn select(
        &mut self,
        strategy: Strategy,
        candidates: &[Candidate],
        config: &SchedulerConfig,
        rng: &dyn Rng,
    ) -> Result<Candidate, ProxyError> {
        if candidates.is_empty() {
            return Err(ProxyError::NoHealthyNodesError {
                message: "no eligible proxy nodes".to_string(),
            });
        }
        let mut ordered = candidates.to_vec();
        sort_by_id(&mut ordered);

        let chosen = match strategy {
            Strategy::RoundRobin => {
                let index = self.cursor % ordered.len();
                self.cursor = self.cursor.wrapping_add(1);
                ordered[index].clone()
            }
            Strategy::Random => {
                let value = rng.next_f64();
                ordered[pick_random_index(value, ordered.len())].clone()
            }
            Strategy::WeightedRandom => {
                let total: f64 = ordered.iter().map(|candidate| candidate.node.weight).sum();
                let value = rng.next_f64();
                let target = value * total;
                let mut cumulative = 0.0;
                let mut picked = ordered.last().expect("non-empty").clone();
                if total > 0.0 {
                    for candidate in &ordered {
                        cumulative += candidate.node.weight;
                        if target < cumulative {
                            picked = candidate.clone();
                            break;
                        }
                    }
                }
                picked
            }
            Strategy::LowestLatency => {
                let min_samples = config.min_samples as u64;
                let enough: Vec<&Candidate> = ordered
                    .iter()
                    .filter(|candidate| candidate.health.requests >= min_samples)
                    .collect();
                if enough.is_empty() {
                    pick_highest_weight(&ordered).clone()
                } else {
                    let mut best = enough[0];
                    for candidate in &enough[1..] {
                        let better_latency =
                            candidate.health.latency_ewma_ms < best.health.latency_ewma_ms;
                        let tie_latency =
                            candidate.health.latency_ewma_ms == best.health.latency_ewma_ms;
                        if better_latency
                            || (tie_latency && candidate.node.weight > best.node.weight)
                        {
                            best = candidate;
                        }
                    }
                    best.clone()
                }
            }
            Strategy::HighestSuccessRate => {
                let min_samples = config.min_samples as u64;
                let enough: Vec<&Candidate> = ordered
                    .iter()
                    .filter(|candidate| candidate.health.requests >= min_samples)
                    .collect();
                if enough.is_empty() {
                    pick_highest_weight(&ordered).clone()
                } else {
                    let mut best = enough[0];
                    for candidate in &enough[1..] {
                        let better_rate = candidate.health.success_rate > best.health.success_rate;
                        let tie_rate = candidate.health.success_rate == best.health.success_rate;
                        let better_latency = tie_rate
                            && candidate.health.latency_ewma_ms < best.health.latency_ewma_ms;
                        let tie_latency = tie_rate
                            && candidate.health.latency_ewma_ms == best.health.latency_ewma_ms;
                        let better_weight = tie_latency && candidate.node.weight > best.node.weight;
                        if better_rate || better_latency || better_weight {
                            best = candidate;
                        }
                    }
                    best.clone()
                }
            }
            Strategy::Auto => {
                let min_samples = config.min_samples as u64;
                let enough: Vec<&Candidate> = ordered
                    .iter()
                    .filter(|candidate| candidate.health.requests >= min_samples)
                    .collect();
                if enough.is_empty() {
                    pick_highest_weight(&ordered).clone()
                } else {
                    let mut best = enough[0];
                    let mut best_score = calculate_score(best.node.weight, &best.health, config);
                    for candidate in &enough[1..] {
                        let score =
                            calculate_score(candidate.node.weight, &candidate.health, config);
                        if score > best_score {
                            best = candidate;
                            best_score = score;
                        }
                    }
                    best.clone()
                }
            }
        };
        Ok(chosen)
    }
}

/// Options for one scheduler selection.
pub struct SelectionOptions<'a> {
    pub strategy: Strategy,
    pub region: Option<&'a str>,
    pub preferred_regions: &'a [String],
    pub affinity: bool,
    pub session_key: Option<&'a str>,
    pub hostname: &'a str,
    pub policy_version: u32,
    pub exclude_node: Option<&'a str>,
    pub now_ms: u64,
}

struct SchedulerEntry {
    node: ProxyNode,
    tracker: NodeHealthTracker,
}

/// Mutable in-memory node registry and scheduler used by the client.
pub struct Scheduler {
    config: SchedulerConfig,
    entries: Vec<SchedulerEntry>,
    selector: Selector,
}

impl Scheduler {
    /// Create a scheduler with fresh health state. Disabled nodes start in
    /// `disabled`; all other nodes start `healthy`.
    pub fn new(nodes: Vec<ProxyNode>, config: SchedulerConfig) -> Result<Self, ProxyError> {
        let mut seen = HashSet::new();
        let mut entries = Vec::with_capacity(nodes.len());
        for node in nodes {
            if !seen.insert(node.id.clone()) {
                return Err(ProxyError::config(format!(
                    "duplicate node id: {}",
                    node.id
                )));
            }
            let initial_state = if node.enabled {
                NodeState::Healthy
            } else {
                NodeState::Disabled
            };
            let tracker = NodeHealthTracker::new(node.id.clone(), initial_state, config.clone());
            entries.push(SchedulerEntry { node, tracker });
        }
        Ok(Scheduler {
            config,
            entries,
            selector: Selector::new(),
        })
    }

    /// Node configurations in their original order.
    pub fn nodes(&self) -> Vec<ProxyNode> {
        self.entries
            .iter()
            .map(|entry| entry.node.clone())
            .collect()
    }

    /// Health snapshots in node order.
    pub fn health(&self) -> Vec<NodeHealth> {
        self.entries
            .iter()
            .map(|entry| entry.tracker.metrics())
            .collect()
    }

    pub(crate) fn record_success(&mut self, node_id: &str, latency_ms: f64, now_ms: u64) {
        if let Some(entry) = self
            .entries
            .iter_mut()
            .find(|entry| entry.node.id == node_id)
        {
            entry.tracker.record_success(latency_ms, now_ms);
        }
    }

    pub(crate) fn record_failure(&mut self, node_id: &str, now_ms: u64) {
        if let Some(entry) = self
            .entries
            .iter_mut()
            .find(|entry| entry.node.id == node_id)
        {
            entry.tracker.record_failure(now_ms);
        }
    }

    /// Run eligibility refresh, optional exclusion, affinity and strategy
    /// selection.
    pub fn select(
        &mut self,
        options: &SelectionOptions<'_>,
        rng: &dyn Rng,
    ) -> Result<Candidate, ProxyError> {
        for entry in &mut self.entries {
            entry.tracker.refresh(options.now_ms);
        }
        let snapshots: Vec<Candidate> = self
            .entries
            .iter()
            .map(|entry| Candidate {
                node: entry.node.clone(),
                health: entry.tracker.metrics(),
            })
            .collect();
        let mut eligible = filter_candidates(&snapshots, options.region, options.preferred_regions);
        if let Some(exclude) = options.exclude_node {
            let filtered: Vec<Candidate> = eligible
                .iter()
                .filter(|candidate| candidate.node.id != exclude)
                .cloned()
                .collect();
            if !filtered.is_empty() {
                eligible = filtered;
            }
        }
        if eligible.is_empty() {
            return Err(ProxyError::NoHealthyNodesError {
                message: "no eligible proxy nodes".to_string(),
            });
        }
        if options.affinity {
            if let Some(session_key) = options.session_key {
                let bucket = affinity_bucket(
                    session_key,
                    options.hostname,
                    options.policy_version,
                    eligible.len(),
                );
                return Ok(eligible[bucket].clone());
            }
        }
        self.selector
            .select(options.strategy, &eligible, &self.config, rng)
    }
}
