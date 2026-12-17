from __future__ import annotations

import json

from conftest import VECTORS_DIR
from spider_proxy import signer


def test_hmac_vectors():
    data = json.loads((VECTORS_DIR / "hmac.json").read_text(encoding="utf-8"))
    assert data["version"] == 1
    for vector in data["vectors"]:
        body_hash = signer.content_sha256(vector["body"])
        assert body_hash == vector["bodySha256"], vector["id"]
        canonical = signer.canonical_request(
            vector["method"],
            vector["path"],
            vector["timestamp"],
            vector["nonce"],
            body_hash,
        )
        assert canonical == vector["canonical"], vector["id"]
        assert signer.sign_canonical(vector["secret"], canonical) == vector["signature"]
        signed = signer.sign_request(
            vector["secret"],
            vector["method"],
            vector["path"],
            vector["timestamp"],
            vector["nonce"],
            vector["body"],
        )
        assert signed.signature == vector["signature"]
        headers = signer.build_auth_headers(
            key_id="key-1",
            secret=vector["secret"],
            method=vector["method"],
            path=vector["path"],
            timestamp=vector["timestamp"],
            nonce=vector["nonce"],
            body=vector["body"],
        )
        assert headers["X-SP-Version"] == "1"
        assert headers["X-SP-Key-Id"] == "key-1"
        assert headers["X-SP-Timestamp"] == str(vector["timestamp"])
        assert headers["X-SP-Nonce"] == vector["nonce"]
        assert headers["X-SP-Content-SHA256"] == vector["bodySha256"]
        assert headers["X-SP-Signature"] == vector["signature"]
        assert signer.verify_signature(
            secret=vector["secret"],
            method=vector["method"],
            path=vector["path"],
            timestamp=vector["timestamp"],
            nonce=vector["nonce"],
            body=vector["body"],
            signature=vector["signature"],
        )
        assert not signer.verify_signature(
            secret="wrong-secret",
            method=vector["method"],
            path=vector["path"],
            timestamp=vector["timestamp"],
            nonce=vector["nonce"],
            body=vector["body"],
            signature=vector["signature"],
        )


def test_hmac_canonical_has_no_trailing_newline():
    canonical = signer.canonical_request("post", "/v1/proxy", 1, "n" * 32, "abc")
    assert canonical == "SP1\nPOST\n/v1/proxy\n1\n" + "n" * 32 + "\nabc"
    assert not canonical.endswith("\n")


def test_nonce_format_is_32_hex_chars():
    nonces = {signer.generate_nonce() for _ in range(20)}
    assert len(nonces) == 20
    for nonce in nonces:
        assert len(nonce) == 32
        int(nonce, 16)
