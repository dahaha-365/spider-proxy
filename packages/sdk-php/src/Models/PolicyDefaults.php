<?php

declare(strict_types=1);

namespace SpiderProxy\Models;

final class PolicyDefaults
{
    public readonly string $strategy;
    public readonly int $timeoutMs;
    public readonly int $maxRetries;
    public readonly bool $affinity;

    public function __construct(string $strategy, int $timeoutMs, int $maxRetries, bool $affinity = false)
    {
        $this->strategy = $strategy;
        $this->timeoutMs = $timeoutMs;
        $this->maxRetries = $maxRetries;
        $this->affinity = $affinity;
    }

    /**
     * @param array<string, mixed> $data
     */
    public static function fromArray(array $data): self
    {
        return new self(
            (string) ($data['strategy'] ?? 'auto'),
            (int) ($data['timeoutMs'] ?? 25000),
            (int) ($data['maxRetries'] ?? 2),
            (bool) ($data['affinity'] ?? false)
        );
    }

    /**
     * @return array{strategy: string, timeoutMs: int, maxRetries: int, affinity: bool}
     */
    public function toArray(): array
    {
        return [
            'strategy' => $this->strategy,
            'timeoutMs' => $this->timeoutMs,
            'maxRetries' => $this->maxRetries,
            'affinity' => $this->affinity,
        ];
    }
}
