import errorsJson from "../../../../packages/protocol/test-vectors/errors.json" with { type: "json" };

export type ErrorCode =
  | "AUTH_FAILED"
  | "AUTH_TIMESTAMP_EXPIRED"
  | "INVALID_REQUEST"
  | "INVALID_URL"
  | "SSRF_BLOCKED"
  | "UNSUPPORTED_METHOD"
  | "REQUEST_TOO_LARGE"
  | "RESPONSE_TOO_LARGE"
  | "TARGET_DNS_FAILED"
  | "TARGET_CONNECT_FAILED"
  | "TARGET_TLS_FAILED"
  | "TARGET_TIMEOUT"
  | "TARGET_REDIRECT_BLOCKED"
  | "TARGET_RESPONSE_ERROR"
  | "RATE_LIMITED"
  | "GATEWAY_INTERNAL_ERROR"
  | "LEGACY_DISABLED";

export interface ErrorCodeInfo {
  code: string;
  httpStatus: number;
  retryable: boolean;
  canRetry: boolean;
  canSwitchNode: boolean;
  exception: string;
}

const TABLE: Record<string, ErrorCodeInfo> = {};
for (const entry of (errorsJson as { errors: ErrorCodeInfo[] }).errors) {
  TABLE[entry.code] = entry;
}

export function errorInfo(code: ErrorCode): ErrorCodeInfo {
  const info = TABLE[code];
  if (!info) {
    throw new Error(`Unknown gateway error code: ${code}`);
  }
  return info;
}

export class GatewayError extends Error {
  readonly code: ErrorCode;
  readonly httpStatus: number;
  readonly retryable: boolean;
  readonly canSwitchNode: boolean;

  constructor(code: ErrorCode, message?: string) {
    super(message ?? code);
    this.name = "GatewayError";
    this.code = code;
    const info = errorInfo(code);
    this.httpStatus = info.httpStatus;
    this.retryable = info.retryable;
    this.canSwitchNode = info.canSwitchNode;
  }
}

export function isGatewayError(err: unknown): err is GatewayError {
  return err instanceof GatewayError;
}

export interface ErrorEnvelope {
  error: {
    code: ErrorCode;
    message: string;
    requestId: string;
    retryable: boolean;
  };
}

export function toErrorEnvelope(err: GatewayError, requestId: string): ErrorEnvelope {
  return {
    error: {
      code: err.code,
      message: err.message,
      requestId,
      retryable: err.retryable,
    },
  };
}

export interface GatewayErrorResponse extends Record<string, unknown> {
  statusCode: number;
  headers: Record<string, string>;
  body: string;
  isBase64Encoded: boolean;
}

export function errorResponse(
  err: GatewayError,
  requestId: string,
  gatewayVersion: string,
): GatewayErrorResponse {
  return {
    statusCode: err.httpStatus,
    headers: {
      "Content-Type": "application/json",
      "X-SP-Error-Code": err.code,
      "X-SP-Request-Id": requestId,
      "X-SP-Gateway-Version": gatewayVersion,
    },
    body: JSON.stringify(toErrorEnvelope(err, requestId)),
    isBase64Encoded: false,
  };
}
