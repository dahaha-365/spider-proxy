export class BodyLimitExceededError extends Error {
  readonly limit: number;

  constructor(limit: number) {
    super(`Response body exceeded ${limit} bytes`);
    this.name = "BodyLimitExceededError";
    this.limit = limit;
  }
}

export class BodyLimiter {
  private size = 0;
  private readonly limit: number;

  constructor(limit: number) {
    this.limit = limit;
  }

  push(chunk: Uint8Array): void {
    this.size += chunk.byteLength;
    if (this.size > this.limit) {
      throw new BodyLimitExceededError(this.limit);
    }
  }

  get bytes(): number {
    return this.size;
  }
}
