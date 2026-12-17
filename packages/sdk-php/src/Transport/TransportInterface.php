<?php

declare(strict_types=1);

namespace SpiderProxy\Transport;

use GuzzleHttp\Promise\PromiseInterface;

/**
 * Gateway HTTP transport. Implementations send the signed gateway request
 * and must never contact the target URL directly.
 */
interface TransportInterface
{
    /**
     * @param array<string, string> $headers
     *
     * @throws TransportException when no usable response is received
     */
    public function send(
        string $method,
        string $url,
        array $headers,
        string $body,
        float $timeoutSeconds
    ): TransportResponse;

    /**
     * Asynchronous variant resolving to a TransportResponse. Rejections with
     * TransportException signal gateway/transport failures.
     *
     * @param array<string, string> $headers
     *
     * @return PromiseInterface
     */
    public function sendAsync(
        string $method,
        string $url,
        array $headers,
        string $body,
        float $timeoutSeconds
    ): PromiseInterface;
}
