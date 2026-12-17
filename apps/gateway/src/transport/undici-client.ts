import { request as undiciRequest } from "undici";
import { GatewayError, type ErrorCode } from "../core/error-mapper";
import type { ResolvedAddress } from "../security/dns-resolver";
import { BodyLimitExceededError, BodyLimiter } from "./body-limiter";
import { DispatcherPool } from "./dispatcher-pool";

export interface TargetRequest {
  url: URL;
  method: string;
  headers: Record<string, string>;
  body: Buffer | null;
  addresses: ResolvedAddress[];
  timeoutMs: number;
  maxResponseBytes: number;
}

export interface TargetResponse {
  statusCode: number;
  headers: Record<string, string[]>;
  body: Buffer;
}

export interface Transport {
  request(req: TargetRequest): Promise<TargetResponse>;
}

const TLS_CODE_SET = new Set([
  "CERT_HAS_EXPIRED",
  "CERT_NOT_YET_VALID",
  "CERT_UNTRUSTED",
  "CERT_REVOKED",
  "DEPTH_ZERO_SELF_SIGNED_CERT",
  "SELF_SIGNED_CERT_IN_CHAIN",
  "UNABLE_TO_VERIFY_LEAF_SIGNATURE",
  "UNABLE_TO_GET_ISSUER_CERT",
  "UNABLE_TO_GET_ISSUER_CERT_LOCALLY",
  "ERR_TLS_CERT_ALTNAME_INVALID",
  "ERR_SSL_WRONG_VERSION_NUMBER",
  "HOSTNAME_MISMATCH",
]);

const TLS_PREFIXES = ["ERR_TLS_", "ERR_SSL_", "ERR_OSSL_"];

const DNS_CODES = new Set(["ENOTFOUND", "EAI_AGAIN", "EAI_FAIL", "EAI_NONAME", "EAI_NODATA", "ENODATA"]);
const TIMEOUT_CODES = new Set([
  "UND_ERR_CONNECT_TIMEOUT",
  "UND_ERR_HEADERS_TIMEOUT",
  "UND_ERR_BODY_TIMEOUT",
  "ETIMEDOUT",
  "ABORT_ERR",
  "ABORT",
]);
const RESPONSE_CODES = new Set([
  "UND_ERR_SOCKET",
  "UND_ERR_CLOSED",
  "UND_ERR_DESTROYED",
  "UND_ERR_RES_CONTENT_LENGTH_MISMATCH",
  "UND_ERR_REQ_CONTENT_LENGTH_MISMATCH",
]);
const CONNECT_CODES = new Set([
  "ECONNREFUSED",
  "ECONNRESET",
  "EPIPE",
  "EHOSTUNREACH",
  "ENETUNREACH",
  "EADDRNOTAVAIL",
  "ECONNABORTED",
]);

function collectErrorCodes(err: unknown): string[] {
  const codes: string[] = [];
  let cur: unknown = err;
  for (let i = 0; i < 6 && cur !== null && typeof cur === "object"; i++) {
    const obj = cur as { code?: unknown; name?: unknown; cause?: unknown };
    if (typeof obj.code === "string" && obj.code.length > 0) codes.push(obj.code);
    if (typeof obj.name === "string" && (obj.name === "AbortError" || obj.name === "TimeoutError")) {
      codes.push("ABORT");
    }
    cur = obj.cause;
  }
  return codes;
}

function isTlsCode(code: string): boolean {
  if (TLS_CODE_SET.has(code)) return true;
  return TLS_PREFIXES.some((prefix) => code.startsWith(prefix));
}

export function mapNetworkError(err: unknown, timedOut: boolean): GatewayError {
  if (err instanceof GatewayError) return err;
  if (timedOut) return new GatewayError("TARGET_TIMEOUT", "Target request timed out");
  const codes = collectErrorCodes(err);
  let code: ErrorCode = "TARGET_CONNECT_FAILED";
  if (codes.some((c) => DNS_CODES.has(c))) {
    code = "TARGET_DNS_FAILED";
  } else if (codes.some((c) => TIMEOUT_CODES.has(c))) {
    code = "TARGET_TIMEOUT";
  } else if (codes.some((c) => isTlsCode(c))) {
    code = "TARGET_TLS_FAILED";
  } else if (codes.some((c) => RESPONSE_CODES.has(c))) {
    code = "TARGET_RESPONSE_ERROR";
  } else if (codes.some((c) => CONNECT_CODES.has(c))) {
    code = "TARGET_CONNECT_FAILED";
  }

  const messages: Record<string, string> = {
    TARGET_DNS_FAILED: "Target DNS resolution failed",
    TARGET_TLS_FAILED: "Target TLS handshake failed",
    TARGET_TIMEOUT: "Target request timed out",
    TARGET_RESPONSE_ERROR: "Target response could not be read",
    TARGET_CONNECT_FAILED: "Target connection failed",
  };
  const suffix = codes.length > 0 ? ` (${codes[0]})` : "";
  return new GatewayError(code, `${messages[code]}${suffix}`);
}

function headersToRecord(headers: Record<string, string | string[] | undefined>): Record<string, string[]> {
  const out: Record<string, string[]> = {};
  for (const [key, value] of Object.entries(headers)) {
    if (value === undefined) continue;
    const lower = key.toLowerCase();
    if (Array.isArray(value)) {
      out[lower] = value.map(String);
    } else {
      out[lower] = [String(value)];
    }
  }
  return out;
}

export class UndiciTransport implements Transport {
  private readonly pool: DispatcherPool;

  constructor(pool: DispatcherPool = new DispatcherPool()) {
    this.pool = pool;
  }

  async request(req: TargetRequest): Promise<TargetResponse> {
    const agent = this.pool.create(req.addresses);
    const controller = new AbortController();
    let timedOut = false;
    const timer = setTimeout(() => {
      timedOut = true;
      controller.abort();
    }, Math.max(1, req.timeoutMs));

    try {
      const res = await undiciRequest(req.url, {
        method: req.method,
        headers: req.headers,
        body: req.body ?? undefined,
        dispatcher: agent,
        headersTimeout: Math.max(1, req.timeoutMs),
        bodyTimeout: Math.max(1, req.timeoutMs),
        signal: controller.signal,
      });

      const limiter = new BodyLimiter(req.maxResponseBytes);
      const chunks: Buffer[] = [];
      try {
        for await (const chunk of res.body) {
          const buf = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk as Uint8Array);
          try {
            limiter.push(buf);
          } catch (limitErr) {
            if (limitErr instanceof BodyLimitExceededError) {
              controller.abort();
              res.body.destroy();
              throw new GatewayError("RESPONSE_TOO_LARGE", "Target response exceeds maximum allowed size");
            }
            throw limitErr;
          }
          chunks.push(buf);
        }
      } catch (bodyErr) {
        if (bodyErr instanceof GatewayError) throw bodyErr;
        throw mapNetworkError(bodyErr, timedOut);
      }

      return {
        statusCode: res.statusCode,
        headers: headersToRecord(res.headers as Record<string, string | string[] | undefined>),
        body: Buffer.concat(chunks),
      };
    } catch (err) {
      if (err instanceof GatewayError) throw err;
      throw mapNetworkError(err, timedOut);
    } finally {
      clearTimeout(timer);
      await this.pool.release(agent);
    }
  }
}
