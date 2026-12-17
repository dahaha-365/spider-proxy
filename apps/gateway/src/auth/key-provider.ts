import type { AuthConfig } from "../config/env";

export interface KeyProvider {
  getSecret(keyId: string): string | null;
}

export class StaticKeyProvider implements KeyProvider {
  private readonly keys: Record<string, string>;

  constructor(keys: Record<string, string>) {
    this.keys = { ...keys };
  }

  getSecret(keyId: string): string | null {
    if (!keyId) return null;
    const secret = this.keys[keyId];
    return typeof secret === "string" && secret.length > 0 ? secret : null;
  }

  static fromConfig(auth: AuthConfig): StaticKeyProvider {
    const keys: Record<string, string> = { ...auth.keys };
    if (auth.keyId && auth.secret) keys[auth.keyId] = auth.secret;
    return new StaticKeyProvider(keys);
  }
}
