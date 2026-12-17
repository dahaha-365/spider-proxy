<?php

declare(strict_types=1);

namespace SpiderProxy\Tests\Support;

use GuzzleHttp\Promise\Create;
use GuzzleHttp\Promise\PromiseInterface;
use SpiderProxy\Transport\TransportException;
use SpiderProxy\Transport\TransportInterface;
use SpiderProxy\Transport\TransportResponse;

/**
 * Scripted in-memory transport. Queue items are arrays:
 *   ['status' => 200, 'headers' => [...], 'body' => '...']
 * or a TransportException instance.
 */
final class FakeTransport implements TransportInterface
{
    /** @var array<int, array<string, mixed>> */
    public array $requests = [];

    /** @var array<int, array<string, mixed>|TransportException> */
    private array $queue;

    /**
     * @param array<int, array<string, mixed>|TransportException> $queue
     */
    public function __construct(array $queue = [])
    {
        $this->queue = array_values($queue);
    }

    public function push(array|TransportException $item): void
    {
        $this->queue[] = $item;
    }

    public function requestCount(): int
    {
        return count($this->requests);
    }

    public function send(
        string $method,
        string $url,
        array $headers,
        string $body,
        float $timeoutSeconds
    ): TransportResponse {
        $this->requests[] = [
            'method' => $method,
            'url' => $url,
            'headers' => $headers,
            'body' => $body,
            'timeoutSeconds' => $timeoutSeconds,
        ];

        if (count($this->queue) === 0) {
            throw new TransportException('FakeTransport queue is empty');
        }
        $next = array_shift($this->queue);
        if ($next instanceof TransportException) {
            throw $next;
        }

        $status = (int) ($next['status'] ?? 200);
        $bodyText = (string) ($next['body'] ?? '');
        $headersRaw = isset($next['headers']) && is_array($next['headers']) ? $next['headers'] : [];
        $normalized = [];
        foreach ($headersRaw as $name => $value) {
            $key = strtolower((string) $name);
            if (is_array($value)) {
                $list = [];
                foreach ($value as $item) {
                    $list[] = (string) $item;
                }
                $normalized[$key] = $list;
            } else {
                $normalized[$key] = [(string) $value];
            }
        }

        return new TransportResponse($status, $normalized, $bodyText);
    }

    public function sendAsync(
        string $method,
        string $url,
        array $headers,
        string $body,
        float $timeoutSeconds
    ): PromiseInterface {
        try {
            return Create::promiseFor($this->send($method, $url, $headers, $body, $timeoutSeconds));
        } catch (\Throwable $error) {
            return Create::rejectionFor($error);
        }
    }
}
