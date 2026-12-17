use std::fs;
use std::path::{Path, PathBuf};

use serde_json::Value;
use spider_proxy::{
    AuthConfig, ClientConfig, ConcurrencyConfig, HealthConfig, LoggingConfig, MatchKind,
    PolicyDefaults, RetryConfig, SchedulerConfig, Strategy, load_config_file, load_config_from_str,
};

fn repo_root() -> PathBuf {
    let manifest = Path::new(env!("CARGO_MANIFEST_DIR"));
    if manifest.join("packages/protocol/test-vectors").exists() {
        manifest.to_path_buf()
    } else {
        manifest.join("../..").canonicalize().expect("repo root")
    }
}

fn assert_json_eq(actual: &Value, expected: &Value, path: &str) {
    match (actual, expected) {
        (Value::Object(actual_map), Value::Object(expected_map)) => {
            let mut actual_keys: Vec<&String> = actual_map.keys().collect();
            let mut expected_keys: Vec<&String> = expected_map.keys().collect();
            actual_keys.sort();
            expected_keys.sort();
            assert_eq!(actual_keys, expected_keys, "{path}: object keys");
            for key in expected_keys {
                assert_json_eq(
                    &actual_map[key],
                    &expected_map[key],
                    &format!("{path}.{key}"),
                );
            }
        }
        (Value::Array(actual_array), Value::Array(expected_array)) => {
            assert_eq!(
                actual_array.len(),
                expected_array.len(),
                "{path}: array length"
            );
            for (index, (actual_item, expected_item)) in
                actual_array.iter().zip(expected_array.iter()).enumerate()
            {
                assert_json_eq(actual_item, expected_item, &format!("{path}[{index}]"));
            }
        }
        (Value::Number(actual_number), Value::Number(expected_number)) => {
            let actual_value = actual_number.as_f64().expect("actual number");
            let expected_value = expected_number.as_f64().expect("expected number");
            assert!(
                (actual_value - expected_value).abs() < 1e-9,
                "{path}: numeric value {actual_value} vs {expected_value}"
            );
        }
        _ => assert_eq!(actual, expected, "{path}: value"),
    }
}

#[test]
fn config_fixture_matches_expected_normalisation() {
    let root = repo_root();
    let resolved = load_config_file(root.join("tests/fixtures/config/spider-proxy.yaml"))
        .expect("load fixture config");
    let actual = serde_json::to_value(&resolved).expect("serialize resolved config");
    let expected_raw = fs::read_to_string(root.join("tests/fixtures/config/expected.json"))
        .expect("read expected.json");
    let expected: Value = serde_json::from_str(&expected_raw).expect("parse expected.json");
    assert_json_eq(&actual, &expected, "root");
    assert_eq!(resolved.policy_version, 1);
    assert_eq!(resolved.policies.len(), 2);
    assert_eq!(resolved.nodes.len(), 2);
}

#[test]
fn config_defaults_when_fields_are_omitted() {
    let yaml = "version: 1\nauth:\n  keyId: default-key\n";
    let resolved = load_config_from_str(yaml, Path::new(".")).expect("minimal config");
    assert_eq!(resolved.config.client, ClientConfig::default());
    assert_eq!(
        resolved.config.client.concurrency,
        ConcurrencyConfig {
            max_global: 20,
            max_per_node: 5
        }
    );
    assert_eq!(resolved.config.client.strategy, Strategy::Auto);
    assert_eq!(
        resolved.config.auth,
        AuthConfig {
            key_id: "default-key".to_string(),
            secret_env: "SPIDER_PROXY_SECRET".to_string(),
            secret: None,
        }
    );
    assert_eq!(resolved.config.nodes_file, None);
    assert_eq!(resolved.config.policies_file, None);
    assert_eq!(resolved.config.scheduler, SchedulerConfig::default());
    assert_eq!(resolved.config.health, HealthConfig::default());
    assert_eq!(resolved.config.retry, RetryConfig::default());
    let retry = &resolved.config.retry;
    assert_eq!(retry.retryable_methods, vec!["GET", "HEAD", "OPTIONS"]);
    assert_eq!(
        retry.retryable_statuses,
        vec![408, 425, 429, 500, 502, 503, 504]
    );
    assert_eq!(resolved.config.logging, LoggingConfig::default());
    assert!(resolved.nodes.is_empty());
    assert!(resolved.policies.is_empty());
    assert_eq!(
        resolved.policy_defaults,
        PolicyDefaults {
            strategy: Strategy::Auto,
            timeout_ms: 25000,
            max_retries: 2,
            affinity: false,
        }
    );
    assert_eq!(resolved.policy_version, 1);
}

#[test]
fn config_rejects_invalid_documents() {
    let wrong_version = "version: 2\nauth:\n  keyId: k\n";
    assert!(load_config_from_str(wrong_version, Path::new(".")).is_err());

    let missing_key_id = "version: 1\nauth:\n  keyId: \"\"\n";
    assert!(load_config_from_str(missing_key_id, Path::new(".")).is_err());

    let unknown_field = "version: 1\nauth:\n  keyId: k\nextra: true\n";
    assert!(load_config_from_str(unknown_field, Path::new(".")).is_err());
}

#[test]
fn policy_matching_kind_defaults_to_suffix() {
    let policy = spider_proxy::Policy::new("example.com", MatchKind::Suffix);
    assert!(policy.matches_hostname("a.example.com"));
    assert!(policy.matches_hostname("example.com"));
    assert!(!policy.matches_hostname("notexample.com"));
    assert!(
        !spider_proxy::Policy::new("example.com", MatchKind::Exact)
            .matches_hostname("a.example.com")
    );
}
