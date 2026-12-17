import type { GatewayConfig } from "../config/env";
import { SUPPORTED_METHODS } from "../config/limits";
import { GatewayError } from "../core/error-mapper";
import type { NormalizedProxyRequest } from "../core/request-normalizer";

const LEGACY_STRIPPED_HEADERS = new Set([
  "proxytourl",
  "host",
  "referer",
  "origin",
  "x-forwarded-for",
  "x-real-ip",
  "via",
  "x-amzn-trace-id",
  "cf-connecting-ip",
]);

export function getHeader(headers: Record<string, string | undefined>, name: string): string | undefined {
  const lower = name.toLowerCase();
  if (headers[lower] !== undefined) return headers[lower];
  for (const [key, value] of Object.entries(headers)) {
    if (key.toLowerCase() === lower) return value;
  }
  return undefined;
}

export function isLegacyRequest(headers: Record<string, string | undefined>): boolean {
  return getHeader(headers, "proxytourl") !== undefined;
}

export interface LegacyAdapterInput {
  headers: Record<string, string | undefined>;
  method: string;
  rawBody: Buffer;
  config: GatewayConfig;
}

/**
 * Translates the legacy Proxytourl-header request into the normalized request
 * model. Legacy requests are not HMAC-signed; they are only accepted while
 * SP_LEGACY_ENABLED is true.
 */
export function buildLegacyProxyRequest(input: LegacyAdapterInput): NormalizedProxyRequest {
  const targetUrl = getHeader(input.headers, "proxytourl");
  if (!targetUrl || targetUrl.trim() === "") {
    throw new GatewayError("INVALID_REQUEST", "Missing Proxytourl header");
  }

  const method = input.method.toUpperCase();
  if (!(SUPPORTED_METHODS as readonly string[]).includes(method)) {
    throw new GatewayError("UNSUPPORTED_METHOD", "HTTP method is not supported");
  }

  if (input.rawBody.byteLength > input.config.maxRequestBytes) {
    throw new GatewayError("REQUEST_TOO_LARGE", "Request body exceeds maximum allowed size");
  }
  if (input.rawBody.byteLength > 0 && (method === "GET" || method === "HEAD")) {
    throw new GatewayError("INVALID_REQUEST", `${method} requests must not include a body`);
  }

  const headers: Record<string, string> = {};
  for (const [key, value] of Object.entries(input.headers)) {
    if (value === undefined) continue;
    const lower = key.toLowerCase();
    if (LEGACY_STRIPPED_HEADERS.has(lower) || lower.startsWith("x-appengine-")) continue;
    headers[lower] = value;
  }

  return {
    url: targetUrl.trim(),
    method,
    headers,
    body: input.rawBody.byteLength > 0 ? Buffer.from(input.rawBody) : null,
    options: {
      timeoutMs: input.config.targetTimeoutMs,
      followRedirects: true,
      maxRedirects: input.config.maxRedirects,
      maxResponseBytes: input.config.maxResponseBytes,
    },
  };
}
