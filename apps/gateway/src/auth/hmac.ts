import { constantTimeEqual, hmacSha256Base64Url, newNonce, sha256Hex } from "../utils/crypto";
import { GatewayError } from "../core/error-mapper";
import type { KeyProvider } from "./key-provider";
import { assertTimestampFresh, parseTimestampHeader } from "./timestamp";

export interface CanonicalParts {
  method: string;
  path: string;
  timestamp: string;
  nonce: string;
  contentSha256: string;
}

export function computeContentSha256(body: Buffer | string): string {
  return sha256Hex(body);
}

export function canonicalRequest(parts: CanonicalParts): string {
  return [
    "SP1",
    parts.method.toUpperCase(),
    parts.path,
    parts.timestamp,
    parts.nonce,
    parts.contentSha256,
  ].join("\n");
}

export function signCanonical(secret: string, canonical: string): string {
  return hmacSha256Base64Url(secret, canonical);
}

export interface SignInput {
  secret: string;
  method: string;
  path: string;
  timestamp: string;
  nonce: string;
  body: Buffer | string;
}

export function signRequest(input: SignInput): { contentSha256: string; canonical: string; signature: string } {
  const contentSha256 = computeContentSha256(input.body);
  const canonical = canonicalRequest({
    method: input.method,
    path: input.path,
    timestamp: input.timestamp,
    nonce: input.nonce,
    contentSha256,
  });
  return { contentSha256, canonical, signature: signCanonical(input.secret, canonical) };
}

export function buildAuthHeaders(input: {
  keyId: string;
  secret: string;
  method: string;
  path: string;
  timestamp: number | string;
  nonce?: string;
  body: Buffer | string;
}): Record<string, string> {
  const timestamp = String(input.timestamp);
  const nonce = input.nonce ?? newNonce();
  const signed = signRequest({
    secret: input.secret,
    method: input.method,
    path: input.path,
    timestamp,
    nonce,
    body: input.body,
  });
  return {
    "X-SP-Version": "1",
    "X-SP-Key-Id": input.keyId,
    "X-SP-Timestamp": timestamp,
    "X-SP-Nonce": nonce,
    "X-SP-Content-SHA256": signed.contentSha256,
    "X-SP-Signature": signed.signature,
  };
}

const SHA256_RE = /^[a-f0-9]{64}$/;

export interface VerifyInput {
  headers: Record<string, string | undefined>;
  rawBody: Buffer;
  method: string;
  path: string;
  nowSeconds: number;
  skewSeconds?: number;
  keyProvider: KeyProvider;
  skipTimestampWindow?: boolean;
}

export interface VerifyResult {
  keyId: string;
}

function header(headers: Record<string, string | undefined>, name: string): string | undefined {
  const lower = name.toLowerCase();
  if (headers[lower] !== undefined) return headers[lower];
  for (const [k, v] of Object.entries(headers)) {
    if (k.toLowerCase() === lower) return v;
  }
  return undefined;
}

export function verifyV1Auth(input: VerifyInput): VerifyResult {
  const { headers } = input;
  const version = header(headers, "x-sp-version");
  if (version !== "1") {
    throw new GatewayError("AUTH_FAILED", "Unsupported or missing X-SP-Version");
  }
  const keyId = header(headers, "x-sp-key-id");
  if (!keyId) {
    throw new GatewayError("AUTH_FAILED", "Missing X-SP-Key-Id");
  }
  const secret = input.keyProvider.getSecret(keyId);
  if (!secret) {
    throw new GatewayError("AUTH_FAILED", "Unknown key id");
  }

  const timestampRaw = header(headers, "x-sp-timestamp");
  const timestampSeconds = parseTimestampHeader(timestampRaw);
  if (!input.skipTimestampWindow) {
    assertTimestampFresh(timestampSeconds, input.nowSeconds, input.skewSeconds ?? 60);
  }
  const timestamp = timestampRaw!.trim();

  const nonce = header(headers, "x-sp-nonce");
  if (!nonce || nonce.length < 32 || nonce.length > 128) {
    throw new GatewayError("AUTH_FAILED", "Missing or malformed X-SP-Nonce");
  }

  const contentHash = header(headers, "x-sp-content-sha256");
  if (!contentHash || !SHA256_RE.test(contentHash)) {
    throw new GatewayError("AUTH_FAILED", "Missing or malformed X-SP-Content-SHA256");
  }
  const actualHash = computeContentSha256(input.rawBody);
  if (!constantTimeEqual(contentHash, actualHash)) {
    throw new GatewayError("AUTH_FAILED", "Request body hash mismatch");
  }

  const signature = header(headers, "x-sp-signature");
  if (!signature) {
    throw new GatewayError("AUTH_FAILED", "Missing X-SP-Signature");
  }
  const canonical = canonicalRequest({
    method: input.method,
    path: input.path,
    timestamp,
    nonce,
    contentSha256: actualHash,
  });
  const expected = signCanonical(secret, canonical);
  if (!constantTimeEqual(signature, expected)) {
    throw new GatewayError("AUTH_FAILED", "Signature verification failed");
  }
  return { keyId };
}
