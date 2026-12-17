export const HOP_BY_HOP_HEADERS = new Set([
  "connection",
  "keep-alive",
  "proxy-authenticate",
  "proxy-authorization",
  "te",
  "trailer",
  "transfer-encoding",
  "upgrade",
]);

const REQUEST_MANAGED_HEADERS = new Set([
  "host",
  "content-length",
  "proxytourl",
  "x-forwarded-for",
  "x-real-ip",
  "via",
  "x-amzn-trace-id",
  "cf-connecting-ip",
]);

function connectionTokens(connectionValue: string | string[] | undefined): string[] {
  if (!connectionValue) return [];
  const values = Array.isArray(connectionValue) ? connectionValue : [connectionValue];
  return values
    .flatMap((v) => v.split(","))
    .map((s) => s.trim().toLowerCase())
    .filter((s) => s.length > 0);
}

function isProxyInternalHeader(name: string): boolean {
  return name.startsWith("x-sp-") || name.startsWith("x-appengine-");
}

export type HeaderInput = Record<string, string | string[] | undefined>;

/**
 * Filter headers sent to the target website: remove hop-by-hop headers (plus
 * any headers named by Connection), transport-managed headers, legacy markers
 * and all gateway authentication headers. Result keys are lowercase.
 */
export function filterRequestHeaders(input: HeaderInput): Record<string, string> {
  const lowered: Record<string, string> = {};
  for (const [key, value] of Object.entries(input)) {
    if (value === undefined) continue;
    lowered[key.toLowerCase()] = Array.isArray(value) ? value.join(", ") : String(value);
  }
  const dynamic = new Set(connectionTokens(lowered["connection"]));
  const out: Record<string, string> = {};
  for (const key of Object.keys(lowered).sort()) {
    if (HOP_BY_HOP_HEADERS.has(key)) continue;
    if (dynamic.has(key)) continue;
    if (REQUEST_MANAGED_HEADERS.has(key)) continue;
    if (isProxyInternalHeader(key)) continue;
    out[key] = lowered[key]!;
  }
  return out;
}

export interface FilteredResponseHeaders {
  headers: Record<string, string>;
  setCookies: string[];
}

/**
 * Filter headers received from the target website before returning them to the
 * SDK. Multiple Set-Cookie headers are preserved separately (never folded).
 */
export function filterResponseHeaders(input: HeaderInput): FilteredResponseHeaders {
  const lowered: Record<string, string | string[]> = {};
  for (const [key, value] of Object.entries(input)) {
    if (value === undefined) continue;
    lowered[key.toLowerCase()] = Array.isArray(value) ? value.map(String) : String(value);
  }
  const dynamic = new Set(connectionTokens(lowered["connection"]));
  const setCookies: string[] = [];
  const out: Record<string, string> = {};
  for (const key of Object.keys(lowered).sort()) {
    const value = lowered[key]!;
    if (key === "set-cookie") {
      if (Array.isArray(value)) setCookies.push(...value);
      else setCookies.push(value);
      continue;
    }
    if (HOP_BY_HOP_HEADERS.has(key)) continue;
    if (dynamic.has(key)) continue;
    if (key === "content-length") continue;
    if (isProxyInternalHeader(key)) continue;
    out[key] = Array.isArray(value) ? value.join(", ") : value;
  }
  return { headers: out, setCookies };
}
