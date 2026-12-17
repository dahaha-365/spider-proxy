<?php

declare(strict_types=1);

namespace SpiderProxy\Tests\Client;

use GuzzleHttp\Client as GuzzleClient;
use GuzzleHttp\Exception\ConnectException;
use GuzzleHttp\Handler\MockHandler;
use GuzzleHttp\HandlerStack;
use GuzzleHttp\Middleware;
use GuzzleHttp\Promise\PromiseInterface;
use GuzzleHttp\Promise\Utils;
use GuzzleHttp\Psr7\Request as GuzzleRequest;
use GuzzleHttp\Psr7\Response as GuzzleResponse;
use PHPUnit\Framework\TestCase;
use SpiderProxy\AsyncClient;
use SpiderProxy\Auth\Hmac;
use SpiderProxy\Exception\AuthenticationError;
use SpiderProxy\Exception\GatewayError;
use SpiderProxy\Exception\InvalidRequestError;
use SpiderProxy\Exception\NoHealthyNodesError;
use SpiderProxy\Models\ProxyResponse;
use SpiderProxy\Tests\Support\FakeClock;
use SpiderProxy\Tests\Support\FakeTransport;
use SpiderProxy\Tests\Support\RecordingSleeper;
use SpiderProxy\Tests\Support\SequenceRng;
use SpiderProxy\Transport\GuzzleTransport;
use SpiderProxy\Transport\TransportException;
use SpiderProxy\Transport\TransportResponse;

final class AsyncClientTest extends TestCase
{
    private FakeClock $clock;
    private RecordingSleeper $sleeper;
    private FakeTransport $transport;
    private string $nonce = '0123456789abcdef0123456789abcdef';

    protected function setUp(): void
    {
        $this->clock = new FakeClock(1700000000000);
        $this->sleeper = new RecordingSleeper($this->clock);
        $this->transport = new FakeTransport();
    }

    public function testAsyncClientRunsPromisesAndReturnsProxyResponses(): void
    {
        $this->transport->push($this->targetResponse(200, 'one', ['x-sp-request-id' => ['req-1']]));
        $this->transport->push($this->targetResponse(200, 'two', ['x-sp-request-id' => ['req-2']]));
        $async = $this->makeAsyncClient(['client' => ['timeoutMs' => 25000, 'maxRetries' => 2, 'strategy' => 'round_robin']]);

        $first = $async->getAsync('https://one.test/a');
        $second = $async->getAsync('https://two.test/b');
        $this->assertInstanceOf(PromiseInterface::class, $first);
        $this->assertInstanceOf(PromiseInterface::class, $second);

        $responses = Utils::all([$first, $second])->wait();
        $this->assertCount(2, $responses);
        $this->assertInstanceOf(ProxyResponse::class, $responses[0]);
        $this->assertInstanceOf(ProxyResponse::class, $responses[1]);
        $this->assertSame('node-a', $responses[0]->nodeId());
        $this->assertSame('node-b', $responses[1]->nodeId());
        $this->assertSame('req-1', $responses[0]->requestId());
        $this->assertSame('req-2', $responses[1]->requestId());
        $this->assertSame('one', (string) $responses[0]->getBody());
        $this->assertSame('two', (string) $responses[1]->getBody());
        $this->assertSame(2, $this->transport->requestCount());
    }

    public function testAsyncClientRejectsWithGatewayError(): void
    {
        $this->transport->push($this->gatewayError('AUTH_FAILED', 401, 'bad signature', false));
        $async = $this->makeAsyncClient();

        $reason = null;
        $async->getAsync('https://target.example.com/')
            ->then(
                static function (): void {
                },
                static function (mixed $error) use (&$reason): void {
                    $reason = $error;
                }
            )
            ->wait();

        $this->assertInstanceOf(AuthenticationError::class, $reason);
        $this->assertSame('AUTH_FAILED', $reason->errorCode());
        $this->assertSame(401, $reason->httpStatus());
        $this->assertSame(1, $this->transport->requestCount());
    }

    public function testAsyncClientRejectsInvalidRequestWithoutTransportCall(): void
    {
        $async = $this->makeAsyncClient();
        $reason = null;
        $async->requestAsync('TRACE', 'https://target.example.com/')
            ->then(
                static function (): void {
                },
                static function (mixed $error) use (&$reason): void {
                    $reason = $error;
                }
            )
            ->wait();

        $this->assertInstanceOf(InvalidRequestError::class, $reason);
        $this->assertSame('UNSUPPORTED_METHOD', $reason->errorCode());
        $this->assertSame(0, $this->transport->requestCount());
    }

    public function testAsyncClientRejectsNoHealthyNodes(): void
    {
        $async = $this->makeAsyncClient([
            'nodes' => [['id' => 'node-a', 'endpoint' => 'https://a.example.test', 'enabled' => false]],
        ]);
        $reason = null;
        $async->getAsync('https://target.example.com/')
            ->then(
                static function (): void {
                },
                static function (mixed $error) use (&$reason): void {
                    $reason = $error;
                }
            )
            ->wait();

        $this->assertInstanceOf(NoHealthyNodesError::class, $reason);
        $this->assertSame(0, $this->transport->requestCount());
    }

    public function testAsyncClientDelegatesSyncMethodsAndHealth(): void
    {
        $this->transport->push($this->targetResponse(200, 'sync-ok'));
        $async = $this->makeAsyncClient();

        $response = $async->get('https://target.example.com/');
        $this->assertSame(200, $response->getStatusCode());
        $this->assertSame('sync-ok', (string) $response->getBody());
        $this->assertSame(1, $async->health()['node-a']['requests']);
        $this->assertCount(2, $async->nodes());
        $this->assertSame(1, $async->stats()['requests']);
        $async->close();
        $this->assertTrue($async->client()->isClosed());
    }

    public function testGuzzleTransportSendsSignedRequestThroughMockHandler(): void
    {
        $history = [];
        $mock = new MockHandler([
            new GuzzleResponse(
                200,
                [
                    'Content-Type' => 'text/plain',
                    'Set-Cookie' => ['a=1; Path=/', 'b=2; Path=/'],
                    'X-SP-Request-Id' => 'req-m',
                    'X-SP-Gateway-Version' => '1.0.0',
                ],
                'mock-body'
            ),
        ]);
        $stack = HandlerStack::create($mock);
        $stack->push(Middleware::history($history));
        $guzzle = new GuzzleClient(['handler' => $stack]);

        $async = $this->makeAsyncClient([
            'transport' => new GuzzleTransport($guzzle),
        ]);
        $response = $async->getAsync('https://target.example.com/mock?q=1')->wait();

        $this->assertInstanceOf(ProxyResponse::class, $response);
        $this->assertSame(200, $response->getStatusCode());
        $this->assertSame('mock-body', (string) $response->getBody());
        $this->assertSame(['a=1; Path=/', 'b=2; Path=/'], $response->getHeader('set-cookie'));
        $this->assertSame('req-m', $response->requestId());
        $this->assertSame('1.0.0', $response->gatewayVersion());
        $this->assertSame('node-a', $response->nodeId());

        $this->assertCount(1, $history);
        $entry = $history[0];
        /** @var GuzzleRequest $sentRequest */
        $sentRequest = $entry['request'];
        $this->assertSame('POST', $sentRequest->getMethod());
        $this->assertSame('https://a.example.test/v1/proxy', (string) $sentRequest->getUri());
        $this->assertSame('1', $sentRequest->getHeaderLine('X-SP-Version'));
        $this->assertSame('test-key', $sentRequest->getHeaderLine('X-SP-Key-Id'));
        $this->assertSame('application/json', $sentRequest->getHeaderLine('Content-Type'));
        $this->assertSame(25.0, $entry['options']['timeout']);

        $sentBody = (string) $sentRequest->getBody();
        $timestamp = $sentRequest->getHeaderLine('X-SP-Timestamp');
        $nonce = $sentRequest->getHeaderLine('X-SP-Nonce');
        $this->assertSame('1700000000', $timestamp);
        $this->assertSame($this->nonce, $nonce);
        $canonical = Hmac::canonicalRequest('POST', '/v1/proxy', $timestamp, $nonce, hash('sha256', $sentBody));
        $this->assertSame(Hmac::signature('test-secret', $canonical), $sentRequest->getHeaderLine('X-SP-Signature'));

        $wire = json_decode($sentBody, true, 512, JSON_THROW_ON_ERROR);
        $this->assertSame('https://target.example.com/mock?q=1', $wire['url']);
        $this->assertSame('GET', $wire['method']);
        $this->assertSame(24000, $wire['options']['timeoutMs']);
    }

    public function testGuzzleTransportMapsGatewayErrorEnvelope(): void
    {
        $mock = new MockHandler([
            new GuzzleResponse(
                401,
                [
                    'Content-Type' => 'application/json',
                    'X-SP-Error-Code' => 'AUTH_FAILED',
                    'X-SP-Request-Id' => 'req-g',
                    'X-SP-Gateway-Version' => '1.0.0',
                ],
                (string) json_encode([
                    'error' => [
                        'code' => 'AUTH_FAILED',
                        'message' => 'Signature verification failed',
                        'requestId' => 'req-g',
                        'retryable' => false,
                    ],
                ])
            ),
        ]);
        $guzzle = new GuzzleClient(['handler' => HandlerStack::create($mock)]);
        $async = $this->makeAsyncClient(['transport' => new GuzzleTransport($guzzle)]);

        $reason = null;
        $async->getAsync('https://target.example.com/')
            ->then(
                static function (): void {
                },
                static function (mixed $error) use (&$reason): void {
                    $reason = $error;
                }
            )
            ->wait();

        $this->assertInstanceOf(AuthenticationError::class, $reason);
        $this->assertSame('AUTH_FAILED', $reason->errorCode());
        $this->assertSame(401, $reason->httpStatus());
        $this->assertSame('req-g', $reason->requestId());
        $this->assertSame('Signature verification failed', $reason->getMessage());
        $this->assertSame('1.0.0', $reason->gatewayVersion());
    }

    public function testGuzzleTransportMapsConnectExceptionToRetryableGatewayError(): void
    {
        $mock = new MockHandler([
            new ConnectException('Connection refused', new GuzzleRequest('POST', 'https://a.example.test/v1/proxy')),
        ]);
        $guzzle = new GuzzleClient(['handler' => HandlerStack::create($mock)]);
        $transport = new GuzzleTransport($guzzle);

        // Transport-level check: the Guzzle exception becomes a TransportException.
        $reason = null;
        $transport->sendAsync('POST', 'https://a.example.test/v1/proxy', ['X-SP-Version' => '1'], '{}', 1.0)
            ->then(
                static function (): void {
                },
                static function (mixed $error) use (&$reason): void {
                    $reason = $error;
                }
            )
            ->wait();
        $this->assertInstanceOf(TransportException::class, $reason);
        $this->assertFalse($reason->isTimeout());

        // Client-level mapping without retry (maxRetries 0).
        $mock2 = new MockHandler([
            new ConnectException('Connection refused', new GuzzleRequest('POST', 'https://a.example.test/v1/proxy')),
        ]);
        $guzzle2 = new GuzzleClient(['handler' => HandlerStack::create($mock2)]);
        $async = $this->makeAsyncClient([
            'client' => ['timeoutMs' => 25000, 'maxRetries' => 0, 'strategy' => 'auto'],
            'transport' => new GuzzleTransport($guzzle2),
        ]);
        $error = null;
        $async->getAsync('https://target.example.com/')
            ->then(
                static function (): void {
                },
                static function (mixed $reason) use (&$error): void {
                    $error = $reason;
                }
            )
            ->wait();

        $this->assertInstanceOf(GatewayError::class, $error);
        $this->assertSame('GATEWAY_UNREACHABLE', $error->errorCode());
        $this->assertSame(502, $error->httpStatus());
        $this->assertTrue($error->retryable());
        $this->assertSame('Connection refused', $error->getMessage());
        $this->assertSame(1, $async->health()['node-a']['failures']);
    }

    public function testGuzzleTransportSyncSendReturnsRawTransportResponse(): void
    {
        $mock = new MockHandler([
            new GuzzleResponse(200, ['X-SP-Request-Id' => 'req-s', 'Set-Cookie' => ['a=1', 'b=2']], 'sync-body'),
        ]);
        $guzzle = new GuzzleClient(['handler' => HandlerStack::create($mock)]);
        $transport = new GuzzleTransport($guzzle);

        $response = $transport->send('POST', 'https://a.example.test/v1/proxy', ['X-SP-Version' => '1'], '{}', 2.0);
        $this->assertInstanceOf(TransportResponse::class, $response);
        $this->assertSame(200, $response->statusCode);
        $this->assertSame('sync-body', $response->body);
        $this->assertSame('req-s', $response->header('x-sp-request-id'));
        $this->assertSame(['a=1', 'b=2'], $response->headerValues('set-cookie'));
        $this->assertTrue($response->hasHeader('X-SP-Request-Id'));
    }

    /**
     * @param array<string, mixed> $overrides
     */
    private function makeAsyncClient(array $overrides = []): AsyncClient
    {
        $base = [
            'version' => 1,
            'auth' => ['keyId' => 'test-key'],
            'secret' => 'test-secret',
            'client' => ['timeoutMs' => 25000, 'maxRetries' => 2, 'strategy' => 'auto'],
            'retry' => ['jitter' => false],
            'nodes' => [
                ['id' => 'node-a', 'region' => 'us-east-1', 'endpoint' => 'https://a.example.test'],
                ['id' => 'node-b', 'region' => 'us-west-2', 'endpoint' => 'https://b.example.test'],
            ],
            'transport' => $this->transport,
            'clock' => $this->clock,
            'sleeper' => $this->sleeper,
            'rng' => new SequenceRng([0.0]),
            'nonceGenerator' => fn (): string => $this->nonce,
        ];
        return AsyncClient::create(array_merge($base, $overrides));
    }

    /**
     * @param array<string, mixed> $headers
     *
     * @return array<string, mixed>
     */
    private function targetResponse(int $status = 200, string $body = 'ok', array $headers = []): array
    {
        $merged = [
            'content-type' => ['text/plain'],
            'x-sp-request-id' => ['req-1'],
            'x-sp-gateway-version' => ['1.0.0'],
        ];
        foreach ($headers as $name => $value) {
            $merged[strtolower((string) $name)] = $value;
        }
        return ['status' => $status, 'headers' => $merged, 'body' => $body];
    }

    private function gatewayError(
        string $code,
        int $status,
        string $message,
        bool $retryable,
        string $requestId = 'req-err'
    ): array {
        return [
            'status' => $status,
            'headers' => [
                'content-type' => ['application/json'],
                'x-sp-error-code' => [$code],
                'x-sp-request-id' => [$requestId],
                'x-sp-gateway-version' => ['1.0.0'],
            ],
            'body' => (string) json_encode([
                'error' => [
                    'code' => $code,
                    'message' => $message,
                    'requestId' => $requestId,
                    'retryable' => $retryable,
                ],
            ]),
        ];
    }
}
