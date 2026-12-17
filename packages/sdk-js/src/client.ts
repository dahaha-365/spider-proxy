import {
  ConfigError,
  GatewayError,
  InvalidRequestError,
  NON_HEALTH_ERROR_CODES,
  NoHealthyNodesError,
  SpiderProxyError,
  UpstreamError,
  errorFromEnvelope,
} from "./errors.js";
import {
  isStrategy,
  isSupportedMethod,
  type NodeHealth,
  type ProxyNode,
  type ProxyStats,
  type Strategy,
} from "./models.js";
import {
  loadConfigFile,
  loadConfigFileSync,
  normalizeConfig,
  normalizeNodesConfig,
  normalizePoliciesConfig,
  resolveSecret,
  validateStrategy,
  type NormalizedConfig,
  type NormalizedConfigBundle,
  type NormalizedPolicy,
  type PolicyDefaults,
} from "./config.js";
import { NodeRuntime } from "./health.js";
import { matchPolicy, normalizeHostname } from "./policy.js";
import { NodeRegistry } from "./registry.js";
import { computeBackoffMs, shouldRetry, type RetryOutcome } from "./retry.js";
import {
  base64Decode,
  base64Encode,
  buildAuthHeaders,
  newNonce,
  toUint8Array,
  utf8Decode,
  utf8Encode,
} from "./signer.js";
import {
  GatewayTransport,
  type HttpAdapter,
  type Transport,
  type TransportRequest,
  type TransportResponse,
} from "./transport.js";
import type {
  Logger,
  MetricsCollector,
  ProxyMetricEvent,
  RequestOptions,
  SpiderProxyOptions,
} from "./types.js";

export type HeadersInput =
  | Record<string, string | string[] | undefined>
  | Iterable<[string, string]>
  | ResponseHeaders;

export class ResponseHeaders {
  private readonly store = new Map<string, string[]>();

  constructor(input?: HeadersInput) {
    if (!input) return;
    if (input instanceof ResponseHeaders) {
      for (const [key, values] of input.store) this.store.set(key, [...values]);
      return;
    }
    if (typeof (input as { [Symbol.iterator]?: unknown })[Symbol.iterator] === "function" && !isPlainRecord(input)) {
      for (const pair of input as Iterable<[string, string]>) {
        const key = String(pair[0]).toLowerCase();
        const value = String(pair[1]);
        this.store.set(key, (this.store.get(key) ?? []).concat([value]));
      }
      return;
    }
    for (const [name, value] of Object.entries(input as Record<string, string | string[] | undefined>)) {
      if (value === undefined) continue;
      const key = name.toLowerCase();
      const existing = this.store.get(key) ?? [];
      if (Array.isArray(value)) {
        this.store.set(key, existing.concat(value.map((item) => String(item))));
      } else {
        this.store.set(key, existing.concat([String(value)]));
      }
    }
  }

  get(name: string): string | null {
    const values = this.store.get(name.toLowerCase());
    if (!values || values.length === 0) return null;
    return values.length === 1 ? values[0]! : values.join(", ");
  }

  getAll(name: string): string[] {
    return [...(this.store.get(name.toLowerCase()) ?? [])];
  }

  has(name: string): boolean {
    const values = this.store.get(name.toLowerCase());
    return values !== undefined && values.length > 0;
  }

  getSetCookie(): string[] {
    return this.getAll("set-cookie");
  }

  raw(): Record<string, string[]> {
    const out: Record<string, string[]> = {};
    for (const [key, values] of this.store) out[key] = [...values];
    return out;
  }

  get rawHeaders(): Record<string, string[]> {
    return this.raw();
  }

  keys(): IterableIterator<string> {
    return this.store.keys();
  }

  *entries(): IterableIterator<[string, string]> {
    for (const [key, values] of this.store) yield [key, values.join(", ")];
  }

  *values(): IterableIterator<string> {
    for (const [, value] of this.entries()) yield value;
  }

  forEach(callback: (value: string, key: string) => void): void {
    for (const [key, value] of this.entries()) callback(value, key);
  }

  [Symbol.iterator](): IterableIterator<[string, string]> {
    return this.entries();
  }
}

function isPlainRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

export interface SpiderProxyResponseInit {
  status?: number;
  statusCode?: number;
  headers?: HeadersInput;
  body?: Uint8Array | ArrayBuffer | string;
  url?: string;
  requestId?: string | null;
  gatewayVersion?: string | null;
  nodeId?: string | null;
  elapsedMs?: number;
}

export class SpiderProxyResponse {
  readonly status: number;
  readonly statusCode: number;
  readonly headers: ResponseHeaders;
  readonly body: Uint8Array;
  readonly url: string;
  readonly requestId: string | null;
  readonly gatewayVersion: string | null;
  readonly nodeId: string | null;
  readonly elapsedMs: number;

  constructor(init: SpiderProxyResponseInit = {}) {
    const status = init.status ?? init.statusCode ?? 0;
    this.status = status;
    this.statusCode = status;
    this.headers = init.headers instanceof ResponseHeaders ? init.headers : new ResponseHeaders(init.headers);
    const rawBody = init.body ?? new Uint8Array(0);
    if (typeof rawBody === "string") {
      this.body = utf8Encode(rawBody);
    } else if (rawBody instanceof Uint8Array) {
      this.body = new Uint8Array(rawBody);
    } else {
      this.body = new Uint8Array(rawBody.slice(0));
    }
    this.url = init.url ?? "";
    this.requestId = init.requestId ?? this.headers.get("x-sp-request-id");
    this.gatewayVersion = init.gatewayVersion ?? this.headers.get("x-sp-gateway-version");
    this.nodeId = init.nodeId ?? null;
    this.elapsedMs = init.elapsedMs ?? 0;
  }

  get ok(): boolean {
    return this.status >= 200 && this.status < 300;
  }

  get contentType(): string | null {
    return this.headers.get("content-type");
  }

  text(): string {
    return utf8Decode(this.body);
  }

  json<T = unknown>(): T {
    return JSON.parse(this.text()) as T;
  }

  bytes(): Uint8Array {
    return this.body;
  }

  arrayBuffer(): ArrayBuffer {
    const out = new ArrayBuffer(this.body.byteLength);
    new Uint8Array(out).set(this.body);
    return out;
  }

  getSetCookie(): string[] {
    return this.headers.getSetCookie();
  }

  header(name: string): string | null {
    return this.headers.get(name);
  }
}

const noopLogger: Logger = {
  debug(): void {},
  info(): void {},
  warn(): void {},
  error(): void {},
};

interface InternalSpiderProxyOptions extends SpiderProxyOptions {
  __bundle?: NormalizedConfigBundle;
}

function makeAbortError(): SpiderProxyError {
  const err = new SpiderProxyError("REQUEST_ABORTED", "Request aborted", {
    retryable: false,
    statusCode: 499,
  });
  err.name = "AbortError";
  return err;
}

function clampInt(value: unknown, fallback: number, min: number, max: number): number {
  if (typeof value !== "number" || !Number.isFinite(value)) return fallback;
  const truncated = Math.trunc(value);
  if (truncated < min) return min;
  if (truncated > max) return max;
  return truncated;
}

function buildRawConfig(options: SpiderProxyOptions): Record<string, unknown> {
  const client: Record<string, unknown> = {};
  if (options.strategy !== undefined) client.strategy = options.strategy;
  if (options.timeoutMs !== undefined) client.timeoutMs = options.timeoutMs;
  if (options.maxRetries !== undefined) client.maxRetries = options.maxRetries;
  if (options.strict !== undefined) client.strict = options.strict;
  const auth: Record<string, unknown> = { keyId: options.keyId ?? "personal-01" };
  if (options.secret !== undefined) auth.secret = options.secret;
  const raw: Record<string, unknown> = { version: 1, client, auth };
  if (options.scheduler !== undefined) raw.scheduler = options.scheduler;
  if (options.retry !== undefined) raw.retry = options.retry;
  return raw;
}

function applyOverrides(bundle: NormalizedConfigBundle, options: SpiderProxyOptions): void {
  if (options.strategy !== undefined) {
    bundle.config.client.strategy = validateStrategy(options.strategy, bundle.config.client.strategy, "strategy");
  }
  if (options.timeoutMs !== undefined) {
    if (typeof options.timeoutMs !== "number" || !Number.isFinite(options.timeoutMs) || options.timeoutMs < 100) {
      throw new ConfigError("timeoutMs must be an integer >= 100");
    }
    bundle.config.client.timeoutMs = Math.trunc(options.timeoutMs);
  }
  if (options.maxRetries !== undefined) {
    if (!Number.isInteger(options.maxRetries) || options.maxRetries < 0) {
      throw new ConfigError("maxRetries must be a non-negative integer");
    }
    bundle.config.client.maxRetries = options.maxRetries;
  }
  if (options.strict !== undefined) {
    if (typeof options.strict !== "boolean") throw new ConfigError("strict must be a boolean");
    bundle.config.client.strict = options.strict;
  }
  if (options.keyId !== undefined) {
    if (typeof options.keyId !== "string" || options.keyId.length === 0) {
      throw new ConfigError("keyId must be a non-empty string");
    }
    bundle.config.auth.keyId = options.keyId;
  }
  if (options.secret !== undefined) {
    if (typeof options.secret !== "string") throw new ConfigError("secret must be a string");
    bundle.config.auth.secret = options.secret;
  }
  if (options.retry !== undefined) {
    const merged = { ...bundle.config.retry, ...options.retry };
    merged.retryableMethods = [...merged.retryableMethods];
    merged.retryableStatuses = [...merged.retryableStatuses];
    bundle.config.retry = merged;
  }
  if (options.scheduler !== undefined) {
    bundle.config.scheduler = { ...bundle.config.scheduler, ...options.scheduler };
  }
  if (options.nodes !== undefined) {
    bundle.nodes = normalizeNodesConfig({ version: 1, nodes: options.nodes });
  }
  if (options.policies !== undefined) {
    const normalized = normalizePoliciesConfig(
      {
        version: options.policies.version ?? 1,
        defaults: options.policies.defaults ?? {},
        policies: options.policies.policies ?? [],
      },
      bundle.config.client,
    );
    bundle.policyDefaults = normalized.policyDefaults;
    bundle.policies = normalized.policies;
  }
}

function parseTargetUrl(rawUrl: unknown, query?: RequestOptions["query"]): { url: string; hostname: string } {
  if (typeof rawUrl !== "string" || rawUrl.length === 0) {
    throw new InvalidRequestError("INVALID_URL", "Target URL must be a non-empty string");
  }
  let parsed: URL;
  try {
    parsed = new URL(rawUrl);
  } catch {
    throw new InvalidRequestError("INVALID_URL", "Invalid target URL");
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    throw new InvalidRequestError("INVALID_URL", "Target URL must use http or https");
  }
  if (query && Object.keys(query).length > 0) {
    for (const [key, value] of Object.entries(query)) {
      if (value === undefined) continue;
      const text = typeof value === "boolean" ? (value ? "true" : "false") : String(value);
      parsed.searchParams.set(key, text);
    }
    return { url: parsed.toString(), hostname: normalizeHostname(parsed.hostname) };
  }
  return { url: rawUrl, hostname: normalizeHostname(parsed.hostname) };
}

function lowercaseHeaders(headers: RequestOptions["headers"]): Record<string, string> {
  const out: Record<string, string> = {};
  if (!headers) return out;
  for (const [name, value] of Object.entries(headers)) {
    if (value === undefined || value === null) continue;
    out[name.toLowerCase()] = String(value);
  }
  return out;
}

function serializeBody(options: RequestOptions): null | { encoding: "base64"; data: string } {
  if (options.json !== undefined) {
    const text = JSON.stringify(options.json);
    if (text === undefined) {
      throw new InvalidRequestError("INVALID_REQUEST", "Request body could not be serialized as JSON");
    }
    return { encoding: "base64", data: base64Encode(utf8Encode(text)) };
  }
  if (options.body === undefined || options.body === null) return null;
  let bytes: Uint8Array;
  if (typeof options.body === "string") {
    bytes = utf8Encode(options.body);
  } else if (options.body instanceof Uint8Array) {
    bytes = new Uint8Array(options.body);
  } else if (options.body instanceof ArrayBuffer) {
    bytes = new Uint8Array(options.body.slice(0));
  } else if (ArrayBuffer.isView(options.body)) {
    bytes = toUint8Array(options.body as ArrayBufferView);
  } else {
    throw new InvalidRequestError("INVALID_REQUEST", "Unsupported request body type");
  }
  return { encoding: "base64", data: base64Encode(bytes) };
}

function decodeTransportBody(raw: TransportResponse): Uint8Array {
  let bytes: Uint8Array;
  if (typeof raw.body === "string") {
    if (raw.isBase64Encoded === true || raw.decoded === false) {
      return base64Decode(raw.body.trim());
    }
    return utf8Encode(raw.body);
  }
  const rawBody: unknown = raw.body;
  if (rawBody instanceof Uint8Array) {
    bytes = new Uint8Array(rawBody);
  } else if (rawBody instanceof ArrayBuffer) {
    bytes = new Uint8Array(rawBody.slice(0));
  } else if (ArrayBuffer.isView(rawBody)) {
    bytes = toUint8Array(rawBody);
  } else {
    bytes = new Uint8Array(0);
  }
  if (raw.isBase64Encoded === true || raw.decoded === false) {
    return base64Decode(utf8Decode(bytes).trim());
  }
  return bytes;
}

function trimEndpoint(endpoint: string): string {
  return endpoint.replace(/\/+$/, "");
}

export class SpiderProxy {
  private readonly config: NormalizedConfig;
  private readonly policies: NormalizedPolicy[];
  private readonly policyDefaults: PolicyDefaults;
  private readonly registry: NodeRegistry;
  private readonly transport: Transport;
  private readonly clock: () => number;
  private readonly rng: () => number;
  private readonly logger: Logger;
  private readonly metrics?: MetricsCollector;
  private readonly secret: string | null;
  private readonly keyId: string;
  private readonly counters: ProxyStats = {
    requests: 0,
    successes: 0,
    failures: 0,
    retries: 0,
    attempts: 0,
    gatewayErrors: 0,
    targetErrors: 0,
  };
  private closed = false;

  constructor(options: SpiderProxyOptions = {}) {
    const internal = options as InternalSpiderProxyOptions;
    this.clock = options.clock ?? Date.now;
    this.rng = options.rng ?? Math.random;
    this.logger = options.logger ?? noopLogger;
    this.metrics = options.metrics;

    let bundle: NormalizedConfigBundle;
    if (internal.__bundle) {
      bundle = internal.__bundle;
      applyOverrides(bundle, options);
    } else if (options.configFile) {
      bundle = loadConfigFileSync(options.configFile);
      applyOverrides(bundle, options);
    } else {
      bundle = normalizeConfig(
        buildRawConfig(options),
        options.nodes !== undefined ? { version: 1, nodes: options.nodes } : undefined,
        options.policies !== undefined
          ? {
              version: options.policies.version ?? 1,
              defaults: options.policies.defaults ?? {},
              policies: options.policies.policies ?? [],
            }
          : undefined,
      );
    }

    this.config = bundle.config;
    this.policies = bundle.policies;
    this.policyDefaults = bundle.policyDefaults;
    this.keyId = bundle.config.auth.keyId;
    this.secret = resolveSecret(bundle.config, { secret: options.secret, env: options.env });

    this.registry = new NodeRegistry({
      nodes: bundle.nodes.map((node) => ({
        id: node.id,
        region: node.region,
        endpoint: node.endpoint,
        enabled: node.enabled,
        weight: node.weight,
      })),
      scheduler: bundle.config.scheduler,
      rng: this.rng,
      clock: this.clock,
    });

    this.transport =
      options.transport ??
      new GatewayTransport({
        adapter: options.adapter,
        fetch: options.fetch,
      });
  }

  static async fromFile(
    path: string,
    options: Omit<SpiderProxyOptions, "configFile"> = {},
  ): Promise<SpiderProxy> {
    const bundle = await loadConfigFile(path);
    return new SpiderProxy({ ...options, __bundle: bundle } as SpiderProxyOptions);
  }

  static async fromConfigFile(
    path: string,
    options: Omit<SpiderProxyOptions, "configFile"> = {},
  ): Promise<SpiderProxy> {
    return SpiderProxy.fromFile(path, options);
  }

  nodes(): ProxyNode[] {
    return this.registry.nodes();
  }

  health(): NodeHealth[] {
    return this.registry.health();
  }

  stats(): ProxyStats {
    return { ...this.counters };
  }

  async close(): Promise<void> {
    if (this.closed) return;
    this.closed = true;
    await this.transport.close?.();
  }

  async get(url: string, options: RequestOptions = {}): Promise<SpiderProxyResponse> {
    return this.request("GET", url, options);
  }

  async post(
    url: string,
    body?: unknown,
    options: RequestOptions = {},
  ): Promise<SpiderProxyResponse> {
    return this.requestWithBody("POST", url, body, options);
  }

  async put(
    url: string,
    body?: unknown,
    options: RequestOptions = {},
  ): Promise<SpiderProxyResponse> {
    return this.requestWithBody("PUT", url, body, options);
  }

  async patch(
    url: string,
    body?: unknown,
    options: RequestOptions = {},
  ): Promise<SpiderProxyResponse> {
    return this.requestWithBody("PATCH", url, body, options);
  }

  async delete(url: string, options: RequestOptions = {}): Promise<SpiderProxyResponse> {
    return this.request("DELETE", url, options);
  }

  async head(url: string, options: RequestOptions = {}): Promise<SpiderProxyResponse> {
    return this.request("HEAD", url, options);
  }

  private requestWithBody(
    method: string,
    url: string,
    body: unknown,
    options: RequestOptions,
  ): Promise<SpiderProxyResponse> {
    const merged: RequestOptions = { ...options };
    if (body !== undefined && body !== null) {
      if (
        typeof body === "string" ||
        body instanceof Uint8Array ||
        body instanceof ArrayBuffer ||
        ArrayBuffer.isView(body)
      ) {
        if (merged.body === undefined) merged.body = body as RequestOptions["body"];
      } else if (merged.json === undefined) {
        merged.json = body;
      }
    }
    return this.request(method, url, merged);
  }

  private requireSecret(): string {
    if (this.secret === null || this.secret.length === 0) {
      throw new ConfigError(
        "Missing authentication secret: set auth.secret, the auth.secretEnv environment variable, or options.secret",
      );
    }
    return this.secret;
  }

  private recordMetric(event: ProxyMetricEvent): void {
    if (!this.metrics) return;
    try {
      this.metrics.record(event);
    } catch {
      // Metrics must never break request handling.
    }
  }

  private async delay(ms: number, signal?: AbortSignal): Promise<void> {
    if (signal?.aborted) throw makeAbortError();
    if (ms <= 0) return;
    await new Promise<void>((resolve, reject) => {
      const timer = setTimeout(() => {
        cleanup();
        resolve();
      }, ms);
      const onAbort = (): void => {
        cleanup();
        reject(makeAbortError());
      };
      const cleanup = (): void => {
        clearTimeout(timer);
        signal?.removeEventListener("abort", onAbort);
      };
      signal?.addEventListener("abort", onAbort, { once: true });
    });
  }

  private sendWithDeadline(
    request: TransportRequest,
    remainingMs: number,
    callerSignal?: AbortSignal,
  ): Promise<TransportResponse> {
    if (callerSignal?.aborted) return Promise.reject(makeAbortError());
    const controller = new AbortController();
    const onCallerAbort = (): void => controller.abort();
    callerSignal?.addEventListener("abort", onCallerAbort, { once: true });
    const signedRequest: TransportRequest = { ...request, signal: controller.signal };

    return new Promise<TransportResponse>((resolve, reject) => {
      let settled = false;
      let timer: ReturnType<typeof setTimeout> | undefined;
      const finish = (error: unknown, value?: TransportResponse): void => {
        if (settled) return;
        settled = true;
        if (timer !== undefined) clearTimeout(timer);
        callerSignal?.removeEventListener("abort", onCallerAbort);
        if (error !== undefined && error !== null) reject(error);
        else resolve(value as TransportResponse);
      };

      timer = setTimeout(() => {
        controller.abort();
        finish(new UpstreamError("TARGET_TIMEOUT", "Request deadline exceeded"));
      }, Math.max(1, Math.floor(remainingMs)));

      Promise.resolve()
        .then(() => this.transport.send(signedRequest))
        .then(
          (value) => finish(null, value),
          (err: unknown) => {
            if (callerSignal?.aborted) {
              finish(makeAbortError());
            } else if (controller.signal.aborted) {
              finish(new UpstreamError("TARGET_TIMEOUT", "Request deadline exceeded"));
            } else {
              finish(err);
            }
          },
        );
    });
  }

  private mapTransportError(err: unknown, nodeId: string): SpiderProxyError {
    if (err instanceof SpiderProxyError) return err;
    const message = err instanceof Error ? err.message : String(err);
    return new GatewayError("GATEWAY_INTERNAL_ERROR", "Gateway request failed: " + message, {
      nodeId,
      cause: err,
    });
  }

  private async prepareRetry(params: {
    outcome: RetryOutcome;
    method: string;
    attempt: number;
    maxAttempts: number;
    idempotent: boolean;
    deadline: number;
    signal?: AbortSignal;
  }): Promise<boolean> {
    const deadlineExceeded = this.clock() >= params.deadline;
    const allowed = shouldRetry(
      params.method,
      params.outcome,
      params.attempt,
      params.maxAttempts,
      params.idempotent,
      deadlineExceeded,
      this.config.retry,
    );
    if (!allowed) return false;
    const delayMs = computeBackoffMs(params.attempt, this.config.retry, this.rng);
    const remaining = params.deadline - this.clock();
    if (remaining <= 0 || delayMs >= remaining) return false;
    this.logger.debug("proxy retry scheduled", {
      attempt: params.attempt,
      delayMs,
      outcome: params.outcome.kind,
    });
    await this.delay(delayMs, params.signal);
    return true;
  }

  async request(
    method: string,
    url: string,
    options: RequestOptions = {},
  ): Promise<SpiderProxyResponse> {
    if (this.closed) {
      throw new SpiderProxyError("CLIENT_CLOSED", "SpiderProxy client is closed", {
        retryable: false,
        statusCode: 0,
      });
    }
    const methodUpper = typeof method === "string" ? method.toUpperCase() : "";
    if (!isSupportedMethod(methodUpper)) {
      throw new InvalidRequestError("UNSUPPORTED_METHOD", "Unsupported HTTP method: " + String(method));
    }
    const target = parseTargetUrl(url, options.query);
    const matched = matchPolicy(this.policies, target.hostname);
    const strategy: Strategy = options.strategy ?? matched?.strategy ?? this.policyDefaults.strategy;
    if (!isStrategy(strategy)) {
      throw new ConfigError("Unknown scheduling strategy: " + String(strategy));
    }
    const timeoutMs = options.timeoutMs ?? matched?.timeoutMs ?? this.policyDefaults.timeoutMs;
    if (typeof timeoutMs !== "number" || !Number.isFinite(timeoutMs) || timeoutMs <= 0) {
      throw new ConfigError("timeoutMs must be a positive number");
    }
    const maxRetries = options.maxRetries ?? matched?.maxRetries ?? this.policyDefaults.maxRetries;
    if (!Number.isInteger(maxRetries) || maxRetries < 0) {
      throw new ConfigError("maxRetries must be a non-negative integer");
    }
    const secret = this.requireSecret();
    const affinity = matched ? matched.affinity : this.policyDefaults.affinity;
    const preferredRegions = matched ? matched.preferredRegions : [];
    const idempotent = options.idempotent === true;
    const bodySpec = serializeBody(options);
    const headersForTarget = lowercaseHeaders(options.headers);
    const followRedirects = options.followRedirects ?? true;
    const maxRedirects = clampInt(options.maxRedirects, 5, 0, 5);
    const maxResponseBytes = clampInt(options.maxResponseBytes, 4194304, 1, 4194304);
    const region = options.region ?? null;
    const startedAt = this.clock();
    const deadline = startedAt + timeoutMs;
    const maxAttempts = Math.min(1 + maxRetries, this.config.retry.maxAttempts);

    this.counters.requests += 1;
    let attempt = 1;
    let failedNodeId: string | null = null;
    let lastError: SpiderProxyError | null = null;
    let lastResponse: SpiderProxyResponse | null = null;

    try {
      for (;;) {
        if (options.signal?.aborted) throw makeAbortError();
        const loopNow = this.clock();
        const remaining = deadline - loopNow;
        if (remaining <= 0) {
          if (lastResponse) {
            this.counters.successes += 1;
            this.recordMetric({
              type: "request",
              outcome: "success",
              method: methodUpper,
              statusCode: lastResponse.status,
              nodeId: lastResponse.nodeId,
              attempts: attempt,
              durationMs: this.clock() - startedAt,
            });
            return lastResponse;
          }
          throw (
            lastError ??
            new UpstreamError("TARGET_TIMEOUT", "Request deadline exceeded")
          );
        }

        let runtime: NodeRuntime;
        try {
          runtime = this.registry.select({
            strategy,
            region,
            preferredRegions,
            sessionKey: options.sessionKey ?? null,
            hostname: target.hostname,
            policyVersion: 1,
            affinity,
            excludeNodeId: failedNodeId,
            now: loopNow,
          });
        } catch (err) {
          if (err instanceof NoHealthyNodesError && failedNodeId !== null) {
            failedNodeId = null;
            runtime = this.registry.select({
              strategy,
              region,
              preferredRegions,
              sessionKey: options.sessionKey ?? null,
              hostname: target.hostname,
              policyVersion: 1,
              affinity,
              excludeNodeId: null,
              now: loopNow,
            });
          } else {
            throw err;
          }
        }

        const attemptStartedAt = this.clock();
        const payload = {
          url: target.url,
          method: methodUpper,
          headers: headersForTarget,
          body: bodySpec,
          options: {
            timeoutMs: clampInt(Math.floor(remaining), 1000, 1000, 24000),
            followRedirects,
            maxRedirects,
            maxResponseBytes,
          },
        };
        const payloadBytes = utf8Encode(JSON.stringify(payload));
        const timestamp = String(Math.floor(this.clock() / 1000));
        const nonce = newNonce();
        const signedHeaders = buildAuthHeaders({
          keyId: this.keyId,
          secret,
          method: "POST",
          path: "/v1/proxy",
          timestamp,
          nonce,
          body: payloadBytes,
        });
        const headers: Record<string, string> = {
          ...signedHeaders,
          "Content-Type": "application/json",
        };
        const endpoint = trimEndpoint(runtime.endpoint);
        const transportRequest: TransportRequest = {
          nodeId: runtime.id,
          endpoint,
          url: endpoint + "/v1/proxy",
          method: "POST",
          headers,
          body: payloadBytes,
          timeoutMs: Math.max(1, Math.floor(remaining)),
        };

        this.counters.attempts += 1;
        this.recordMetric({
          type: "attempt",
          nodeId: runtime.id,
          attempt,
          method: methodUpper,
        });

        let rawResponse: TransportResponse | null = null;
        let transportFailure: SpiderProxyError | null = null;
        try {
          rawResponse = await this.sendWithDeadline(transportRequest, remaining, options.signal);
        } catch (err) {
          transportFailure = this.mapTransportError(err, runtime.id);
        }

        if (transportFailure !== null) {
          if (transportFailure.code === "REQUEST_ABORTED") throw transportFailure;
          this.counters.gatewayErrors += 1;
          runtime.recordFailure(this.clock());
          lastError = transportFailure;
          this.logger.debug("proxy transport failure", {
            nodeId: runtime.id,
            attempt,
            code: transportFailure.code,
          });
          this.recordMetric({
            type: "attempt_result",
            nodeId: runtime.id,
            attempt,
            outcome: "transport_error",
            errorCode: transportFailure.code,
            durationMs: this.clock() - attemptStartedAt,
          });
          if (
            await this.prepareRetry({
              outcome: { kind: "gateway_error", code: transportFailure.code },
              method: methodUpper,
              attempt,
              maxAttempts,
              idempotent,
              deadline,
              signal: options.signal,
            })
          ) {
            failedNodeId = runtime.id;
            attempt += 1;
            this.counters.retries += 1;
            continue;
          }
          throw transportFailure;
        }

        const response = rawResponse as TransportResponse;
        const statusCode =
          typeof response.statusCode === "number"
            ? response.statusCode
            : typeof (response as { status?: number }).status === "number"
              ? (response as { status?: number }).status!
              : 0;
        const responseBody = decodeTransportBody(response);
        const responseHeaders = new ResponseHeaders(response.headers ?? {});
        const errorCodeHeader = responseHeaders.get("x-sp-error-code");
        const headerRequestId = responseHeaders.get("x-sp-request-id");
        const gatewayVersion = responseHeaders.get("x-sp-gateway-version");
        const finishedAt = this.clock();

        if (errorCodeHeader) {
          const gatewayErr = errorFromEnvelope({
            code: errorCodeHeader,
            statusCode,
            body: responseBody,
            requestIdHeader: headerRequestId,
            nodeId: runtime.id,
          });
          if (!NON_HEALTH_ERROR_CODES.has(gatewayErr.code)) {
            runtime.recordFailure(finishedAt);
          }
          this.counters.gatewayErrors += 1;
          lastError = gatewayErr;
          this.logger.debug("proxy gateway error", {
            nodeId: runtime.id,
            attempt,
            code: gatewayErr.code,
            statusCode: gatewayErr.statusCode,
          });
          this.recordMetric({
            type: "attempt_result",
            nodeId: runtime.id,
            attempt,
            outcome: "gateway_error",
            errorCode: gatewayErr.code,
            statusCode,
            durationMs: finishedAt - attemptStartedAt,
          });
          if (
            await this.prepareRetry({
              outcome: { kind: "gateway_error", code: gatewayErr.code },
              method: methodUpper,
              attempt,
              maxAttempts,
              idempotent,
              deadline,
              signal: options.signal,
            })
          ) {
            failedNodeId = runtime.id;
            attempt += 1;
            this.counters.retries += 1;
            continue;
          }
          throw gatewayErr;
        }

        const retryableTarget = this.config.retry.retryableStatuses.includes(statusCode);
        if (retryableTarget) {
          runtime.recordFailure(finishedAt);
        } else {
          runtime.recordSuccess(Math.max(0, finishedAt - attemptStartedAt), finishedAt);
        }
        if (retryableTarget) this.counters.targetErrors += 1;

        const proxyResponse = new SpiderProxyResponse({
          status: statusCode,
          headers: responseHeaders,
          body: responseBody,
          url: target.url,
          requestId: headerRequestId,
          gatewayVersion,
          nodeId: runtime.id,
          elapsedMs: finishedAt - startedAt,
        });
        lastResponse = proxyResponse;
        this.logger.debug("proxy target response", {
          nodeId: runtime.id,
          attempt,
          statusCode,
        });
        this.recordMetric({
          type: "attempt_result",
          nodeId: runtime.id,
          attempt,
          outcome: "target_status",
          statusCode,
          durationMs: finishedAt - attemptStartedAt,
        });

        if (
          await this.prepareRetry({
            outcome: { kind: "target_status", status: statusCode },
            method: methodUpper,
            attempt,
            maxAttempts,
            idempotent,
            deadline,
            signal: options.signal,
          })
        ) {
          failedNodeId = runtime.id;
          attempt += 1;
          this.counters.retries += 1;
          continue;
        }

        this.counters.successes += 1;
        this.recordMetric({
          type: "request",
          outcome: "success",
          method: methodUpper,
          statusCode: proxyResponse.status,
          nodeId: runtime.id,
          attempts: attempt,
          durationMs: this.clock() - startedAt,
        });
        return proxyResponse;
      }
    } catch (err) {
      this.counters.failures += 1;
      const errorCode = err instanceof SpiderProxyError ? err.code : "UNKNOWN";
      this.recordMetric({
        type: "request",
        outcome: "failure",
        method: methodUpper,
        errorCode,
        attempts: attempt,
        durationMs: this.clock() - startedAt,
      });
      throw err;
    }
  }
}
