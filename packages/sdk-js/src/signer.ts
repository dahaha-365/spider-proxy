import { createHash, createHmac, randomBytes, timingSafeEqual } from "node:crypto";

// --- byte/encoding helpers shared by the SDK ---

export function utf8Encode(value: string): Uint8Array {
  return new TextEncoder().encode(value);
}

export function utf8Decode(bytes: Uint8Array): string {
  return new TextDecoder().decode(bytes);
}

export function base64Encode(bytes: Uint8Array): string {
  return Buffer.from(bytes.buffer, bytes.byteOffset, bytes.byteLength).toString("base64");
}

export function base64Decode(value: string): Uint8Array {
  const buf = Buffer.from(value, "base64");
  return new Uint8Array(buf.buffer, buf.byteOffset, buf.byteLength).slice();
}

export function toUint8Array(value: Uint8Array | ArrayBuffer | ArrayBufferView | string): Uint8Array {
  if (typeof value === "string") return utf8Encode(value);
  if (value instanceof Uint8Array) return value;
  if (value instanceof ArrayBuffer) return new Uint8Array(value.slice(0));
  if (ArrayBuffer.isView(value)) {
    return new Uint8Array(value.buffer.slice(value.byteOffset, value.byteOffset + value.byteLength));
  }
  throw new TypeError("Unsupported binary value");
}

// --- Protocol V1 HMAC signing ---

export interface CanonicalParts {
  method: string;
  path: string;
  timestamp: string;
  nonce: string;
  contentSha256: string;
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

export function computeContentSha256(body: Uint8Array | string): string {
  const bytes = typeof body === "string" ? Buffer.from(body, "utf8") : Buffer.from(body.buffer, body.byteOffset, body.byteLength);
  return createHash("sha256").update(bytes).digest("hex");
}

export function signCanonical(secret: string, canonical: string): string {
  const digest = createHmac("sha256", Buffer.from(secret, "utf8"))
    .update(Buffer.from(canonical, "utf8"))
    .digest("base64");
  return digest.replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/g, "");
}

export function verifySignature(secret: string, canonical: string, signature: string): boolean {
  const expected = Buffer.from(signCanonical(secret, canonical), "utf8");
  const actual = Buffer.from(signature, "utf8");
  if (expected.length !== actual.length) return false;
  try {
    return timingSafeEqual(expected, actual);
  } catch {
    return false;
  }
}

export interface SignInput {
  secret: string;
  method: string;
  path: string;
  timestamp: string | number;
  nonce: string;
  body: Uint8Array | string;
}

export interface SignResult {
  contentSha256: string;
  canonical: string;
  signature: string;
}

export function signRequest(input: SignInput): SignResult {
  const contentSha256 = computeContentSha256(input.body);
  const canonical = canonicalRequest({
    method: input.method,
    path: input.path,
    timestamp: String(input.timestamp),
    nonce: input.nonce,
    contentSha256,
  });
  return {
    contentSha256,
    canonical,
    signature: signCanonical(input.secret, canonical),
  };
}

export function newNonce(): string {
  // 16 random bytes = 128 bits of entropy = 32 hex characters.
  return randomBytes(16).toString("hex");
}

export interface BuildAuthHeadersInput {
  keyId: string;
  secret: string;
  method: string;
  path: string;
  timestamp: string | number;
  nonce?: string;
  body: Uint8Array | string;
}

export function buildAuthHeaders(input: BuildAuthHeadersInput): Record<string, string> {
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
