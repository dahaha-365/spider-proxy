import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import {
  buildAuthHeaders,
  canonicalRequest,
  computeContentSha256,
  signRequest,
  verifySignature,
  newNonce,
} from "../../../packages/sdk-js/src/index.ts";

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "../../..");
const vectors = JSON.parse(
  readFileSync(resolve(repoRoot, "packages/protocol/test-vectors/hmac.json"), "utf8"),
).vectors as Array<{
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

let checks = 0;
for (const vector of vectors) {
  assert.equal(computeContentSha256(vector.body), vector.bodySha256, vector.id + " bodySha256");
  const canonical = canonicalRequest({
    method: vector.method,
    path: vector.path,
    timestamp: vector.timestamp,
    nonce: vector.nonce,
    contentSha256: vector.bodySha256,
  });
  assert.equal(canonical, vector.canonical, vector.id + " canonical");
  const signed = signRequest({
    secret: vector.secret,
    method: vector.method,
    path: vector.path,
    timestamp: vector.timestamp,
    nonce: vector.nonce,
    body: vector.body,
  });
  assert.equal(signed.signature, vector.signature, vector.id + " signature");
  const headers = buildAuthHeaders({
    keyId: "contract-key",
    secret: vector.secret,
    method: vector.method,
    path: vector.path,
    timestamp: vector.timestamp,
    nonce: vector.nonce,
    body: vector.body,
  });
  assert.equal(headers["X-SP-Version"], "1");
  assert.equal(headers["X-SP-Key-Id"], "contract-key");
  assert.equal(headers["X-SP-Timestamp"], vector.timestamp);
  assert.equal(headers["X-SP-Nonce"], vector.nonce);
  assert.equal(headers["X-SP-Content-SHA256"], vector.bodySha256);
  assert.equal(headers["X-SP-Signature"], vector.signature);
  assert.equal(verifySignature(vector.secret, canonical, headers["X-SP-Signature"]!), true);
  checks += 7;
}
assert.match(newNonce(), /^[0-9a-f]{32}$/);
checks += 1;
console.log("contract hmac (js): " + String(checks) + " checks passed across " + String(vectors.length) + " vectors");
