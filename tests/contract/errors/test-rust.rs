use std::fs;
use std::path::{Path, PathBuf};

use serde_json::Value;
use spider_proxy::{ProxyError, error_info};

fn repo_root() -> PathBuf {
    let manifest = Path::new(env!("CARGO_MANIFEST_DIR"));
    if manifest.join("packages/protocol/test-vectors").exists() {
        manifest.to_path_buf()
    } else {
        manifest.join("../..").canonicalize().expect("repo root")
    }
}

#[test]
fn errors_shared_vectors() {
    let path = repo_root().join("packages/protocol/test-vectors/errors.json");
    let raw = fs::read_to_string(&path).expect("read errors.json");
    let document: Value = serde_json::from_str(&raw).expect("parse errors.json");
    assert_eq!(document["version"], 1);
    let entries = document["errors"].as_array().expect("errors array");
    assert!(!entries.is_empty(), "errors vectors must not be empty");

    for entry in entries {
        let code = entry["code"].as_str().expect("code");
        let http_status = entry["httpStatus"].as_u64().expect("httpStatus") as u16;
        let retryable = entry["retryable"].as_bool().expect("retryable");
        let can_retry = entry["canRetry"].as_bool().expect("canRetry");
        let can_switch_node = entry["canSwitchNode"].as_bool().expect("canSwitchNode");
        let exception = entry["exception"].as_str().expect("exception");

        let info = error_info(code).unwrap_or_else(|| panic!("{code}: missing error_info"));
        assert_eq!(info.code, code);
        assert_eq!(info.http_status, http_status);
        assert_eq!(info.retryable, retryable);
        assert_eq!(info.can_retry, can_retry);
        assert_eq!(info.can_switch_node, can_switch_node);
        assert_eq!(info.exception, exception);

        let error = ProxyError::from_code(code, "boom", Some("req-1".to_string()));
        assert_eq!(error.code(), code, "{code}: code()");
        assert_eq!(error.retryable(), retryable, "{code}: retryable()");
        assert_eq!(
            error.http_status(),
            Some(http_status),
            "{code}: http_status()"
        );
        assert_eq!(error.request_id(), Some("req-1"), "{code}: request_id()");
        assert_eq!(error.message(), "boom", "{code}: message()");
        assert_eq!(
            error.exception_name(),
            exception,
            "{code}: exception variant"
        );
        let variant_matches = match exception {
            "AuthenticationError" => matches!(error, ProxyError::AuthenticationError(_)),
            "InvalidRequestError" => matches!(error, ProxyError::InvalidRequestError(_)),
            "SecurityError" => matches!(error, ProxyError::SecurityError(_)),
            "PayloadTooLargeError" => matches!(error, ProxyError::PayloadTooLargeError(_)),
            "UpstreamError" => matches!(error, ProxyError::UpstreamError(_)),
            "RateLimitedError" => matches!(error, ProxyError::RateLimitedError(_)),
            "GatewayError" => matches!(error, ProxyError::GatewayError(_)),
            other => panic!("{code}: unexpected exception {other}"),
        };
        assert!(variant_matches, "{code}: wrong ProxyError variant");
    }

    assert!(error_info("DOES_NOT_EXIST").is_none());
    let unknown = ProxyError::from_code("DOES_NOT_EXIST", "unknown", None);
    assert!(matches!(unknown, ProxyError::GatewayError(_)));
    assert_eq!(unknown.code(), "DOES_NOT_EXIST");
    assert!(!unknown.retryable());
    assert_eq!(unknown.http_status(), None);
}
