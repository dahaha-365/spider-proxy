use std::fs;
use std::path::{Path, PathBuf};

use serde_json::Value;
use spider_proxy::{
    auth_headers, canonical_request, compute_content_sha256, sign_canonical, sign_request,
};

fn repo_root() -> PathBuf {
    let manifest = Path::new(env!("CARGO_MANIFEST_DIR"));
    if manifest.join("packages/protocol/test-vectors").exists() {
        manifest.to_path_buf()
    } else {
        manifest.join("../..").canonicalize().expect("repo root")
    }
}

#[test]
fn hmac_shared_vectors() {
    let path = repo_root().join("packages/protocol/test-vectors/hmac.json");
    let raw = fs::read_to_string(&path).expect("read hmac.json");
    let document: Value = serde_json::from_str(&raw).expect("parse hmac.json");
    assert_eq!(document["version"], 1);
    let vectors = document["vectors"].as_array().expect("vectors array");
    assert!(!vectors.is_empty(), "hmac vectors must not be empty");

    for vector in vectors {
        let id = vector["id"].as_str().expect("id");
        let secret = vector["secret"].as_str().expect("secret");
        let method = vector["method"].as_str().expect("method");
        let path = vector["path"].as_str().expect("path");
        let timestamp = vector["timestamp"].as_str().expect("timestamp");
        let nonce = vector["nonce"].as_str().expect("nonce");
        let body = vector["body"].as_str().expect("body");
        let body_sha256 = vector["bodySha256"].as_str().expect("bodySha256");
        let canonical = vector["canonical"].as_str().expect("canonical");
        let signature = vector["signature"].as_str().expect("signature");

        assert_eq!(
            compute_content_sha256(body.as_bytes()),
            body_sha256,
            "{id}: content sha256"
        );
        assert_eq!(
            canonical_request(method, path, timestamp, nonce, body_sha256),
            canonical,
            "{id}: canonical request"
        );
        assert_eq!(
            sign_canonical(secret, canonical),
            signature,
            "{id}: signature"
        );

        let signed = sign_request(secret, method, path, timestamp, nonce, body.as_bytes());
        assert_eq!(signed.content_sha256, body_sha256, "{id}: signed hash");
        assert_eq!(signed.canonical, canonical, "{id}: signed canonical");
        assert_eq!(signed.signature, signature, "{id}: signed signature");

        let headers = auth_headers(
            "key-1",
            secret,
            method,
            path,
            timestamp,
            nonce,
            body.as_bytes(),
        );
        let find = |name: &str| {
            headers
                .iter()
                .find(|(key, _)| key == name)
                .map(|(_, value)| value.as_str())
        };
        assert_eq!(find("X-SP-Version"), Some("1"), "{id}: version header");
        assert_eq!(find("X-SP-Key-Id"), Some("key-1"), "{id}: key id header");
        assert_eq!(
            find("X-SP-Timestamp"),
            Some(timestamp),
            "{id}: timestamp header"
        );
        assert_eq!(find("X-SP-Nonce"), Some(nonce), "{id}: nonce header");
        assert_eq!(
            find("X-SP-Content-SHA256"),
            Some(body_sha256),
            "{id}: content hash header"
        );
        assert_eq!(
            find("X-SP-Signature"),
            Some(signature),
            "{id}: signature header"
        );
    }
}
