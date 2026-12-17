import assert from "node:assert/strict";
import { readJson, test } from "./harness.ts";
import {
  buildAuthHeaders,
  canonicalRequest,
  computeContentSha256,
  newNonce,
  signCanonical,
  signRequest,
  verifySignature,
  utf8Encode,
} from "../src/index.ts";

test("signer: hmac.json vectors match body hash, canonical string and signature", () => {
  const vectors = readJson("packages/protocol/test-vectors/hmac.json").vectors as Array<{
    id: string;
    secret: string;
    method: string;
    path: string;
    timestamp: string;
    nonce: string;
    body: string;
    bodySha256: string;
    canonical: string;
    signature: string;
  }>;
  assert.ok(vectors.length >= 4);
  for (const vector of vectors) {
    const bodyHash = computeContentSha256(vector.body);
    assert.equal(bodyHash, vector.bodySha256, vector.id + " body sha256");
    assert.equal(
      computeContentSha256(utf8Encode(vector.body)),
      vector.bodySha256,
      vector.id + " utf8 body sha256",
    );
    const canonical = canonicalRequest({
      method: vector.method,
      path: vector.path,
      timestamp: vector.timestamp,
      nonce: vector.nonce,
      contentSha256: vector.bodySha256,
    });
    assert.equal(canonical, vector.canonical, vector.id + " canonical");
    assert.equal(signCanonical(vector.secret, canonical), vector.signature, vector.id + " signature");
    const signed = signRequest({
      secret: vector.secret,
      method: vector.method,
      path: vector.path,
      timestamp: vector.timestamp,
      nonce: vector.nonce,
      body: vector.body,
    });
    assert.equal(signed.contentSha256, vector.bodySha256, vector.id + " signRequest hash");
    assert.equal(signed.canonical, vector.canonical, vector.id + " signRequest canonical");
    assert.equal(signed.signature, vector.signature, vector.id + " signRequest signature");
    assert.equal(verifySignature(vector.secret, canonical, vector.signature), true);
    assert.equal(verifySignature(vector.secret, canonical, vector.signature + "x"), false);
  }
});

test("signer: buildAuthHeaders round-trips signed headers for every vector", () => {
  const vectors = readJson("packages/protocol/test-vectors/hmac.json").vectors as Array<{
    id: string;
    secret: string;
    method: string;
    path: string;
    timestamp: string;
    nonce: string;
    body: string;
    bodySha256: string;
    canonical: string;
    signature: string;
  }>;
  for (const vector of vectors) {
    const headers = buildAuthHeaders({
      keyId: "key-1",
      secret: vector.secret,
      method: vector.method,
      path: vector.path,
      timestamp: vector.timestamp,
      nonce: vector.nonce,
      body: vector.body,
    });
    assert.equal(headers["X-SP-Version"], "1");
    assert.equal(headers["X-SP-Key-Id"], "key-1");
    assert.equal(headers["X-SP-Timestamp"], vector.timestamp);
    assert.equal(headers["X-SP-Nonce"], vector.nonce);
    assert.equal(headers["X-SP-Content-SHA256"], vector.bodySha256);
    assert.equal(headers["X-SP-Signature"], vector.signature);
    const recomputed = canonicalRequest({
      method: "POST",
      path: vector.path,
      timestamp: headers["X-SP-Timestamp"]!,
      nonce: headers["X-SP-Nonce"]!,
      contentSha256: headers["X-SP-Content-SHA256"]!,
    });
    assert.equal(recomputed, vector.canonical);
    assert.equal(verifySignature(vector.secret, recomputed, headers["X-SP-Signature"]!), true);
  }
});

test("signer: newNonce produces 32 hex chars of entropy", () => {
  const nonces = new Set<string>();
  for (let i = 0; i < 20; i += 1) {
    const nonce = newNonce();
    assert.match(nonce, /^[0-9a-f]{32}$/);
    nonces.add(nonce);
  }
  assert.equal(nonces.size, 20);
});
