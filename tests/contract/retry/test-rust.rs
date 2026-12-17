use std::fs;
use std::path::{Path, PathBuf};

use serde_json::Value;
use spider_proxy::{RetryConfig, RetryOutcome, compute_backoff_ms, should_retry};

fn repo_root() -> PathBuf {
    let manifest = Path::new(env!("CARGO_MANIFEST_DIR"));
    if manifest.join("packages/protocol/test-vectors").exists() {
        manifest.to_path_buf()
    } else {
        manifest.join("../..").canonicalize().expect("repo root")
    }
}

#[test]
fn retry_shared_vectors() {
    let path = repo_root().join("packages/protocol/test-vectors/retry.json");
    let raw = fs::read_to_string(&path).expect("read retry.json");
    let document: Value = serde_json::from_str(&raw).expect("parse retry.json");
    assert_eq!(document["version"], 1);

    let config: RetryConfig =
        serde_json::from_value(document["config"].clone()).expect("retry config");

    for case in document["cases"].as_array().expect("cases") {
        let id = case["id"].as_str().expect("id");
        let method = case["method"].as_str().expect("method");
        let attempt = case["attempt"].as_u64().expect("attempt") as u32;
        let max_attempts = case["maxAttempts"].as_u64().expect("maxAttempts") as u32;
        let idempotent = case["idempotent"].as_bool().expect("idempotent");
        let deadline_exceeded = case["deadlineExceeded"]
            .as_bool()
            .expect("deadlineExceeded");
        let expected = case["expected"].as_bool().expect("expected");
        let outcome_value = &case["outcome"];
        let outcome = match outcome_value["kind"].as_str().expect("outcome kind") {
            "gateway_error" => RetryOutcome::GatewayError {
                code: outcome_value["code"].as_str().expect("code").to_string(),
            },
            "target_status" => RetryOutcome::TargetStatus {
                status: outcome_value["status"].as_u64().expect("status") as u16,
            },
            "success" => RetryOutcome::Success,
            other => panic!("{id}: unknown outcome kind {other}"),
        };
        let actual = should_retry(
            method,
            &outcome,
            attempt,
            max_attempts,
            idempotent,
            deadline_exceeded,
            &config,
        );
        assert_eq!(actual, expected, "{id}: should_retry");
    }

    for case in document["backoffCases"].as_array().expect("backoffCases") {
        let id = case["id"].as_str().expect("id");
        let attempt = case["attempt"].as_u64().expect("attempt") as u32;
        let rng = case["rng"].as_f64().expect("rng");
        let expected = case["expectedMs"].as_u64().expect("expectedMs");
        let backoff_config = RetryConfig {
            backoff_base_ms: case["backoffBaseMs"].as_u64().expect("backoffBaseMs"),
            backoff_max_ms: case["backoffMaxMs"].as_u64().expect("backoffMaxMs"),
            jitter: case["jitter"].as_bool().expect("jitter"),
            ..RetryConfig::default()
        };
        let actual = compute_backoff_ms(attempt, &backoff_config, rng);
        assert_eq!(actual, expected, "{id}: backoff");
    }
}
