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

/** Canonical error metadata, mirrored from packages/protocol/test-vectors/errors.json. */
export const ERROR_TABLE: Readonly<Record<string, ErrorCodeInfo>> = {
  AUTH_FAILED: { code: "AUTH_FAILED", httpStatus: 401, retryable: false, canRetry: false, canSwitchNode: false, exception: "AuthenticationError" },
  AUTH_TIMESTAMP_EXPIRED: { code: "AUTH_TIMESTAMP_EXPIRED", httpStatus: 401, retryable: false, canRetry: false, canSwitchNode: false, exception: "AuthenticationError" },
  INVALID_REQUEST: { code: "INVALID_REQUEST", httpStatus: 400, retryable: false, canRetry: false, canSwitchNode: false, exception: "InvalidRequestError" },
  INVALID_URL: { code: "INVALID_URL", httpStatus: 400, retryable: false, canRetry: false, canSwitchNode: false, exception: "InvalidRequestError" },
  SSRF_BLOCKED: { code: "SSRF_BLOCKED", httpStatus: 403, retryable: false, canRetry: false, canSwitchNode: false, exception: "SecurityError" },
  UNSUPPORTED_METHOD: { code: "UNSUPPORTED_METHOD", httpStatus: 405, retryable: false, canRetry: false, canSwitchNode: false, exception: "InvalidRequestError" },
  REQUEST_TOO_LARGE: { code: "REQUEST_TOO_LARGE", httpStatus: 413, retryable: false, canRetry: false, canSwitchNode: false, exception: "PayloadTooLargeError" },
  RESPONSE_TOO_LARGE: { code: "RESPONSE_TOO_LARGE", httpStatus: 502, retryable: false, canRetry: false, canSwitchNode: false, exception: "PayloadTooLargeError" },
  TARGET_DNS_FAILED: { code: "TARGET_DNS_FAILED", httpStatus: 502, retryable: true, canRetry: true, canSwitchNode: true, exception: "UpstreamError" },
  TARGET_CONNECT_FAILED: { code: "TARGET_CONNECT_FAILED", httpStatus: 502, retryable: true, canRetry: true, canSwitchNode: true, exception: "UpstreamError" },
  TARGET_TLS_FAILED: { code: "TARGET_TLS_FAILED", httpStatus: 502, retryable: false, canRetry: false, canSwitchNode: true, exception: "UpstreamError" },
  TARGET_TIMEOUT: { code: "TARGET_TIMEOUT", httpStatus: 504, retryable: true, canRetry: true, canSwitchNode: true, exception: "UpstreamError" },
  TARGET_REDIRECT_BLOCKED: { code: "TARGET_REDIRECT_BLOCKED", httpStatus: 502, retryable: false, canRetry: false, canSwitchNode: false, exception: "SecurityError" },
  TARGET_RESPONSE_ERROR: { code: "TARGET_RESPONSE_ERROR", httpStatus: 502, retryable: true, canRetry: true, canSwitchNode: true, exception: "UpstreamError" },
  RATE_LIMITED: { code: "RATE_LIMITED", httpStatus: 429, retryable: true, canRetry: true, canSwitchNode: true, exception: "RateLimitedError" },
  GATEWAY_INTERNAL_ERROR: { code: "GATEWAY_INTERNAL_ERROR", httpStatus: 500, retryable: true, canRetry: true, canSwitchNode: true, exception: "GatewayError" },
  LEGACY_DISABLED: { code: "LEGACY_DISABLED", httpStatus: 410, retryable: false, canRetry: false, canSwitchNode: false, exception: "InvalidRequestError" },
};

export function errorInfo(code: string): ErrorCodeInfo | undefined {
  return Object.prototype.hasOwnProperty.call(ERROR_TABLE, code) ? ERROR_TABLE[code] : undefined;
}

export function isKnownErrorCode(code: string): code is ErrorCode {
  return errorInfo(code) !== undefined;
}

/** Gateway errors that never affect node health (deterministic client/gateway validation failures). */
export const NON_HEALTH_ERROR_CODES: ReadonlySet<string> = new Set<string>([
  "AUTH_FAILED",
  "AUTH_TIMESTAMP_EXPIRED",
  "INVALID_REQUEST",
  "INVALID_URL",
  "SSRF_BLOCKED",
  "UNSUPPORTED_METHOD",
  "REQUEST_TOO_LARGE",
  "RESPONSE_TOO_LARGE",
  "TARGET_REDIRECT_BLOCKED",
  "LEGACY_DISABLED",
]);

export interface SpiderProxyErrorOptions {
  requestId?: string | null;
  retryable?: boolean;
  statusCode?: number;
  nodeId?: string | null;
  cause?: unknown;
}

export class SpiderProxyError extends Error {
  readonly code: string;
  readonly requestId: string | null;
  readonly retryable: boolean;
  readonly statusCode: number;
  readonly nodeId: string | null;

  constructor(code: string, message?: string, options: SpiderProxyErrorOptions = {}) {
    super(message ?? code);
    this.name = "SpiderProxyError";
    this.code = code;
    this.requestId = options.requestId ?? null;
    this.retryable = options.retryable ?? false;
    this.statusCode = options.statusCode ?? 0;
    this.nodeId = options.nodeId ?? null;
    if (options.cause !== undefined) {
      (this as { cause?: unknown }).cause = options.cause;
    }
  }
}

function subclassOptions(code: string, options: SpiderProxyErrorOptions): SpiderProxyErrorOptions {
  const info = errorInfo(code);
  return {
    ...options,
    retryable: options.retryable ?? info?.retryable ?? false,
    statusCode: options.statusCode ?? info?.httpStatus ?? 500,
  };
}

export class AuthenticationError extends SpiderProxyError {
  constructor(code: string = "AUTH_FAILED", message?: string, options: SpiderProxyErrorOptions = {}) {
    super(code, message ?? code, subclassOptions(code, options));
    this.name = "AuthenticationError";
  }
}

export class InvalidRequestError extends SpiderProxyError {
  constructor(code: string = "INVALID_REQUEST", message?: string, options: SpiderProxyErrorOptions = {}) {
    super(code, message ?? code, subclassOptions(code, options));
    this.name = "InvalidRequestError";
  }
}

export class SecurityError extends SpiderProxyError {
  constructor(code: string = "SSRF_BLOCKED", message?: string, options: SpiderProxyErrorOptions = {}) {
    super(code, message ?? code, subclassOptions(code, options));
    this.name = "SecurityError";
  }
}

export class PayloadTooLargeError extends SpiderProxyError {
  constructor(code: string = "REQUEST_TOO_LARGE", message?: string, options: SpiderProxyErrorOptions = {}) {
    super(code, message ?? code, subclassOptions(code, options));
    this.name = "PayloadTooLargeError";
  }
}

export class UpstreamError extends SpiderProxyError {
  constructor(code: string = "TARGET_CONNECT_FAILED", message?: string, options: SpiderProxyErrorOptions = {}) {
    super(code, message ?? code, subclassOptions(code, options));
    this.name = "UpstreamError";
  }
}

export class RateLimitedError extends SpiderProxyError {
  constructor(code: string = "RATE_LIMITED", message?: string, options: SpiderProxyErrorOptions = {}) {
    super(code, message ?? code, subclassOptions(code, options));
    this.name = "RateLimitedError";
  }
}

export class GatewayError extends SpiderProxyError {
  constructor(code: string = "GATEWAY_INTERNAL_ERROR", message?: string, options: SpiderProxyErrorOptions = {}) {
    super(code, message ?? code, subclassOptions(code, options));
    this.name = "GatewayError";
  }
}

export const EXCEPTION_CLASSES: Readonly<Record<string, typeof SpiderProxyError>> = {
  SpiderProxyError,
  AuthenticationError,
  InvalidRequestError,
  SecurityError,
  PayloadTooLargeError,
  UpstreamError,
  RateLimitedError,
  GatewayError,
};

/** Constructs the protocol-specified exception subclass for a gateway error code. */
export function createErrorFromCode(
  code: string,
  message?: string,
  options: SpiderProxyErrorOptions = {},
): SpiderProxyError {
  const info = errorInfo(code);
  if (!info) {
    return new GatewayError(code, message ?? code, {
      ...options,
      retryable: options.retryable ?? false,
      statusCode: options.statusCode ?? 500,
    });
  }
  const ErrorClass = EXCEPTION_CLASSES[info.exception] ?? GatewayError;
  return new ErrorClass(code, message ?? code, {
    ...options,
    retryable: info.retryable,
    statusCode: options.statusCode ?? info.httpStatus,
  });
}

export interface ErrorEnvelope {
  error?: {
    code?: unknown;
    message?: unknown;
    requestId?: unknown;
    retryable?: unknown;
  };
}

export interface ErrorEnvelopeInput {
  code: string;
  statusCode?: number;
  body?: Uint8Array | string;
  requestIdHeader?: string | null;
  nodeId?: string | null;
}

/** Maps a gateway error response (X-SP-Error-Code + JSON envelope) to a typed error. */
export function errorFromEnvelope(input: ErrorEnvelopeInput): SpiderProxyError {
  let parsed: ErrorEnvelope | null = null;
  if (input.body !== undefined) {
    try {
      const text =
        typeof input.body === "string"
          ? input.body
          : new TextDecoder().decode(input.body);
      if (text.length > 0) {
        const value: unknown = JSON.parse(text);
        if (value !== null && typeof value === "object") {
          parsed = value as ErrorEnvelope;
        }
      }
    } catch {
      parsed = null;
    }
  }
  const envError = parsed?.error;
  const code =
    input.code ||
    (typeof envError?.code === "string" && envError.code.length > 0 ? envError.code : "GATEWAY_INTERNAL_ERROR");
  const message =
    typeof envError?.message === "string" && envError.message.length > 0 ? envError.message : code;
  const requestId =
    (typeof envError?.requestId === "string" && envError.requestId.length > 0 ? envError.requestId : null) ??
    input.requestIdHeader ??
    null;
  const info = errorInfo(code);
  const retryable =
    info !== undefined
      ? info.retryable
      : typeof envError?.retryable === "boolean"
        ? envError.retryable
        : false;
  return createErrorFromCode(code, message, {
    requestId,
    retryable,
    statusCode: input.statusCode ?? info?.httpStatus ?? 500,
    nodeId: input.nodeId ?? null,
  });
}

export class ConfigError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "ConfigError";
  }
}

export class NoHealthyNodesError extends SpiderProxyError {
  constructor(message = "No healthy proxy nodes available", options: SpiderProxyErrorOptions = {}) {
    super("NO_HEALTHY_NODES", message, {
      retryable: false,
      statusCode: 503,
      ...options,
    });
    this.name = "NoHealthyNodesError";
  }
}
