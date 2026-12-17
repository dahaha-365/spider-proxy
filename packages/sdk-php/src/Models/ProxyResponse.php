<?php

declare(strict_types=1);

namespace SpiderProxy\Models;

use GuzzleHttp\Psr7\Response;
use SpiderProxy\Transport\TransportResponse;

/**
 * PSR-7 response for a target website response passed through by the gateway.
 *
 * Extends Guzzle's PSR-7 Response so it can be used anywhere a
 * Psr\Http\Message\ResponseInterface is expected, and adds accessors for the
 * proxy metadata returned alongside the target response.
 */
class ProxyResponse extends Response
{
    private string $proxyRequestId;
    private ?string $proxyGatewayVersion;
    private ?string $proxyNodeId;
    private float $proxyElapsedMs;
    private int $proxyAttempts;

    /**
     * @param array<string, string|string[]> $headers
     */
    public function __construct(
        int $status = 200,
        array $headers = [],
        ?string $body = null,
        string $requestId = '',
        ?string $gatewayVersion = null,
        ?string $nodeId = null,
        float $elapsedMs = 0.0,
        int $attempts = 1,
        ?string $reason = null
    ) {
        parent::__construct($status, $headers, $body, '1.1', $reason);
        $this->proxyRequestId = $requestId;
        $this->proxyGatewayVersion = $gatewayVersion;
        $this->proxyNodeId = $nodeId;
        $this->proxyElapsedMs = $elapsedMs;
        $this->proxyAttempts = $attempts;
    }

    public function statusCode(): int
    {
        return $this->getStatusCode();
    }

    public function isSuccess(): bool
    {
        $status = $this->getStatusCode();
        return $status >= 200 && $status < 300;
    }

    /** First value for a header, case-insensitive, or null when absent. */
    public function header(string $name): ?string
    {
        $values = $this->getHeader($name);
        return count($values) > 0 ? $values[0] : null;
    }

    /**
     * All values for a header, preserving multiple lines such as Set-Cookie.
     *
     * @return string[]
     */
    public function headerLines(string $name): array
    {
        return array_values($this->getHeader($name));
    }

    /** Decoded JSON body (associative arrays by default). */
    public function json(bool $associative = true, int $depth = 512): mixed
    {
        $text = (string) $this->getBody();
        return json_decode($text, $associative, $depth, JSON_THROW_ON_ERROR);
    }

    public function bodyText(): string
    {
        return (string) $this->getBody();
    }

    public function requestId(): string
    {
        return $this->proxyRequestId;
    }

    public function gatewayVersion(): ?string
    {
        return $this->proxyGatewayVersion;
    }

    public function nodeId(): ?string
    {
        return $this->proxyNodeId;
    }

    public function elapsedMs(): float
    {
        return $this->proxyElapsedMs;
    }

    public function attempts(): int
    {
        return $this->proxyAttempts;
    }

    /**
     * @param array<string, string[]> $headers lowercase header name => values
     */
    public static function fromTransport(
        TransportResponse $response,
        string $requestId,
        ?string $gatewayVersion,
        ?string $nodeId,
        float $elapsedMs,
        int $attempts
    ): self {
        $headers = [];
        foreach ($response->headers as $name => $values) {
            $list = [];
            foreach ($values as $value) {
                $list[] = (string) $value;
            }
            if (count($list) === 0) {
                continue;
            }
            $headers[(string) $name] = count($list) === 1 ? $list[0] : $list;
        }

        return new self(
            $response->statusCode,
            $headers,
            $response->body,
            $requestId,
            $gatewayVersion,
            $nodeId,
            $elapsedMs,
            $attempts
        );
    }
}
