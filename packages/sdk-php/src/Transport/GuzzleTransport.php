<?php

declare(strict_types=1);

namespace SpiderProxy\Transport;

use GuzzleHttp\Client;
use GuzzleHttp\ClientInterface;
use GuzzleHttp\Exception\GuzzleException;
use GuzzleHttp\Promise\Create;
use GuzzleHttp\Promise\PromiseInterface;
use Psr\Http\Message\ResponseInterface;

/**
 * Guzzle-based transport. http_errors is disabled so gateway HTTP status codes
 * (including error envelopes) are returned to the client for protocol-aware
 * handling instead of being turned into exceptions.
 */
final class GuzzleTransport implements TransportInterface
{
    private ClientInterface $http;

    /**
     * @param array<string, mixed> $config extra Guzzle client options
     */
    public function __construct(?ClientInterface $http = null, array $config = [])
    {
        if ($http !== null) {
            $this->http = $http;
            return;
        }
        $defaults = [
            'http_errors' => false,
            'allow_redirects' => false,
            'headers' => [
                'Accept' => 'application/json',
                'User-Agent' => 'spider-proxy-php/1.0',
            ],
        ];
        $this->http = new Client(array_merge($defaults, $config));
    }

    public function send(
        string $method,
        string $url,
        array $headers,
        string $body,
        float $timeoutSeconds
    ): TransportResponse {
        try {
            $response = $this->http->request(
                $method,
                $url,
                $this->requestOptions($headers, $body, $timeoutSeconds)
            );
        } catch (GuzzleException $error) {
            throw TransportException::fromThrowable($error);
        } catch (\Throwable $error) {
            throw TransportException::fromThrowable($error);
        }

        return $this->toTransportResponse($response);
    }

    public function sendAsync(
        string $method,
        string $url,
        array $headers,
        string $body,
        float $timeoutSeconds
    ): PromiseInterface {
        try {
            $promise = $this->http->requestAsync(
                $method,
                $url,
                $this->requestOptions($headers, $body, $timeoutSeconds)
            );
        } catch (\Throwable $error) {
            return Create::rejectionFor(TransportException::fromThrowable($error));
        }

        return $promise->then(
            function (ResponseInterface $response): TransportResponse {
                return $this->toTransportResponse($response);
            },
            static function (mixed $reason): never {
                if ($reason instanceof TransportException) {
                    throw $reason;
                }
                if ($reason instanceof \Throwable) {
                    throw TransportException::fromThrowable($reason);
                }
                throw new TransportException('Gateway transport error');
            }
        );
    }

    /**
     * @param array<string, string> $headers
     *
     * @return array<string, mixed>
     */
    private function requestOptions(array $headers, string $body, float $timeoutSeconds): array
    {
        $timeout = max(0.001, $timeoutSeconds);
        return [
            'headers' => $headers,
            'body' => $body,
            'http_errors' => false,
            'allow_redirects' => false,
            'timeout' => $timeout,
            'connect_timeout' => $timeout,
        ];
    }

    private function toTransportResponse(ResponseInterface $response): TransportResponse
    {
        $headers = [];
        foreach ($response->getHeaders() as $name => $values) {
            $headers[strtolower((string) $name)] = array_values(array_map('strval', $values));
        }

        $stream = $response->getBody();
        if ($stream->isSeekable()) {
            $stream->rewind();
        }
        $body = $stream->getContents();
        if ($body === false) {
            $body = '';
        }

        return new TransportResponse($response->getStatusCode(), $headers, $body);
    }
}
