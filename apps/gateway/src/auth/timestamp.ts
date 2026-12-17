import { GatewayError } from "../core/error-mapper";

const DIGITS_RE = /^\d+$/;

/** Parse a Unix-seconds timestamp header; throws AUTH_FAILED for malformed input. */
export function parseTimestampHeader(raw: string | undefined): number {
  if (!raw || !DIGITS_RE.test(raw.trim())) {
    throw new GatewayError("AUTH_FAILED", "Missing or malformed X-SP-Timestamp");
  }
  const value = Number(raw.trim());
  if (!Number.isSafeInteger(value)) {
    throw new GatewayError("AUTH_FAILED", "Malformed X-SP-Timestamp");
  }
  return value;
}

export function assertTimestampFresh(
  timestampSeconds: number,
  nowSeconds: number,
  skewSeconds = 60,
): void {
  if (Math.abs(nowSeconds - timestampSeconds) > skewSeconds) {
    throw new GatewayError("AUTH_TIMESTAMP_EXPIRED", "Request timestamp is outside the allowed window");
  }
}
