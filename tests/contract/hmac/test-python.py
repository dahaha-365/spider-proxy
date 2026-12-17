"""Contract test: SP-HMAC-SHA256 signing against shared vectors (Python SDK)."""

from __future__ import annotations

import json
import pathlib

from spider_proxy import (
    build_auth_headers,
    canonical_request,
    content_sha256,
    sign_canonical,
    verify_signature,
)

ROOT = pathlib.Path(__file__).resolve().parents[3]
VECTORS = ROOT / "packages" / "protocol" / "test-vectors" / "hmac.json"


def test_hmac_vectors():
    data = json.loads(VECTORS.read_text(encoding="utf-8"))
    assert data["version"] == 1
    assert data["vectors"]
    for vector in data["vectors"]:
        assert content_sha256(vector["body"]) == vector["bodySha256"], vector["id"]
        canonical = canonical_request(
            vector["method"],
            vector["path"],
            vector["timestamp"],
            vector["nonce"],
            vector["bodySha256"],
        )
        assert canonical == vector["canonical"], vector["id"]
        assert sign_canonical(vector["secret"], canonical) == vector["signature"]
        headers = build_auth_headers(
            key_id="contract-key",
            secret=vector["secret"],
            method=vector["method"],
            path=vector["path"],
            timestamp=vector["timestamp"],
            nonce=vector["nonce"],
            body=vector["body"],
        )
        assert headers["X-SP-Version"] == "1"
        assert headers["X-SP-Key-Id"] == "contract-key"
        assert headers["X-SP-Timestamp"] == str(vector["timestamp"])
        assert headers["X-SP-Nonce"] == vector["nonce"]
        assert headers["X-SP-Content-SHA256"] == vector["bodySha256"]
        assert headers["X-SP-Signature"] == vector["signature"]
        assert verify_signature(
            secret=vector["secret"],
            method=vector["method"],
            path=vector["path"],
            timestamp=vector["timestamp"],
            nonce=vector["nonce"],
            body=vector["body"],
            signature=vector["signature"],
        )
