use std::fs;
use std::path::{Path, PathBuf};
use std::str::FromStr;
use std::sync::atomic::{AtomicUsize, Ordering};

use serde_json::Value;
use spider_proxy::{
    Candidate, DefaultRng, MatchKind, NodeHealth, NodeHealthTracker, NodeState, Policy, ProxyNode,
    Rng, SchedulerConfig, Selector, Strategy, affinity_bucket, filter_candidates, match_policy,
};

fn repo_root() -> PathBuf {
    let manifest = Path::new(env!("CARGO_MANIFEST_DIR"));
    if manifest.join("packages/protocol/test-vectors").exists() {
        manifest.to_path_buf()
    } else {
        manifest.join("../..").canonicalize().expect("repo root")
    }
}

struct SequenceRng {
    values: Vec<f64>,
    index: AtomicUsize,
}

impl SequenceRng {
    fn new(values: Vec<f64>) -> Self {
        SequenceRng {
            values,
            index: AtomicUsize::new(0),
        }
    }
}

impl Rng for SequenceRng {
    fn next_f64(&self) -> f64 {
        let index = self.index.fetch_add(1, Ordering::SeqCst);
        self.values.get(index).copied().unwrap_or(0.0)
    }
}

fn node_from_value(value: &Value) -> ProxyNode {
    let id = value["id"].as_str().expect("node id").to_string();
    ProxyNode {
        endpoint: format!("https://{id}.example.test"),
        region: value
            .get("region")
            .and_then(Value::as_str)
            .map(str::to_string),
        enabled: value
            .get("enabled")
            .and_then(Value::as_bool)
            .unwrap_or(true),
        weight: value.get("weight").and_then(Value::as_f64).unwrap_or(100.0),
        id,
    }
}

fn health_from_value(value: &Value) -> NodeHealth {
    let id = value["id"].as_str().unwrap_or("").to_string();
    if let Some(metrics) = value.get("metrics") {
        let mut health: NodeHealth = serde_json::from_value(metrics.clone()).expect("metrics");
        health.node_id = id;
        return health;
    }
    let mut health = NodeHealth::default();
    health.node_id = id;
    if let Some(state) = value.get("state") {
        health.state = serde_json::from_value(state.clone()).expect("state");
    }
    health.cooldown_until = value.get("cooldownUntil").and_then(Value::as_u64);
    if let Some(requests) = value.get("requests").and_then(Value::as_u64) {
        health.requests = requests;
        health.successes = value.get("successes").and_then(Value::as_u64).unwrap_or(0);
        health.failures = value.get("failures").and_then(Value::as_u64).unwrap_or(0);
        health.latency_ewma_ms = value
            .get("latencyEwmaMs")
            .and_then(Value::as_f64)
            .unwrap_or(0.0);
        health.success_rate = value
            .get("successRate")
            .and_then(Value::as_f64)
            .unwrap_or(0.0);
        health.consecutive_failures = value
            .get("consecutiveFailures")
            .and_then(Value::as_u64)
            .unwrap_or(0) as u32;
        health.consecutive_successes = value
            .get("consecutiveSuccesses")
            .and_then(Value::as_u64)
            .unwrap_or(0) as u32;
    }
    health
}

fn candidates_from_nodes(value: &Value) -> Vec<Candidate> {
    value["nodes"]
        .as_array()
        .expect("nodes array")
        .iter()
        .map(|node_value| Candidate {
            node: node_from_value(node_value),
            health: health_from_value(node_value),
        })
        .collect()
}

fn id_list(value: &Value) -> Vec<String> {
    value
        .as_array()
        .expect("id array")
        .iter()
        .map(|entry| entry.as_str().expect("id").to_string())
        .collect()
}

#[test]
fn scheduler_shared_vectors() {
    let path = repo_root().join("packages/protocol/test-vectors/scheduler.json");
    let raw = fs::read_to_string(&path).expect("read scheduler.json");
    let document: Value = serde_json::from_str(&raw).expect("parse scheduler.json");
    assert_eq!(document["version"], 1);
    let cases = document["cases"].as_array().expect("cases array");
    assert!(!cases.is_empty());

    for case in cases {
        let id = case["id"].as_str().expect("case id");
        match case.get("kind").and_then(Value::as_str) {
            Some("selection") => check_selection(id, case),
            Some("affinity") | Some("affinity_remap") => check_affinity(id, case),
            Some("policy_match") => check_policy_match(id, case),
            Some("health") => check_health(id, case),
            Some("scoring") => check_scoring(id, case),
            Some("eligibility") => check_eligibility(id, case),
            Some(other) => panic!("{id}: unknown case kind {other}"),
            None => check_legacy_case(id, case),
        }
    }
}

fn check_legacy_case(id: &str, case: &Value) {
    let strategy = Strategy::from_str(case["strategy"].as_str().expect("strategy")).unwrap();
    let candidates = candidates_from_nodes(case);
    if case.get("expectedEligible").is_some() {
        let eligible = filter_candidates(&candidates, None, &[]);
        let ids: Vec<String> = eligible.iter().map(|c| c.node.id.clone()).collect();
        assert_eq!(ids, id_list(&case["expectedEligible"]), "{id}: eligible");
    } else if let Some(probabilities) = case.get("expectedProbabilities").and_then(Value::as_object)
    {
        let total: f64 = candidates.iter().map(|c| c.node.weight).sum();
        for (node_id, expected) in probabilities {
            let candidate = candidates
                .iter()
                .find(|c| &c.node.id == node_id)
                .expect("node for probability");
            let probability = candidate.node.weight / total;
            assert!(
                (probability - expected.as_f64().expect("probability")).abs() < 1e-12,
                "{id}: probability for {node_id}"
            );
        }
        let mut selector = Selector::new();
        let rng = SequenceRng::new(vec![0.0, 0.249999, 0.25, 0.999999]);
        let expected_ids = ["a", "a", "b", "b"];
        for expected in expected_ids {
            let chosen = selector
                .select(
                    Strategy::WeightedRandom,
                    &candidates,
                    &SchedulerConfig::default(),
                    &rng,
                )
                .expect("select");
            assert_eq!(chosen.node.id, expected, "{id}: weighted selection");
        }
    } else {
        let expected = id_list(&case["expected"]);
        let mut selector = Selector::new();
        let rng = DefaultRng;
        for expected_id in expected {
            let chosen = selector
                .select(strategy, &candidates, &SchedulerConfig::default(), &rng)
                .expect("select");
            assert_eq!(chosen.node.id, expected_id, "{id}: selection");
        }
    }
}

fn check_selection(id: &str, case: &Value) {
    let strategy = Strategy::from_str(case["strategy"].as_str().expect("strategy")).unwrap();
    let mut config = SchedulerConfig::default();
    if let Some(min_samples) = case.get("minSamples").and_then(Value::as_u64) {
        config.min_samples = min_samples as u32;
    }
    let candidates = candidates_from_nodes(case);
    let rng_values: Vec<f64> = case
        .get("rngValues")
        .and_then(Value::as_array)
        .map(|values| {
            values
                .iter()
                .map(|value| value.as_f64().expect("rng value"))
                .collect()
        })
        .unwrap_or_default();
    let rng = SequenceRng::new(rng_values);
    let mut selector = Selector::new();
    match &case["expected"] {
        Value::String(expected) => {
            let chosen = selector
                .select(strategy, &candidates, &config, &rng)
                .expect("select");
            assert_eq!(&chosen.node.id, expected, "{id}: selection");
        }
        Value::Array(_) => {
            let expected = id_list(&case["expected"]);
            for expected_id in expected {
                let chosen = selector
                    .select(strategy, &candidates, &config, &rng)
                    .expect("select");
                assert_eq!(chosen.node.id, expected_id, "{id}: selection");
            }
        }
        other => panic!("{id}: unexpected expected value {other:?}"),
    }
}

fn check_affinity(id: &str, case: &Value) {
    let candidates = candidates_from_nodes(case);
    let eligible = filter_candidates(&candidates, None, &[]);
    let session_key = case["sessionKey"].as_str().expect("sessionKey");
    let domain = case["domain"].as_str().expect("domain");
    let policy_version = case["policyVersion"].as_u64().expect("policyVersion") as u32;
    let expected = case["expected"].as_str().expect("expected");
    let expected_bucket = case["expectedBucket"].as_u64().expect("expectedBucket") as usize;
    let bucket = affinity_bucket(session_key, domain, policy_version, eligible.len());
    assert_eq!(bucket, expected_bucket, "{id}: affinity bucket");
    assert_eq!(eligible[bucket].node.id, expected, "{id}: affinity node");
    let ids: Vec<&str> = eligible.iter().map(|c| c.node.id.as_str()).collect();
    let mut sorted = ids.clone();
    sorted.sort();
    assert_eq!(ids, sorted, "{id}: candidates sorted by id");
}

fn check_policy_match(id: &str, case: &Value) {
    let policies: Vec<Policy> = case["policies"]
        .as_array()
        .expect("policies")
        .iter()
        .map(|entry| {
            let domain = entry["domain"].as_str().expect("domain");
            let match_kind = entry
                .get("match")
                .map(|value| serde_json::from_value::<MatchKind>(value.clone()).unwrap())
                .unwrap_or(MatchKind::Suffix);
            Policy::new(domain, match_kind)
        })
        .collect();
    for check in case["cases"].as_array().expect("policy cases") {
        let hostname = check["hostname"].as_str().expect("hostname");
        let expected = check["expected"].as_str();
        let actual = match_policy(&policies, hostname).map(|policy| policy.domain.as_str());
        assert_eq!(actual, expected, "{id}: hostname {hostname}");
    }
}

fn check_health(id: &str, case: &Value) {
    let config: SchedulerConfig = serde_json::from_value(case["config"].clone()).expect("config");
    let mut tracker = NodeHealthTracker::new("node", NodeState::Healthy, config);
    for step in case["steps"].as_array().expect("steps") {
        let op = step["op"].as_str().expect("op");
        let now = step["now"].as_u64().expect("now");
        match op {
            "success" => {
                let latency = step["latencyMs"].as_f64().expect("latencyMs");
                tracker.record_success(latency, now);
            }
            "failure" => tracker.record_failure(now),
            "refresh" => tracker.refresh(now),
            other => panic!("{id}: unknown step op {other}"),
        }
        let expected_state = step["expectedState"].as_str().expect("expectedState");
        assert_eq!(
            tracker.state().as_str(),
            expected_state,
            "{id}: state after {op} at {now}"
        );
    }
    let metrics = tracker.metrics();
    let expected: NodeHealth =
        serde_json::from_value(case["finalMetrics"].clone()).expect("finalMetrics");
    assert_eq!(metrics.requests, expected.requests, "{id}: requests");
    assert_eq!(metrics.successes, expected.successes, "{id}: successes");
    assert_eq!(metrics.failures, expected.failures, "{id}: failures");
    assert_eq!(
        metrics.consecutive_failures, expected.consecutive_failures,
        "{id}: consecutiveFailures"
    );
    assert_eq!(
        metrics.consecutive_successes, expected.consecutive_successes,
        "{id}: consecutiveSuccesses"
    );
    assert_eq!(metrics.state, expected.state, "{id}: final state");
    assert!(
        (metrics.latency_ewma_ms - expected.latency_ewma_ms).abs() < 1e-9,
        "{id}: latencyEwmaMs {} vs {}",
        metrics.latency_ewma_ms,
        expected.latency_ewma_ms
    );
    assert!(
        (metrics.success_rate - expected.success_rate).abs() < 1e-9,
        "{id}: successRate {} vs {}",
        metrics.success_rate,
        expected.success_rate
    );
}

fn check_scoring(id: &str, case: &Value) {
    let config: SchedulerConfig = serde_json::from_value(case["config"].clone()).expect("config");
    let candidates = candidates_from_nodes(case);
    let expected_scores = case["expectedScores"].as_object().expect("expectedScores");
    for candidate in &candidates {
        let expected = expected_scores
            .get(&candidate.node.id)
            .and_then(Value::as_f64)
            .expect("expected score");
        let score = candidate.health.score(candidate.node.weight, &config);
        assert!(
            (score - expected).abs() < 1e-9,
            "{id}: score for {} = {score} vs {expected}",
            candidate.node.id
        );
        let standalone =
            spider_proxy::calculate_score(candidate.node.weight, &candidate.health, &config);
        assert!((standalone - score).abs() < 1e-12, "{id}: standalone score");
    }
    let rng = DefaultRng;
    let mut selector = Selector::new();
    let cases = [
        (Strategy::Auto, "expectedAuto"),
        (Strategy::LowestLatency, "expectedLowestLatency"),
        (Strategy::HighestSuccessRate, "expectedHighestSuccessRate"),
    ];
    for (strategy, field) in cases {
        let expected = case[field].as_str().expect(field);
        let chosen = selector
            .select(strategy, &candidates, &config, &rng)
            .expect("select");
        assert_eq!(chosen.node.id, expected, "{id}: {field}");
    }
    let eligible = filter_candidates(&candidates, None, &[]);
    let ids: Vec<String> = eligible.iter().map(|c| c.node.id.clone()).collect();
    assert_eq!(ids, id_list(&case["expectedEligible"]), "{id}: eligible");
}

fn check_eligibility(id: &str, case: &Value) {
    let config = SchedulerConfig::default();
    let mut candidates = Vec::new();
    for node_value in case["nodes"].as_array().expect("nodes") {
        let node = node_from_value(node_value);
        let snapshot = health_from_value(node_value);
        let now = node_value.get("now").and_then(Value::as_u64).unwrap_or(0);
        let mut tracker = NodeHealthTracker::from_snapshot(&snapshot, config.clone());
        tracker.refresh(now);
        let health = tracker.metrics();
        candidates.push(Candidate { node, health });
    }
    for request_case in case["requestCases"].as_array().expect("requestCases") {
        let region = request_case["region"].as_str();
        let preferred: Vec<String> = request_case["preferredRegions"]
            .as_array()
            .map(|regions| {
                regions
                    .iter()
                    .map(|region| region.as_str().expect("region").to_string())
                    .collect()
            })
            .unwrap_or_default();
        let filtered = filter_candidates(&candidates, region, &preferred);
        let ids: Vec<String> = filtered.iter().map(|c| c.node.id.clone()).collect();
        let expected = id_list(&request_case["expected"]);
        assert_eq!(
            ids, expected,
            "{id}: region {region:?} preferred {preferred:?}"
        );
    }
}
