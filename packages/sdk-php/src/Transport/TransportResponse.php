<?php

declare(strict_types=1);

namespace SpiderProxy\Transport;

/**
 * Raw HTTP response received from a gateway node.
 */
final class TransportResponse
{
    public readonly int $statusCode;

    /** @var array<string, string[]> lowercase header name => list of values */
    public readonly array $headers;

    public readonly string $body;

    /**
     * @param array<string, string[]> $headers
     */
    public function __construct(int $statusCode, array $headers, string $body)
    {
        $normalized = [];
        foreach ($headers as $name => $values) {
            $list = [];
            foreach ((array) $values as $value) {
                $list[] = (string) $value;
            }
            $normalized[strtolower((string) $name)] = $list;
        }
        $this->statusCode = $statusCode;
        $this->headers = $normalized;
        $this->body = $body;
    }

    public function hasHeader(string $name): bool
    {
        return array_key_exists(strtolower($name), $this->headers);
    }

    /**
     * @return string[]
     */
    public function headerValues(string $name): array
    {
        return $this->headers[strtolower($name)] ?? [];
    }

    public function header(string $name): ?string
    {
        $values = $this->headers[strtolower($name)] ?? [];
        return count($values) > 0 ? $values[0] : null;
    }
}
