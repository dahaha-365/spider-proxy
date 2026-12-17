import { filterResponseHeaders } from "../security/header-filter";
import { encodeBase64 } from "../utils/base64";

export interface LambdaProxyResponse {
  statusCode: number;
  headers: Record<string, string>;
  cookies?: string[];
  body: string;
  isBase64Encoded: boolean;
}

const TEXTUAL_EXACT = new Set([
  "application/json",
  "application/xml",
  "application/javascript",
  "application/x-javascript",
  "application/ecmascript",
  "application/x-www-form-urlencoded",
  "application/graphql",
  "application/xhtml+xml",
]);

function isTextualContentType(contentType: string | undefined): boolean | null {
  if (!contentType) return null;
  const mime = contentType.split(";")[0]!.trim().toLowerCase();
  if (mime.startsWith("text/")) return true;
  if (TEXTUAL_EXACT.has(mime)) return true;
  if (mime.endsWith("+json") || mime.endsWith("+xml")) return true;
  return false;
}

function decodeUtf8Strict(body: Buffer): string | null {
  try {
    return new TextDecoder("utf-8", { fatal: true }).decode(body);
  } catch {
    return null;
  }
}

export function shouldSendAsText(contentType: string | undefined, body: Buffer): boolean {
  const textual = isTextualContentType(contentType);
  if (body.length === 0) return true;
  if (textual === true) return decodeUtf8Strict(body) !== null;
  if (textual === false) return false;
  // No Content-Type: fall back to UTF-8 detection, refusing NUL bytes.
  if (body.includes(0)) return false;
  return decodeUtf8Strict(body) !== null;
}

function firstHeader(headers: Record<string, string[]>, name: string): string | undefined {
  const values = headers[name.toLowerCase()];
  return values && values.length > 0 ? values[0] : undefined;
}

export interface NormalizeResponseInput {
  statusCode: number;
  headers: Record<string, string[]>;
  body: Buffer;
  requestId: string;
  gatewayVersion: string;
}

export function normalizeTargetResponse(input: NormalizeResponseInput): LambdaProxyResponse {
  const filtered = filterResponseHeaders(input.headers);
  const contentType = firstHeader(input.headers, "content-type");
  const textual = shouldSendAsText(contentType, input.body);

  const headers: Record<string, string> = { ...filtered.headers };
  headers["X-SP-Request-Id"] = input.requestId;
  headers["X-SP-Gateway-Version"] = input.gatewayVersion;

  const response: LambdaProxyResponse = {
    statusCode: input.statusCode,
    headers,
    body: textual ? input.body.toString("utf8") : encodeBase64(input.body),
    isBase64Encoded: !textual,
  };
  if (filtered.setCookies.length > 0) {
    response.cookies = filtered.setCookies;
  }
  return response;
}
