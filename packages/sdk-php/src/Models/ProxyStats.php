<?php

declare(strict_types=1);

namespace SpiderProxy\Models;

/**
 * Client-level request counters (logical requests and attempts).
 */
final class ProxyStats
{
    public int $requests = 0;
    public int $attempts = 0;
    public int $retries = 0;
    public int $gatewayErrors = 0;
    public int $targetResponses = 0;

    /**
     * @return array{requests: int, attempts: int, retries: int, gatewayErrors: int, targetResponses: int}
     */
    public function toArray(): array
    {
        return [
            'requests' => $this->requests,
            'attempts' => $this->attempts,
            'retries' => $this->retries,
            'gatewayErrors' => $this->gatewayErrors,
            'targetResponses' => $this->targetResponses,
        ];
    }
}
