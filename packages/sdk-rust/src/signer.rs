//! SP-HMAC-SHA256 signing per `packages/protocol/auth/signature.md`.

use base64::Engine as _;
use base64::engine::general_purpose::URL_SAFE_NO_PAD;
use hmac::{Hmac, Mac};
use rand::RngCore;
use sha2::{Digest, Sha256};

type HmacSha256 = Hmac<Sha256>;

const HEX: &[u8; 16] = b"0123456789abcdef";

fn hex_encode(bytes: &[u8]) -> String {
    let mut out = String::with_capacity(bytes.len() * 2);
    for &byte in bytes {
        out.push(HEX[(byte >> 4) as usize] as char);
        out.push(HEX[(byte & 0x0f) as usize] as char);
    }
    out
}

/// Lowercase hex SHA-256 of raw body bytes.
pub fn compute_content_sha256(body: &[u8]) -> String {
    let mut hasher = Sha256::new();
    hasher.update(body);
    hex_encode(&hasher.finalize())
}

/// Canonical request string (six lines, LF separated, no trailing newline).
pub fn canonical_request(
    method: &str,
    path: &str,
    timestamp: &str,
    nonce: &str,
    content_sha256: &str,
) -> String {
    format!(
        "SP1\n{}\n{}\n{}\n{}\n{}",
        method.to_ascii_uppercase(),
        path,
        timestamp,
        nonce,
        content_sha256
    )
}

/// base64url(no padding) HMAC-SHA256 of the canonical request.
pub fn sign_canonical(secret: &str, canonical: &str) -> String {
    let mut mac = HmacSha256::new_from_slice(secret.as_bytes())
        .expect("HMAC-SHA256 accepts keys of any length");
    mac.update(canonical.as_bytes());
    URL_SAFE_NO_PAD.encode(mac.finalize().into_bytes())
}

/// Result of signing one request body.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct SignedRequest {
    pub content_sha256: String,
    pub canonical: String,
    pub signature: String,
}

/// Compute content hash, canonical request and signature for the given parts.
pub fn sign_request(
    secret: &str,
    method: &str,
    path: &str,
    timestamp: &str,
    nonce: &str,
    body: &[u8],
) -> SignedRequest {
    let content_sha256 = compute_content_sha256(body);
    let canonical = canonical_request(method, path, timestamp, nonce, &content_sha256);
    let signature = sign_canonical(secret, &canonical);
    SignedRequest {
        content_sha256,
        canonical,
        signature,
    }
}

/// Generate a 32-character hex nonce from 16 random bytes.
pub fn generate_nonce() -> String {
    let mut bytes = [0u8; 16];
    rand::rngs::OsRng.fill_bytes(&mut bytes);
    hex_encode(&bytes)
}

/// Build the six Protocol V1 authentication headers for a request.
#[allow(clippy::too_many_arguments)]
pub fn auth_headers(
    key_id: &str,
    secret: &str,
    method: &str,
    path: &str,
    timestamp: &str,
    nonce: &str,
    body: &[u8],
) -> Vec<(String, String)> {
    let signed = sign_request(secret, method, path, timestamp, nonce, body);
    vec![
        ("X-SP-Version".to_string(), "1".to_string()),
        ("X-SP-Key-Id".to_string(), key_id.to_string()),
        ("X-SP-Timestamp".to_string(), timestamp.to_string()),
        ("X-SP-Nonce".to_string(), nonce.to_string()),
        ("X-SP-Content-SHA256".to_string(), signed.content_sha256),
        ("X-SP-Signature".to_string(), signed.signature),
    ]
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn nonce_is_32_hex_chars_and_random() {
        let first = generate_nonce();
        let second = generate_nonce();
        assert_eq!(first.len(), 32);
        assert!(first.chars().all(|c| c.is_ascii_hexdigit()));
        assert_eq!(second.len(), 32);
        assert_ne!(first, second);
    }
}
