const BASE64_RE = /^[A-Za-z0-9+/]*={0,2}$/;

/**
 * Strict standard base64 decoder. Returns null for malformed / non-canonical
 * input (URL-safe alphabet, bad padding, wrong length).
 */
export function decodeBase64Strict(data: string): Buffer | null {
  if (typeof data !== "string") return null;
  if (data.length === 0) return Buffer.alloc(0);
  if (data.length % 4 !== 0) return null;
  if (!BASE64_RE.test(data)) return null;
  const buf = Buffer.from(data, "base64");
  if (buf.toString("base64") !== data) return null;
  return buf;
}

export function encodeBase64(data: Buffer): string {
  return data.toString("base64");
}
