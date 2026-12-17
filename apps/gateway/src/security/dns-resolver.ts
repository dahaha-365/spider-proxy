import { lookup } from "node:dns/promises";
import { isIP } from "node:net";
import { classifyIp } from "./ip-classifier";

export interface ResolvedAddress {
  address: string;
  family: 4 | 6;
}

export class DnsResolutionError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "DnsResolutionError";
  }
}

export class SsrfBlockedError extends Error {
  readonly reason: string;

  constructor(reason: string) {
    super(`Target address is blocked: ${reason}`);
    this.name = "SsrfBlockedError";
    this.reason = reason;
  }
}

export interface DnsResolver {
  resolve(hostname: string): Promise<ResolvedAddress[]>;
}

export const systemDnsResolver: DnsResolver = {
  async resolve(hostname: string): Promise<ResolvedAddress[]> {
    const literal = isIP(hostname);
    if (literal === 4 || literal === 6) {
      return [{ address: hostname, family: literal }];
    }
    try {
      const results = await lookup(hostname, { all: true, verbatim: true });
      return results
        .filter((r): r is { address: string; family: 4 | 6 } => r.family === 4 || r.family === 6)
        .map((r) => ({ address: r.address, family: r.family }));
    } catch (err) {
      const code = (err as NodeJS.ErrnoException).code ?? "DNS_ERROR";
      throw new DnsResolutionError(`DNS resolution failed (${code})`);
    }
  },
};

/**
 * Resolve a hostname and validate every returned address. Any blocked address
 * rejects the entire host, so a mixed public/private DNS answer cannot be used.
 */
export async function resolveValidatedAddresses(
  hostname: string,
  resolver: DnsResolver,
  classifier: (ip: string) => boolean = (ip) => classifyIp(ip).blocked,
): Promise<ResolvedAddress[]> {
  let addresses: ResolvedAddress[];
  try {
    addresses = await resolver.resolve(hostname);
  } catch (err) {
    if (err instanceof DnsResolutionError) throw err;
    throw new DnsResolutionError("DNS resolution failed");
  }
  if (!addresses || addresses.length === 0) {
    throw new DnsResolutionError("DNS resolution returned no addresses");
  }
  for (const addr of addresses) {
    if (isIP(addr.address) === 0) {
      throw new DnsResolutionError("DNS resolution returned an invalid address");
    }
    if (classifier(addr.address)) {
      const info = classifyIp(addr.address);
      throw new SsrfBlockedError(info.reason ?? "blocked address");
    }
  }
  return addresses;
}
