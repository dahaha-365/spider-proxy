export { SpiderProxy, SpiderProxyResponse, ResponseHeaders } from "./client.js";
export type { SpiderProxyResponseInit, HeadersInput } from "./client.js";

export {
  ERROR_TABLE,
  EXCEPTION_CLASSES,
  NON_HEALTH_ERROR_CODES,
  SpiderProxyError,
  AuthenticationError,
  InvalidRequestError,
  SecurityError,
  PayloadTooLargeError,
  UpstreamError,
  RateLimitedError,
  GatewayError,
  ConfigError,
  NoHealthyNodesError,
  errorInfo,
  isKnownErrorCode,
  createErrorFromCode,
  errorFromEnvelope,
} from "./errors.js";
export type {
  ErrorCode,
  ErrorCodeInfo,
  ErrorEnvelope,
  ErrorEnvelopeInput,
  SpiderProxyErrorOptions,
} from "./errors.js";

export {
  STRATEGIES,
  SUPPORTED_METHODS,
  DEFAULT_SCHEDULER_CONFIG,
  DEFAULT_RETRY_CONFIG,
  isStrategy,
  isSupportedMethod,
} from "./models.js";
export type {
  Strategy,
  SupportedMethod,
  NodeState,
  ProxyNode,
  ProxyNodeInput,
  NodeMetricsSnapshot,
  NodeHealth,
  ProxyStats,
  SchedulerConfig,
  RetryConfig,
} from "./models.js";

export {
  normalizeConfig,
  resolveConfig,
  normalizeNodesConfig,
  normalizePoliciesConfig,
  validateStrategy,
  loadConfigFile,
  loadConfigFileSync,
  resolveSecret,
} from "./config.js";
export type {
  NormalizedConfig,
  NormalizedConfigBundle,
  NormalizedNode,
  NormalizedPolicy,
  PolicyDefaults,
  PolicyEntryInput,
  RawPoliciesConfig,
  ConcurrencyConfig,
  ClientSettings,
  AuthConfig,
  HealthConfig,
  LoggingConfig,
} from "./config.js";

export {
  canonicalRequest,
  computeContentSha256,
  signCanonical,
  verifySignature,
  signRequest,
  buildAuthHeaders,
  newNonce,
  utf8Encode,
  utf8Decode,
  base64Encode,
  base64Decode,
  toUint8Array,
} from "./signer.js";
export type { CanonicalParts, SignInput, SignResult, BuildAuthHeadersInput } from "./signer.js";

export { normalizeHostname, matchPolicy } from "./policy.js";
export type { PolicyMatchEntry } from "./policy.js";

export { NodeRuntime } from "./health.js";
export type { NodeRuntimeInit } from "./health.js";

export { shouldRetry, computeBackoffMs } from "./retry.js";
export type { RetryOutcome } from "./retry.js";

export {
  Scheduler,
  affinityBucket,
  compareUtf8,
} from "./scheduler.js";
export type {
  SchedulerOptions,
  SchedulerNodeInput,
  SelectOptions,
  EligibilityOptions,
} from "./scheduler.js";

export { NodeRegistry } from "./registry.js";
export type { NodeRegistryOptions } from "./registry.js";

export {
  GatewayTransport,
  createGatewayTransport,
  selectDefaultAdapter,
} from "./transport.js";
export type {
  Transport,
  TransportRequest,
  TransportResponse,
  AdapterRequest,
  AdapterResponse,
  HttpAdapter,
  GatewayTransportOptions,
  FetchLike,
} from "./transport.js";

export { createFetchAdapter, fetchAdapter, headersToRecord } from "./adapters/fetch.js";
export { createUndiciAdapter, undiciAdapter } from "./adapters/undici.js";
export { createBunAdapter, bunAdapter } from "./adapters/bun.js";

export type {
  Logger,
  MetricsCollector,
  ProxyMetricEvent,
  SpiderProxyOptions,
  RequestOptions,
} from "./types.js";
