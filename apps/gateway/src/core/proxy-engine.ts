import type { GatewayConfig } from "../config/env";
import type { GatewayLimits } from "../config/limits";
import { isBlockedIp } from "../security/ip-classifier";
import {
  DnsResolutionError,
  SsrfBlockedError,
  resolveValidatedAddresses,
  systemDnsResolver,
  type DnsResolver,
  type ResolvedAddress,
} from "../security/dns-resolver";
import { filterRequestHeaders } from "../security/header-filter";
import { resolveRedirect, type RedirectState } from "../security/redirect-guard";
import { normalizeHostname, validateTargetUrl } from "../security/url-validator";
import { UndiciTransport, type TargetResponse, type Transport } from "../transport/undici-client";
import type { Logger } from "../observability/logger";
import { GatewayError } from "./error-mapper";
import type { NormalizedProxyRequest } from "./request-normalizer";

export interface ProxyExecutionResult {
  statusCode: number;
  headers: Record<string, string[]>;
  body: Buffer;
}

export interface ProxyEngineOptions {
  config: GatewayConfig;
  resolver?: DnsResolver;
  transport?: Transport;
  classifier?: (ip: string) => boolean;
  clock?: () => number;
  logger?: Logger;
}

export function limitsFromConfig(config: GatewayConfig): GatewayLimits {
  return {
    maxRequestBytes: config.maxRequestBytes,
    maxResponseBytes: config.maxResponseBytes,
    maxRedirects: config.maxRedirects,
    targetTimeoutMs: config.targetTimeoutMs,
  };
}

class DeadlineExceeded extends Error {}

function withTimeout<T>(promise: Promise<T>, ms: number): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    const timer = setTimeout(() => reject(new DeadlineExceeded()), Math.max(1, Math.floor(ms)));
    promise.then(
      (value) => {
        clearTimeout(timer);
        resolve(value);
      },
      (err) => {
        clearTimeout(timer);
        reject(err);
      },
    );
  });
}

function headerValue(headers: Record<string, string[]>, name: string): string | undefined {
  const values = headers[name.toLowerCase()];
  return values && values.length > 0 ? values[0] : undefined;
}

export class ProxyEngine {
  private readonly config: GatewayConfig;
  private readonly resolver: DnsResolver;
  private readonly transport: Transport;
  private readonly classifier: (ip: string) => boolean;
  private readonly clock: () => number;

  constructor(options: ProxyEngineOptions) {
    this.config = options.config;
    this.resolver = options.resolver ?? systemDnsResolver;
    this.transport = options.transport ?? new UndiciTransport();
    this.classifier = options.classifier ?? isBlockedIp;
    this.clock = options.clock ?? Date.now;
  }

  async execute(request: NormalizedProxyRequest): Promise<ProxyExecutionResult> {
    const startedAt = this.clock();
    const deadline = startedAt + request.options.timeoutMs;

    const initialValidation = validateTargetUrl(request.url, { allowedPorts: this.config.allowedPorts });
    if (!initialValidation.ok) {
      throw new GatewayError(initialValidation.code, initialValidation.message);
    }

    let state: RedirectState = {
      url: initialValidation.url,
      method: request.method,
      headers: filterRequestHeaders(request.headers),
      body: request.body,
    };
    let redirectCount = 0;
    let isRedirectHop = false;

    for (;;) {
      const remaining = deadline - this.clock();
      if (remaining <= 0) {
        throw new GatewayError("TARGET_TIMEOUT", "Target request timed out");
      }

      let addresses: ResolvedAddress[];
      try {
        const hostname = normalizeHostname(state.url.hostname);
        addresses = await withTimeout(
          resolveValidatedAddresses(hostname, this.resolver, this.classifier),
          remaining,
        );
      } catch (err) {
        if (err instanceof SsrfBlockedError) {
          throw new GatewayError(
            isRedirectHop ? "TARGET_REDIRECT_BLOCKED" : "SSRF_BLOCKED",
            isRedirectHop ? "Redirect target is not allowed" : "Target address is blocked",
          );
        }
        if (err instanceof DeadlineExceeded) {
          throw new GatewayError("TARGET_TIMEOUT", "Target request timed out");
        }
        if (err instanceof DnsResolutionError) {
          throw new GatewayError("TARGET_DNS_FAILED", "Target DNS resolution failed");
        }
        throw new GatewayError("TARGET_DNS_FAILED", "Target DNS resolution failed");
      }

      const attemptRemaining = deadline - this.clock();
      if (attemptRemaining <= 0) {
        throw new GatewayError("TARGET_TIMEOUT", "Target request timed out");
      }

      let response: TargetResponse;
      try {
        response = await this.transport.request({
          url: state.url,
          method: state.method,
          headers: filterRequestHeaders(state.headers),
          body: state.body,
          addresses,
          timeoutMs: attemptRemaining,
          maxResponseBytes: request.options.maxResponseBytes,
        });
      } catch (err) {
        if (err instanceof GatewayError) throw err;
        throw new GatewayError("TARGET_CONNECT_FAILED", "Target connection failed");
      }

      const redirect = resolveRedirect({
        state,
        statusCode: response.statusCode,
        location: headerValue(response.headers, "location"),
        followRedirects: request.options.followRedirects,
        maxRedirects: request.options.maxRedirects,
        redirectCount,
        allowedPorts: this.config.allowedPorts,
      });

      if (redirect.type === "follow") {
        state = redirect.state;
        redirectCount = redirect.redirectCount;
        isRedirectHop = true;
        continue;
      }

      return {
        statusCode: response.statusCode,
        headers: response.headers,
        body: response.body,
      };
    }
  }
}
