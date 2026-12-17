"""SP-HMAC-SHA256 request signing (Protocol V1).

Canonical request (six lines, no trailing newline):

    SP1
    <METHOD>
    <PATH>
    <TIMESTAMP>
    <NONCE>
    <CONTENT_SHA256>
"""

from __future__ import annotations

import base64
import hashlib
import hmac
import secrets
from dataclasses import dataclass


def content_sha256(body: bytes | str) -> str:
    raw = body.encode("utf-8") if isinstance(body, str) else bytes(body)
    return hashlib.sha256(raw).hexdigest()


def canonical_request(
    method: str,
    path: str,
    timestamp: str | int,
    nonce: str,
    content_sha256_hex: str,
) -> str:
    return "\n".join(
        [
            "SP1",
            method.upper(),
            path,
            str(timestamp),
            nonce,
            content_sha256_hex,
        ]
    )


def sign_canonical(secret: str, canonical: str) -> str:
    digest = hmac.new(
        secret.encode("utf-8"),
        canonical.encode("utf-8"),
        hashlib.sha256,
    ).digest()
    return base64.urlsafe_b64encode(digest).decode("ascii").rstrip("=")


@dataclass(frozen=True)
class SignedRequest:
    content_sha256: str
    canonical: str
    signature: str


def sign_request(
    secret: str,
    method: str,
    path: str,
    timestamp: str | int,
    nonce: str,
    body: bytes | str,
) -> SignedRequest:
    body_hash = content_sha256(body)
    canonical = canonical_request(method, path, timestamp, nonce, body_hash)
    signature = sign_canonical(secret, canonical)
    return SignedRequest(body_hash, canonical, signature)


def generate_nonce() -> str:
    """16 random bytes hex encoded = 32 characters."""

    return secrets.token_hex(16)


def build_auth_headers(
    *,
    key_id: str,
    secret: str,
    method: str,
    path: str,
    timestamp: str | int,
    nonce: str,
    body: bytes | str,
) -> dict[str, str]:
    timestamp_str = str(timestamp)
    signed = sign_request(secret, method, path, timestamp_str, nonce, body)
    return {
        "X-SP-Version": "1",
        "X-SP-Key-Id": key_id,
        "X-SP-Timestamp": timestamp_str,
        "X-SP-Nonce": nonce,
        "X-SP-Content-SHA256": signed.content_sha256,
        "X-SP-Signature": signed.signature,
    }


def verify_signature(
    *,
    secret: str,
    method: str,
    path: str,
    timestamp: str | int,
    nonce: str,
    body: bytes | str,
    signature: str,
) -> bool:
    expected = sign_request(secret, method, path, timestamp, nonce, body).signature
    return hmac.compare_digest(expected, signature)
