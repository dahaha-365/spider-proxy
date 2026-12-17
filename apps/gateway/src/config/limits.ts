export const PROTOCOL_VERSION = "1";
export const GATEWAY_VERSION = "1.0.0";

export const SUPPORTED_METHODS = [
  "GET",
  "HEAD",
  "POST",
  "PUT",
  "PATCH",
  "DELETE",
  "OPTIONS",
] as const;

export type SupportedMethod = (typeof SUPPORTED_METHODS)[number];

export interface GatewayLimits {
  maxRequestBytes: number;
  maxResponseBytes: number;
  maxRedirects: number;
  targetTimeoutMs: number;
}

export const DEFAULT_LIMITS: GatewayLimits = {
  maxRequestBytes: 4_194_304,
  maxResponseBytes: 4_194_304,
  maxRedirects: 5,
  targetTimeoutMs: 24_000,
};

export const HARD_MAX_REQUEST_BYTES = 4_194_304;
export const HARD_MAX_RESPONSE_BYTES = 4_194_304;
export const HARD_MAX_REDIRECTS = 5;
export const HARD_MIN_TIMEOUT_MS = 1_000;
export const HARD_MAX_TIMEOUT_MS = 24_000;
