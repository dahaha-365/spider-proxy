import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import {
  buildAuthHeaders,
  canonicalRequest,
  computeContentSha256,
  signRequest,
  verifyV1Auth,
} from "../../src/auth/hmac";
import { StaticKeyProvider } from "../../src/auth/key-provider";
import { GatewayError } from "../../src/core/error-mapper";

interface HmacVector {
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
}

const vectors = JSON.parse(
  readFileSync(resolve(__dirname, "../../../../packages/protocol/test-vectors/hmac.json"), "utf8"),
) as { version: number; vectors: HmacVector[] };

const keyProvider = new StaticKeyProvider({ "test-key": "test-secret" });

function authHeadersFor(vector: HmacVector, keyId = "test-key"): Record<string, string> {
  return {
    "x-sp-version": "1",
    "x-sp-key-id": keyId,
    "x-sp-timestamp": vector.timestamp,
    "x-sp-nonce": vector.nonce,
    "x-sp-content-sha256": vector.bodySha256,
    "x-sp-signature": vector.signature,
  };
}

describe("Protocol V1 HMAC vectors", () => {
  it("has the expected vector count", () => {
    expect(vectors.version).toBe(1);
    expect(vectors.vectors.length).toBeGreaterThanOrEqual(4);
  });

  for (const vector of vectors.vectors) {
    it(`matches shared vector ${vector.id}`, () => {
      expect(computeContentSha256(Buffer.from(vector.body, "utf8"))).toBe(vector.bodySha256);
      const canonical = canonicalRequest({
        method: vector.method,
        path: vector.path,
        timestamp: vector.timestamp,
        nonce: vector.nonce,
        contentSha256: vector.bodySha256,
      });
      expect(canonical).toBe(vector.canonical);
      const signed = signRequest({
        secret: vector.secret,
        method: vector.method,
        path: vector.path,
        timestamp: vector.timestamp,
        nonce: vector.nonce,
        body: Buffer.from(vector.body, "utf8"),
      });
      expect(signed.signature).toBe(vector.signature);
    });
  }

  it("verifies the basic vector with the matching secret", () => {
    const v = vectors.vectors[0]!;
    const verified = verifyV1Auth({
      headers: authHeadersFor(v),
      rawBody: Buffer.from(v.body, "utf8"),
      method: v.method,
      path: v.path,
      nowSeconds: Number(v.timestamp),
      keyProvider,
    });
    expect(verified.keyId).toBe("test-key");
  });

  it("buildAuthHeaders round-trips through verification", () => {
    const body = Buffer.from('{"hello":"world"}');
    const headers = buildAuthHeaders({
      keyId: "test-key",
      secret: "test-secret",
      method: "POST",
      path: "/v1/proxy",
      timestamp: 1700000000,
      body,
    });
    expect(headers["X-SP-Signature"]).not.toContain("=");
    const lower: Record<string, string> = {};
    for (const [k, v] of Object.entries(headers)) lower[k.toLowerCase()] = v;
    const result = verifyV1Auth({
      headers: lower,
      rawBody: body,
      method: "POST",
      path: "/v1/proxy",
      nowSeconds: 1700000000,
      keyProvider,
    });
    expect(result.keyId).toBe("test-key");
  });

  it("rejects a tampered body", () => {
    const v = vectors.vectors[0]!;
    expect(() =>
      verifyV1Auth({
        headers: authHeadersFor(v),
        rawBody: Buffer.from(v.body + " ", "utf8"),
        method: v.method,
        path: v.path,
        nowSeconds: Number(v.timestamp),
        keyProvider,
      }),
    ).toThrowError(GatewayError);
  });

  it("rejects an expired timestamp", () => {
    const v = vectors.vectors[0]!;
    try {
      verifyV1Auth({
        headers: authHeadersFor(v),
        rawBody: Buffer.from(v.body, "utf8"),
        method: v.method,
        path: v.path,
        nowSeconds: Number(v.timestamp) + 61,
        keyProvider,
      });
      throw new Error("expected failure");
    } catch (err) {
      expect(err).toBeInstanceOf(GatewayError);
      expect((err as GatewayError).code).toBe("AUTH_TIMESTAMP_EXPIRED");
      expect((err as GatewayError).httpStatus).toBe(401);
    }
  });

  it("accepts timestamps inside the skew window", () => {
    const v = vectors.vectors[0]!;
    const result = verifyV1Auth({
      headers: authHeadersFor(v),
      rawBody: Buffer.from(v.body, "utf8"),
      method: v.method,
      path: v.path,
      nowSeconds: Number(v.timestamp) + 60,
      keyProvider,
    });
    expect(result.keyId).toBe("test-key");
  });

  it("rejects missing and malformed headers as AUTH_FAILED", () => {
    const v = vectors.vectors[0]!;
    const base = authHeadersFor(v);
    const mutations: Array<Record<string, string>> = [
      { ...base, "x-sp-version": "2" },
      { ...base, "x-sp-key-id": "unknown-key" },
      { ...base, "x-sp-nonce": "too-short" },
      { ...base, "x-sp-content-sha256": "not-a-hash" },
      { ...base, "x-sp-signature": "AAAA" },
      { ...base, "x-sp-timestamp": "abc" },
    ];
    for (const headers of mutations) {
      try {
        verifyV1Auth({
          headers,
          rawBody: Buffer.from(v.body, "utf8"),
          method: v.method,
          path: v.path,
          nowSeconds: Number(v.timestamp),
          keyProvider,
        });
        throw new Error("expected failure");
      } catch (err) {
        expect(err).toBeInstanceOf(GatewayError);
        expect((err as GatewayError).code).toBe("AUTH_FAILED");
      }
    }
    const missing = { ...base } as Record<string, string>;
    delete missing["x-sp-signature"];
    expect(() =>
      verifyV1Auth({
        headers: missing,
        rawBody: Buffer.from(v.body, "utf8"),
        method: v.method,
        path: v.path,
        nowSeconds: Number(v.timestamp),
        keyProvider,
      }),
    ).toThrowError(GatewayError);
  });
});
