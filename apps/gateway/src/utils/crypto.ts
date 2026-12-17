import { createHash, createHmac, randomBytes, timingSafeEqual } from "node:crypto";

export function sha256Hex(data: Buffer | string): string {
  return createHash("sha256").update(data).digest("hex");
}

export function hmacSha256Base64Url(secret: string, message: string): string {
  return createHmac("sha256", secret).update(message, "utf8").digest("base64url");
}

export function constantTimeEqual(a: string, b: string): boolean {
  const bufA = Buffer.from(a, "utf8");
  const bufB = Buffer.from(b, "utf8");
  if (bufA.length !== bufB.length) return false;
  try {
    return timingSafeEqual(bufA, bufB);
  } catch {
    return false;
  }
}

export function randomHex(byteLength = 16): string {
  return randomBytes(byteLength).toString("hex");
}

export function newRequestId(): string {
  return `req_${randomBytes(12).toString("hex")}`;
}

export function newNonce(): string {
  // 16 random bytes = 128 bits of entropy -> 32 hex characters.
  return randomHex(16);
}
