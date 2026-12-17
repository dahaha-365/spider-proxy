<?php

declare(strict_types=1);

namespace SpiderProxy\Models;

use SpiderProxy\Exception\ErrorCatalog;

/**
 * Protocol V1 proxy request payload (POST /v1/proxy JSON body).
 */
final class ProxyRequest
{
    public const SUPPORTED_METHODS = ['GET', 'HEAD', 'POST', 'PUT', 'PATCH', 'DELETE', 'OPTIONS'];
    public const MIN_TIMEOUT_MS = 1000;
    public const MAX_TIMEOUT_MS = 24000;
    public const MAX_REDIRECTS_LIMIT = 5;
    public const MAX_RESPONSE_BYTES_LIMIT = 4194304;

    /** @var array<string, string> lowercase header name => value */
    public readonly array $headers;

    /**
     * @param array<string, string> $headers
     */
    public function __construct(
        public readonly string $method,
        public readonly string $url,
        array $headers = [],
        public readonly ?string $body = null,
        public readonly int $timeoutMs = self::MAX_TIMEOUT_MS,
        public readonly bool $followRedirects = true,
        public readonly int $maxRedirects = self::MAX_REDIRECTS_LIMIT,
        public readonly int $maxResponseBytes = self::MAX_RESPONSE_BYTES_LIMIT
    ) {
        $normalized = [];
        foreach ($headers as $name => $value) {
            $normalized[strtolower((string) $name)] = (string) $value;
        }
        ksort($normalized);
        $this->headers = $normalized;
    }

    /**
     * Wire payload matching packages/protocol/schemas/request.schema.json.
     *
     * @return array<string, mixed>
     */
    public function toWireArray(): array
    {
        $body = null;
        if ($this->body !== null && $this->body !== '') {
            $body = [
                'encoding' => 'base64',
                'data' => base64_encode($this->body),
            ];
        }

        return [
            'url' => $this->url,
            'method' => strtoupper($this->method),
            'headers' => count($this->headers) === 0 ? new \stdClass() : $this->headers,
            'body' => $body,
            'options' => [
                'timeoutMs' => $this->timeoutMs,
                'followRedirects' => $this->followRedirects,
                'maxRedirects' => $this->maxRedirects,
                'maxResponseBytes' => $this->maxResponseBytes,
            ],
        ];
    }

    /** Compact JSON bytes; sign exactly these bytes and send them unchanged. */
    public function toJson(): string
    {
        $json = json_encode($this->toWireArray(), JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
        if ($json === false) {
            throw ErrorCatalog::create(
                'INVALID_REQUEST',
                'Unable to serialize proxy request: ' . json_last_error_msg(),
                400
            );
        }
        return $json;
    }
}
