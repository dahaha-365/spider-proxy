<?php

declare(strict_types=1);

namespace SpiderProxy;

use GuzzleHttp\Promise\PromiseInterface;
use Psr\Http\Message\ResponseInterface;
use SpiderProxy\Contract\SpiderProxyInterface;

/**
 * Promise-oriented facade over Client. Async methods return Guzzle promises
 * resolving to ProxyResponse; synchronous methods delegate to Client.
 */
final class AsyncClient implements SpiderProxyInterface
{
    private Client $client;

    public function __construct(Client $client)
    {
        $this->client = $client;
    }

    /**
     * @param array<string, mixed> $options
     */
    public static function create(array $options = []): self
    {
        return new self(Client::create($options));
    }

    /**
     * @param array<string, mixed> $options
     */
    public static function fromFile(string $path, array $options = []): self
    {
        return new self(Client::fromFile($path, $options));
    }

    public function client(): Client
    {
        return $this->client;
    }

    /**
     * @param array<string, mixed> $options
     */
    public function requestAsync(string $method, string $url, array $options = []): PromiseInterface
    {
        return $this->client->requestAsync($method, $url, $options);
    }

    /**
     * @param array<string, mixed> $options
     */
    public function getAsync(string $url, array $options = []): PromiseInterface
    {
        return $this->client->requestAsync('GET', $url, $options);
    }

    /**
     * @param array<string, mixed> $options
     */
    public function postAsync(string $url, array $options = []): PromiseInterface
    {
        return $this->client->requestAsync('POST', $url, $options);
    }

    public function get(string $url, array $options = []): ResponseInterface
    {
        return $this->client->get($url, $options);
    }

    public function post(string $url, array $options = []): ResponseInterface
    {
        return $this->client->post($url, $options);
    }

    public function request(string $method, string $url, array $options = []): ResponseInterface
    {
        return $this->client->request($method, $url, $options);
    }

    public function nodes(): array
    {
        return $this->client->nodes();
    }

    public function health(): array
    {
        return $this->client->health();
    }

    public function stats(): array
    {
        return $this->client->stats();
    }

    public function close(): void
    {
        $this->client->close();
    }
}
