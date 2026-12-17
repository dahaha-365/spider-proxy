import { GatewayError } from "../core/error-mapper";
import { validateTargetUrl } from "./url-validator";

export const REDIRECT_STATUSES = new Set([301, 302, 303, 307, 308]);

export interface RedirectState {
  url: URL;
  method: string;
  headers: Record<string, string>;
  body: Buffer | null;
}

export interface RedirectInput {
  state: RedirectState;
  statusCode: number;
  location: string | undefined;
  followRedirects: boolean;
  maxRedirects: number;
  redirectCount: number;
  allowedPorts: number[];
}

export type RedirectResolution =
  | { type: "response" }
  | { type: "follow"; state: RedirectState; redirectCount: number };

function dropBodyHeaders(headers: Record<string, string>): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(headers)) {
    const key = k.toLowerCase();
    if (key === "content-type" || key === "content-length" || key === "content-encoding" || key === "content-language") {
      continue;
    }
    out[key] = v;
  }
  return out;
}

export function resolveRedirect(input: RedirectInput): RedirectResolution {
  const { state, statusCode, location } = input;
  if (!REDIRECT_STATUSES.has(statusCode) || !location) {
    return { type: "response" };
  }
  if (!input.followRedirects) {
    return { type: "response" };
  }
  if (input.redirectCount >= input.maxRedirects) {
    throw new GatewayError("TARGET_REDIRECT_BLOCKED", "Maximum redirect count exceeded");
  }

  let nextUrl: URL;
  try {
    nextUrl = new URL(location, state.url);
  } catch {
    throw new GatewayError("TARGET_REDIRECT_BLOCKED", "Invalid redirect location");
  }

  const validation = validateTargetUrl(nextUrl.href, { allowedPorts: input.allowedPorts });
  if (!validation.ok) {
    throw new GatewayError("TARGET_REDIRECT_BLOCKED", "Redirect target is not allowed");
  }

  let method = state.method;
  let body = state.body;
  let headers = { ...state.headers };
  const dropBody = () => {
    method = "GET";
    body = null;
    headers = dropBodyHeaders(headers);
  };

  if (statusCode === 303) {
    if (method !== "HEAD") dropBody();
  } else if ((statusCode === 301 || statusCode === 302) && method === "POST") {
    dropBody();
  }

  if (nextUrl.origin !== state.url.origin) {
    const safe: Record<string, string> = {};
    for (const [k, v] of Object.entries(headers)) {
      const key = k.toLowerCase();
      if (key === "authorization" || key === "cookie" || key === "proxy-authorization") continue;
      safe[key] = v;
    }
    headers = safe;
  }

  return {
    type: "follow",
    state: {
      url: validation.url,
      method,
      headers,
      body,
    },
    redirectCount: input.redirectCount + 1,
  };
}
