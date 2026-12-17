import { Agent } from "undici";
import type { ResolvedAddress } from "./dns-resolver";

type LookupCallback = (
  err: NodeJS.ErrnoException | null,
  address: string | { address: string; family: number }[],
  family?: number,
) => void;

type LookupOptions = { family?: number | string; all?: boolean; hints?: number } | LookupCallback;

/**
 * Build a dns.lookup-compatible function that only ever returns the validated
 * addresses. The connection layer still passes the original hostname for TLS
 * SNI and certificate validation, so DNS rebinding between validation and
 * connect cannot redirect the socket to a different IP.
 */
export function createPinnedLookup(addresses: ResolvedAddress[]) {
  const pinned = addresses.map((a) => ({ address: a.address, family: a.family }));
  return function pinnedLookup(_hostname: string, options: LookupOptions, callback?: LookupCallback): void {
    let opts: { family?: number | string; all?: boolean } = {};
    let cb = callback;
    if (typeof options === "function") {
      cb = options;
    } else if (options && typeof options === "object") {
      opts = options;
    }
    if (!cb) return;

    let family = 0;
    if (opts.family === 4 || opts.family === "IPv4") family = 4;
    else if (opts.family === 6 || opts.family === "IPv6") family = 6;

    const matches = family === 0 ? pinned : pinned.filter((a) => a.family === family);
    if (matches.length === 0) {
      const err = new Error(`getaddrinfo ENOTFOUND (pinned addresses unavailable)`) as NodeJS.ErrnoException;
      err.code = "ENOTFOUND";
      cb(err, opts.all ? [] : "");
      return;
    }
    if (opts.all) {
      cb(null, matches.map((m) => ({ address: m.address, family: m.family })));
    } else {
      cb(null, matches[0]!.address, matches[0]!.family);
    }
  };
}

export function createPinnedAgent(addresses: ResolvedAddress[]): Agent {
  return new Agent({
    connect: {
      lookup: createPinnedLookup(addresses),
    },
  });
}
