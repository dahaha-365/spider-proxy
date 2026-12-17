import {
  DEFAULT_LIMITS,
  GATEWAY_VERSION,
  HARD_MAX_REDIRECTS,
  HARD_MAX_REQUEST_BYTES,
  HARD_MAX_RESPONSE_BYTES,
  HARD_MAX_TIMEOUT_MS,
  HARD_MIN_TIMEOUT_MS,
  PROTOCOL_VERSION,
} from "./limits";

export interface AuthConfig {
  keyId: string | null;
  secret: string | null;
  /** Additional key id -> secret pairs for rotation (SP_AUTH_KEYS JSON). */
  keys: Record<string, string>;
}

export interface GatewayConfig {
  protocolVersion: string;
  gatewayVersion: string;
  legacyEnabled: boolean;
  auth: AuthConfig;
  maxRequestBytes: number;
  maxResponseBytes: number;
  maxRedirects: number;
  targetTimeoutMs: number;
  timestampSkewSeconds: number;
  allowedPorts: number[];
  logLevel: string;
}

export type EnvMap = Record<string, string | undefined>;

function parseBoolean(value: string | undefined, fallback: boolean): boolean {
  if (value === undefined || value === "") return fallback;
  const v = value.trim().toLowerCase();
  if (v === "true" || v === "1" || v === "yes" || v === "on") return true;
  if (v === "false" || v === "0" || v === "no" || v === "off") return false;
  return fallback;
}

function parseIntInRange(
  value: string | undefined,
  fallback: number,
  min: number,
  max: number,
): number {
  if (value === undefined || value.trim() === "") return fallback;
  const n = Number(value);
  if (!Number.isFinite(n)) return fallback;
  const i = Math.trunc(n);
  if (i < min || i > max) return Math.min(max, Math.max(min, i));
  return i;
}

function parsePorts(value: string | undefined): number[] {
  if (!value || value.trim() === "") return [80, 443];
  const ports = value
    .split(",")
    .map((s) => Number(s.trim()))
    .filter((n) => Number.isInteger(n) && n >= 1 && n <= 65535);
  return ports.length > 0 ? ports : [80, 443];
}

function parseKeys(env: EnvMap): Record<string, string> {
  const keys: Record<string, string> = {};
  const raw = env.SP_AUTH_KEYS;
  if (raw && raw.trim() !== "") {
    try {
      const parsed = JSON.parse(raw) as unknown;
      if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
        for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
          if (typeof k === "string" && k.length > 0 && typeof v === "string" && v.length > 0) {
            keys[k] = v;
          }
        }
      }
    } catch {
      // Invalid rotation map is ignored; the primary key still works.
    }
  }
  if (env.SP_AUTH_KEY_ID && env.SP_AUTH_SECRET) {
    keys[env.SP_AUTH_KEY_ID] = env.SP_AUTH_SECRET;
  }
  return keys;
}

export function loadConfig(env: EnvMap = process.env): GatewayConfig {
  const keyId = env.SP_AUTH_KEY_ID && env.SP_AUTH_KEY_ID.length > 0 ? env.SP_AUTH_KEY_ID : null;
  const secret = env.SP_AUTH_SECRET && env.SP_AUTH_SECRET.length > 0 ? env.SP_AUTH_SECRET : null;
  const keys = parseKeys(env);
  return {
    protocolVersion: PROTOCOL_VERSION,
    gatewayVersion: GATEWAY_VERSION,
    legacyEnabled: parseBoolean(env.SP_LEGACY_ENABLED, true),
    auth: { keyId, secret, keys },
    maxRequestBytes: parseIntInRange(
      env.SP_MAX_REQUEST_BYTES,
      DEFAULT_LIMITS.maxRequestBytes,
      1,
      HARD_MAX_REQUEST_BYTES,
    ),
    maxResponseBytes: parseIntInRange(
      env.SP_MAX_RESPONSE_BYTES,
      DEFAULT_LIMITS.maxResponseBytes,
      1,
      HARD_MAX_RESPONSE_BYTES,
    ),
    maxRedirects: parseIntInRange(env.SP_MAX_REDIRECTS, DEFAULT_LIMITS.maxRedirects, 0, HARD_MAX_REDIRECTS),
    targetTimeoutMs: parseIntInRange(
      env.SP_TARGET_TIMEOUT_MS,
      DEFAULT_LIMITS.targetTimeoutMs,
      HARD_MIN_TIMEOUT_MS,
      HARD_MAX_TIMEOUT_MS,
    ),
    timestampSkewSeconds: parseIntInRange(env.SP_TIMESTAMP_SKEW_SECONDS, 60, 1, 3600),
    allowedPorts: parsePorts(env.SP_ALLOWED_PORTS),
    logLevel: (env.SP_LOG_LEVEL ?? "info").toLowerCase(),
  };
}
