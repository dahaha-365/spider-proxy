export interface RequestMetric {
  requestId: string;
  protocol: "v1" | "legacy" | "internal";
  outcome: "success" | "error";
  statusCode: number;
  durationMs: number;
  errorCode?: string;
}

export interface MetricsSnapshot {
  requests: number;
  successes: number;
  errors: number;
  errorsByCode: Record<string, number>;
}

export class InMemoryMetrics {
  private requests = 0;
  private successes = 0;
  private errorCodes: Record<string, number> = {};

  record(metric: RequestMetric): void {
    this.requests += 1;
    if (metric.outcome === "success") {
      this.successes += 1;
    } else if (metric.errorCode) {
      this.errorCodes[metric.errorCode] = (this.errorCodes[metric.errorCode] ?? 0) + 1;
    }
  }

  snapshot(): MetricsSnapshot {
    const errors = Object.values(this.errorCodes).reduce((a, b) => a + b, 0);
    return {
      requests: this.requests,
      successes: this.successes,
      errors,
      errorsByCode: { ...this.errorCodes },
    };
  }
}
