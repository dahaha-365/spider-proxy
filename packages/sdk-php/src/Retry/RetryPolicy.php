<?php

declare(strict_types=1);

namespace SpiderProxy\Retry;

use SpiderProxy\Exception\ErrorCatalog;

/**
 * Unified retry decision table and backoff (retry.md).
 */
final class RetryPolicy
{
    public const DEFAULT_METHODS = ['GET', 'HEAD', 'OPTIONS'];
    public const DEFAULT_STATUSES = [408, 425, 429, 500, 502, 503, 504];
    public const DEFAULT_MAX_ATTEMPTS = 3;
    public const DEFAULT_BACKOFF_BASE_MS = 200;
    public const DEFAULT_BACKOFF_MAX_MS = 3000;
    public const DEFAULT_JITTER = true;

    /** @var string[] */
    private array $retryableMethods;

    /** @var int[] */
    private array $retryableStatuses;

    private int $maxAttempts;
    private int $backoffBaseMs;
    private int $backoffMaxMs;
    private bool $jitter;

    /**
     * @param array<string, mixed> $config partial retry config
     */
    public function __construct(array $config = [])
    {
        $methods = $config['retryableMethods'] ?? self::DEFAULT_METHODS;
        if (!is_array($methods)) {
            $methods = self::DEFAULT_METHODS;
        }
        $normalizedMethods = [];
        foreach ($methods as $method) {
            $normalizedMethods[] = strtoupper((string) $method);
        }

        $statuses = $config['retryableStatuses'] ?? self::DEFAULT_STATUSES;
        if (!is_array($statuses)) {
            $statuses = self::DEFAULT_STATUSES;
        }
        $normalizedStatuses = [];
        foreach ($statuses as $status) {
            $normalizedStatuses[] = (int) $status;
        }

        $this->retryableMethods = $normalizedMethods;
        $this->retryableStatuses = $normalizedStatuses;
        $this->maxAttempts = max(1, (int) ($config['maxAttempts'] ?? self::DEFAULT_MAX_ATTEMPTS));
        $this->backoffBaseMs = max(0, (int) ($config['backoffBaseMs'] ?? self::DEFAULT_BACKOFF_BASE_MS));
        $this->backoffMaxMs = max(0, (int) ($config['backoffMaxMs'] ?? self::DEFAULT_BACKOFF_MAX_MS));
        $this->jitter = (bool) ($config['jitter'] ?? self::DEFAULT_JITTER);
    }

    /**
     * @param array<string, mixed> $config
     */
    public static function fromArray(array $config = []): self
    {
        return new self($config);
    }

    public function maxAttempts(): int
    {
        return $this->maxAttempts;
    }

    /**
     * @return string[]
     */
    public function retryableMethods(): array
    {
        return $this->retryableMethods;
    }

    /**
     * @return int[]
     */
    public function retryableStatuses(): array
    {
        return $this->retryableStatuses;
    }

    public function backoffBaseMs(): int
    {
        return $this->backoffBaseMs;
    }

    public function backoffMaxMs(): int
    {
        return $this->backoffMaxMs;
    }

    public function jitter(): bool
    {
        return $this->jitter;
    }

    public function isRetryableStatus(int $status): bool
    {
        return in_array($status, $this->retryableStatuses, true);
    }

    /** secureReplay = method in retryableMethods OR caller declared idempotent. */
    public function secureReplay(string $method, bool $idempotent = false): bool
    {
        if ($idempotent) {
            return true;
        }
        return in_array(strtoupper($method), $this->retryableMethods, true);
    }

    /**
     * shouldRetry(method, outcome, attempt, maxAttempts, idempotent,
     * deadlineExceeded) from retry.md.
     *
     * Outcome shapes (match retry.json):
     *   ['kind' => 'gateway_error', 'code' => 'TARGET_TIMEOUT']
     *   ['kind' => 'target_status', 'status' => 503]
     *   ['kind' => 'success', 'status' => 200]
     *
     * @param array<string, mixed> $outcome
     */
    public function shouldRetry(
        string $method,
        array $outcome,
        int $attempt,
        int $maxAttempts,
        bool $idempotent = false,
        bool $deadlineExceeded = false
    ): bool {
        if ($attempt >= $maxAttempts) {
            return false;
        }
        if ($deadlineExceeded) {
            return false;
        }

        $kind = $outcome['kind'] ?? 'success';
        if ($kind === 'gateway_error') {
            if (!$this->secureReplay($method, $idempotent)) {
                return false;
            }
            return ErrorCatalog::isRetryable((string) ($outcome['code'] ?? ''));
        }
        if ($kind === 'target_status') {
            if (!$this->secureReplay($method, $idempotent)) {
                return false;
            }
            return in_array((int) ($outcome['status'] ?? 0), $this->retryableStatuses, true);
        }
        return false;
    }

    /**
     * Backoff for the failed 1-based attempt number:
     *   base  = min(backoffMaxMs, backoffBaseMs * 2^(attempt - 1))
     *   delay = jitter ? floor(rng() * base) : base
     */
    public function computeBackoffMs(int $attempt, ?callable $rng = null): int
    {
        $attempt = max(1, $attempt);
        $raw = $this->backoffBaseMs;
        for ($i = 1; $i < $attempt; $i++) {
            $raw *= 2;
            if ($raw >= $this->backoffMaxMs) {
                $raw = $this->backoffMaxMs;
                break;
            }
        }
        $base = (int) min($this->backoffMaxMs, $raw);
        if ($base <= 0) {
            return 0;
        }
        if (!$this->jitter) {
            return $base;
        }

        $sample = 0.0;
        if ($rng !== null) {
            $rawSample = $rng();
            if (is_int($rawSample) || is_float($rawSample)) {
                $sample = (float) $rawSample;
            }
        } else {
            $sample = random_int(0, 1000000000) / 1000000001.0;
        }
        if ($sample < 0.0) {
            $sample = 0.0;
        }
        $delay = (int) floor($sample * $base);
        if ($delay >= $base) {
            $delay = $base - 1;
        }
        if ($delay < 0) {
            $delay = 0;
        }
        return $delay;
    }
}
