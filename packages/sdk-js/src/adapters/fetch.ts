import type { AdapterRequest, AdapterResponse, FetchLike, HttpAdapter } from "../transport.js";

export function headersToRecord(headers: unknown): Record<string, string[]> {
  const out: Record<string, string[]> = {};
  if (!headers || typeof headers !== "object") return out;

  const add = (name: unknown, value: unknown): void => {
    const key = String(name).toLowerCase();
    if (value === undefined || value === null) return;
    if (Array.isArray(value)) {
      const values = value.map((item) => String(item));
      if (values.length > 0) out[key] = (out[key] ?? []).concat(values);
      return;
    }
    out[key] = (out[key] ?? []).concat([String(value)]);
  };

  const candidate = headers as {
    entries?: () => Iterable<[unknown, unknown]>;
    forEach?: (cb: (value: unknown, key: unknown) => void) => void;
    getSetCookie?: () => string[];
    raw?: () => Record<string, string[]>;
  };

  if (typeof candidate.entries === "function") {
    for (const pair of candidate.entries()) {
      if (!pair) continue;
      const key = String(pair[0]).toLowerCase();
      if (key === "set-cookie") continue;
      add(pair[0], pair[1]);
    }
    if (typeof candidate.getSetCookie === "function") {
      const cookies = candidate.getSetCookie();
      if (Array.isArray(cookies) && cookies.length > 0) {
        out["set-cookie"] = cookies.map((c) => String(c));
      }
    } else if (typeof candidate.raw === "function") {
      const raw = candidate.raw();
      const cookieKey = Object.keys(raw).find((k) => k.toLowerCase() === "set-cookie");
      if (cookieKey) out["set-cookie"] = raw[cookieKey]!.map(String);
    }
    return out;
  }

  if (Array.isArray(headers)) {
    for (const pair of headers) {
      if (Array.isArray(pair) && pair.length >= 2) add(pair[0], pair[1]);
    }
    return out;
  }

  for (const [key, value] of Object.entries(headers as Record<string, unknown>)) {
    add(key, value);
  }
  return out;
}

export async function sendWithFetch(fetchImpl: FetchLike, request: AdapterRequest): Promise<AdapterResponse> {
  if (typeof fetchImpl !== "function") {
    throw new Error("No fetch implementation available");
  }
  const init: Record<string, unknown> = {
    method: request.method,
    headers: request.headers,
    body: request.body,
  };
  if (request.signal) init.signal = request.signal;
  const raw = (await fetchImpl(request.url, init)) as {
    status?: number;
    statusCode?: number;
    headers?: unknown;
    arrayBuffer?: () => Promise<ArrayBuffer>;
  };
  if (!raw || typeof raw !== "object") {
    throw new Error("Fetch returned an invalid response");
  }
  const statusCode =
    typeof raw.status === "number"
      ? raw.status
      : typeof raw.statusCode === "number"
        ? raw.statusCode
        : 0;
  let body = new Uint8Array(0);
  if (typeof raw.arrayBuffer === "function") {
    body = new Uint8Array(await raw.arrayBuffer());
  }
  return {
    statusCode,
    headers: headersToRecord(raw.headers ?? {}),
    body,
  };
}

export function createFetchAdapter(fetchImpl?: FetchLike): HttpAdapter {
  return {
    name: "fetch",
    send(request: AdapterRequest): Promise<AdapterResponse> {
      const impl =
        fetchImpl ?? ((globalThis as { fetch?: FetchLike }).fetch as FetchLike | undefined);
      if (typeof impl !== "function") {
        return Promise.reject(new Error("No fetch implementation available"));
      }
      return sendWithFetch(impl, request);
    },
  };
}

export const fetchAdapter: HttpAdapter = createFetchAdapter();
