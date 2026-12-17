import type { AdapterRequest, AdapterResponse, FetchLike, HttpAdapter } from "../transport.js";
import { sendWithFetch } from "./fetch.js";

export function createBunAdapter(fetchImpl?: FetchLike): HttpAdapter {
  return {
    name: "bun",
    send(request: AdapterRequest): Promise<AdapterResponse> {
      const impl = fetchImpl ?? ((globalThis as { fetch?: FetchLike }).fetch as FetchLike | undefined);
      if (typeof impl !== "function") {
        return Promise.reject(new Error("No fetch implementation available"));
      }
      return sendWithFetch(impl, request);
    },
  };
}

export const bunAdapter: HttpAdapter = createBunAdapter();
