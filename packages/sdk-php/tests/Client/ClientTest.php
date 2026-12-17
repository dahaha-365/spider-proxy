<?php

declare(strict_types=1);

namespace SpiderProxy\Tests\Client;

use PHPUnit\Framework\TestCase;
use Psr\Http\Message\ResponseInterface;
use SpiderProxy\Auth\Hmac;
use SpiderProxy\Client as SpiderProxyClient;
use SpiderProxy\Exception\AuthenticationError;
use SpiderProxy\Exception\ConfigError;
use SpiderProxy\Exception\GatewayError;
use SpiderProxy\Exception\InvalidRequestError;
use SpiderProxy\Exception\NoHealthyNodesError;
use SpiderProxy\Exception\SecurityError;
use SpiderProxy\Exception\UpstreamError;
use SpiderProxy\Models\ProxyResponse;
use SpiderProxy\Scheduler\Scheduler;
use SpiderProxy\Tests\Support\FakeClock;
use SpiderProxy\Tests\Support\FakeTransport;
use SpiderProxy\Tests\Support\RecordingSleeper;
use SpiderProxy\Tests\Support\SequenceRng;
use SpiderProxy\Transport\TransportException;

final class ClientTest extends TestCase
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

    public function testGetSendsSignedRequestAndReturnsTargetResponse(): void
    {
        $client = $this->makeClient([], [
            $this->targetResponse(200, 'hello', [
                'set-cookie' => ['a=1; Path=/', 'b=2; Path=/'],
                'x-sp-request-id' => ['req-42'],
                'x-sp-gateway-version' => ['1.2.3'],
            ]),
        ]);

        $response = $client->get('https://target.example.com/page?x=1');

        $this->assertInstanceOf(ResponseInterface::class, $response);
        $this->assertInstanceOf(ProxyResponse::class, $response);
        $this->assertSame(200, $response->getStatusCode());
        $this->assertSame('hello', (string) $response->getBody());
        $this->assertSame(['a=1; Path=/', 'b=2; Path=/'], $response->getHeader('set-cookie'));
        $this->assertSame('req-42', $response->requestId());
        $this->assertSame('1.2.3', $response->gatewayVersion());
        $this->assertSame('node-a', $response->nodeId());
        $this->assertSame(1, $response->attempts());
        $this->assertSame(0.0, $response->elapsedMs());

        $this->assertSame(1, $this->transport->requestCount());
        $sent = $this->transport->requests[0];
        $this->assertSame('POST', $sent['method']);
        $this->assertSame('https://a.example.test/v1/proxy', $sent['url']);
        $this->assertSame(25.0, $sent['timeoutSeconds']);

        $headers = $sent['headers'];
        $this->assertSame('1', $headers['X-SP-Version']);
        $this->assertSame('test-key', $headers['X-SP-Key-Id']);
        $this->assertSame('1700000000', $headers['X-SP-Timestamp']);
        $this->assertSame($this->nonce, $headers['X-SP-Nonce']);
        $this->assertSame('application/json', $headers['Content-Type']);
        $this->assertSame(hash('sha256', $sent['body']), $headers['X-SP-Content-SHA256']);
        $canonical = Hmac::canonicalRequest(
            'POST',
            '/v1/proxy',
            '1700000000',
            $this->nonce,
            $headers['X-SP-Content-SHA256']
        );
        $this->assertSame(Hmac::signature('test-secret', $canonical), $headers['X-SP-Signature']);
        $this->assertTrue(Hmac::verify('test-secret', $canonical, $headers['X-SP-Signature']));

        $wire = $this->decodeWire($sent['body']);
        $this->assertSame(['url', 'method', 'headers', 'body', 'options'], array_keys($wire));
        $this->assertSame('https://target.example.com/page?x=1', $wire['url']);
        $this->assertSame('GET', $wire['method']);
        $this->assertSame([], $wire['headers']);
        $this->assertNull($wire['body']);
        $this->assertSame([
            'timeoutMs' => 24000,
            'followRedirects' => true,
            'maxRedirects' => 5,
            'maxResponseBytes' => 4194304,
        ], $wire['options']);

        $health = $client->health();
        $this->assertSame(1, $health['node-a']['requests']);
        $this->assertSame(1, $health['node-a']['successes']);
        $this->assertSame(0, $health['node-a']['failures']);
        $this->assertSame('healthy', $health['node-a']['state']);
        $this->assertSame(0.0, $health['node-a']['latencyEwmaMs']);

        $stats = $client->stats();
        $this->assertSame(1, $stats['requests']);
        $this->assertSame(1, $stats['attempts']);
        $this->assertSame(0, $stats['retries']);
        $this->assertSame(0, $stats['gatewayErrors']);
        $this->assertSame(1, $stats['targetResponses']);
    }

    public function testPostSerializesBodyAsBase64AndJson(): void
    {
        $client = $this->makeClient([], [
            $this->targetResponse(201, 'created'),
            $this->targetResponse(200, '{}'),
        ]);
        $raw = "\x00\x01\xffbin";

        $response = $client->post('https://target.example.com/items', [
            'headers' => ['Content-Type' => 'application/octet-stream', 'X-Custom' => 'v'],
            'body' => $raw,
        ]);
        $this->assertSame(201, $response->getStatusCode());

        $wire = $this->decodeWire($this->transport->requests[0]['body']);
        $this->assertSame('POST', $wire['method']);
        $this->assertSame(['content-type' => 'application/octet-stream', 'x-custom' => 'v'], $wire['headers']);
        $this->assertSame(['encoding' => 'base64', 'data' => base64_encode($raw)], $wire['body']);

        $client->post('https://target.example.com/json', ['json' => ['a' => 1, 'b' => 'x']]);
        $wireJson = $this->decodeWire($this->transport->requests[1]['body']);
        $this->assertSame('application/json', $wireJson['headers']['content-type']);
        $this->assertSame(base64_encode('{"a":1,"b":"x"}'), $wireJson['body']['data']);
    }

    public function testJsonOptionEncodesUnicodeAndSlashesWithoutEscaping(): void
    {
        $client = $this->makeClient([], [$this->targetResponse()]);
        $client->post('https://target.example.com/json', ['json' => ['u' => '中/文']]);
        $wire = $this->decodeWire($this->transport->requests[0]['body']);
        $decodedRaw = base64_decode($wire['body']['data'], true);
        $this->assertSame('{"u":"中/文"}', $decodedRaw);
    }

    public function testQueryOptionAppendedToTargetUrl(): void
    {
        $client = $this->makeClient([], [$this->targetResponse()]);
        $client->get('https://target.example.com/search', ['query' => ['q' => 'a b', 'x' => '1']]);
        $wire = $this->decodeWire($this->transport->requests[0]['body']);
        $this->assertSame('https://target.example.com/search?q=a%20b&x=1', $wire['url']);
    }

    public function testEmptyHeadersEncodeAsJsonObject(): void
    {
        $client = $this->makeClient([], [$this->targetResponse()]);
        $client->get('https://target.example.com/');
        $raw = $this->transport->requests[0]['body'];
        $this->assertStringContainsString('"headers":{}', $raw);
        $this->assertStringContainsString('"body":null', $raw);
    }

    public function testOptionClampingAndTimeoutAliases(): void
    {
        $client = $this->makeClient([], [
            $this->targetResponse(),
            $this->targetResponse(),
            $this->targetResponse(),
        ]);

        $client->get('https://target.example.com/a', [
            'timeoutMs' => 5000,
            'max_redirects' => 99,
            'max_response_bytes' => 999999999,
        ]);
        $first = $this->decodeWire($this->transport->requests[0]['body']);
        $this->assertSame([
            'timeoutMs' => 5000,
            'followRedirects' => true,
            'maxRedirects' => 5,
            'maxResponseBytes' => 4194304,
        ], $first['options']);
        $this->assertSame(5.0, $this->transport->requests[0]['timeoutSeconds']);

        $client->get('https://target.example.com/b', [
            'timeoutMs' => 999999,
            'maxRedirects' => -3,
            'maxResponseBytes' => 0,
            'follow_redirects' => false,
        ]);
        $second = $this->decodeWire($this->transport->requests[1]['body']);
        $this->assertSame([
            'timeoutMs' => 24000,
            'followRedirects' => false,
            'maxRedirects' => 0,
            'maxResponseBytes' => 1,
        ], $second['options']);
        $this->assertSame(999.999, $this->transport->requests[1]['timeoutSeconds']);

        $client->get('https://target.example.com/c', ['timeout' => 2.5]);
        $third = $this->decodeWire($this->transport->requests[2]['body']);
        $this->assertSame(2500, $third['options']['timeoutMs']);
        $this->assertSame(2.5, $this->transport->requests[2]['timeoutSeconds']);
    }

    public function testGatewayErrorMapsToExceptionWithoutHealthChange(): void
    {
        $client = $this->makeClient([], [
            $this->gatewayError('AUTH_FAILED', 401, 'bad signature', false, 'req-9'),
        ]);

        $caught = null;
        try {
            $client->get('https://target.example.com/');
        } catch (AuthenticationError $error) {
            $caught = $error;
        }
        $this->assertInstanceOf(AuthenticationError::class, $caught);
        $this->assertSame('AUTH_FAILED', $caught->errorCode());
        $this->assertSame(401, $caught->httpStatus());
        $this->assertSame('req-9', $caught->requestId());
        $this->assertFalse($caught->retryable());
        $this->assertFalse($caught->canRetry());
        $this->assertSame('1.0.0', $caught->gatewayVersion());
        $this->assertSame('bad signature', $caught->getMessage());

        $this->assertSame(1, $this->transport->requestCount());
        $this->assertSame([], $this->sleeper->delays);
        $health = $client->health();
        $this->assertSame(0, $health['node-a']['requests']);
        $this->assertSame('healthy', $health['node-a']['state']);
    }

    public function testGatewayErrorWithoutJsonBodyStillMapsByHeader(): void
    {
        $client = $this->makeClient([], [[
            'status' => 403,
            'headers' => [
                'x-sp-error-code' => ['SSRF_BLOCKED'],
                'x-sp-request-id' => ['req-x'],
                'x-sp-gateway-version' => ['1.0.0'],
            ],
            'body' => 'not-json',
        ]]);

        $caught = null;
        try {
            $client->get('https://target.example.com/');
        } catch (SecurityError $error) {
            $caught = $error;
        }
        $this->assertInstanceOf(SecurityError::class, $caught);
        $this->assertSame('SSRF_BLOCKED', $caught->errorCode());
        $this->assertSame(403, $caught->httpStatus());
        $this->assertSame('req-x', $caught->requestId());
        $this->assertSame('SSRF_BLOCKED', $caught->getMessage());
    }

    public function testRetryableGatewayErrorRetriesGetOnAlternativeNodeAndSharesDeadline(): void
    {
        $client = $this->makeClient(
            ['client' => ['timeoutMs' => 10000, 'maxRetries' => 2, 'strategy' => 'auto']],
            [
                $this->gatewayError('TARGET_TIMEOUT', 504, 'timed out', true, 'req-1'),
                $this->targetResponse(200, 'ok', ['x-sp-request-id' => ['req-2']]),
            ]
        );

        $response = $client->get('https://target.example.com/x');
        $this->assertSame(200, $response->getStatusCode());
        $this->assertSame('node-b', $response->nodeId());
        $this->assertSame(2, $response->attempts());
        $this->assertSame('req-2', $response->requestId());

        $this->assertSame([200], $this->sleeper->delays);
        $this->assertSame(2, $this->transport->requestCount());
        $this->assertSame('https://a.example.test/v1/proxy', $this->transport->requests[0]['url']);
        $this->assertSame('https://b.example.test/v1/proxy', $this->transport->requests[1]['url']);
        $this->assertSame(10.0, $this->transport->requests[0]['timeoutSeconds']);
        $this->assertSame(9.8, $this->transport->requests[1]['timeoutSeconds']);

        $firstWire = $this->decodeWire($this->transport->requests[0]['body']);
        $secondWire = $this->decodeWire($this->transport->requests[1]['body']);
        $this->assertSame(10000, $firstWire['options']['timeoutMs']);
        $this->assertSame(9800, $secondWire['options']['timeoutMs']);

        $health = $client->health();
        $this->assertSame(1, $health['node-a']['requests']);
        $this->assertSame(1, $health['node-a']['failures']);
        $this->assertSame('healthy', $health['node-a']['state']);
        $this->assertSame(1, $health['node-b']['requests']);
        $this->assertSame(1, $health['node-b']['successes']);

        $stats = $client->stats();
        $this->assertSame(1, $stats['requests']);
        $this->assertSame(2, $stats['attempts']);
        $this->assertSame(1, $stats['retries']);
        $this->assertSame(1, $stats['gatewayErrors']);
        $this->assertSame(1, $stats['targetResponses']);
    }

    public function testNonIdempotentPostReturnsRetryableTargetStatusWithoutRetry(): void
    {
        $client = $this->makeClient(
            ['nodes' => [['id' => 'node-a', 'region' => 'us-east-1', 'endpoint' => 'https://a.example.test']]],
            [$this->targetResponse(503, 'busy')]
        );

        $response = $client->post('https://target.example.com/api', ['body' => 'x']);
        $this->assertInstanceOf(ProxyResponse::class, $response);
        $this->assertSame(503, $response->getStatusCode());
        $this->assertSame('busy', (string) $response->getBody());
        $this->assertSame(1, $response->attempts());
        $this->assertSame(1, $this->transport->requestCount());
        $this->assertSame([], $this->sleeper->delays);

        $health = $client->health();
        $this->assertSame(1, $health['node-a']['requests']);
        $this->assertSame(1, $health['node-a']['failures']);
        $this->assertSame('healthy', $health['node-a']['state']);
        $this->assertSame(0.0, $health['node-a']['successRate']);
    }

    public function testNonRetryableTargetStatusRecordsSuccessHealth(): void
    {
        $client = $this->makeClient(
            [
                'client' => ['timeoutMs' => 25000, 'maxRetries' => 0, 'strategy' => 'auto'],
                'nodes' => [['id' => 'node-a', 'region' => 'us-east-1', 'endpoint' => 'https://a.example.test']],
            ],
            [$this->targetResponse(503, 'busy'), $this->targetResponse(404, 'nope')]
        );

        $first = $client->get('https://target.example.com/one');
        $this->assertSame(503, $first->getStatusCode());
        $this->clock->advance(50);
        $response = $client->get('https://target.example.com/two');
        $this->assertSame(404, $response->getStatusCode());
        $this->assertSame(2, $this->transport->requestCount());
        $this->assertSame([], $this->sleeper->delays);

        $health = $client->health();
        $this->assertSame(2, $health['node-a']['requests']);
        $this->assertSame(1, $health['node-a']['successes']);
        $this->assertSame(1, $health['node-a']['failures']);
        $this->assertSame(0.5, $health['node-a']['successRate']);
        // First success sample of the node (requests is already 2): EWMA stays 0 with latency 0.
        $this->assertSame(0.0, $health['node-a']['latencyEwmaMs']);
    }

    public function testNonIdempotentPostGatewayErrorThrowsWithoutRetry(): void
    {
        $client = $this->makeClient(
            ['nodes' => [['id' => 'node-a', 'region' => 'us-east-1', 'endpoint' => 'https://a.example.test']]],
            [$this->gatewayError('TARGET_TIMEOUT', 504, 'timeout', true)]
        );

        $caught = null;
        try {
            $client->post('https://target.example.com/api', ['body' => 'x']);
        } catch (UpstreamError $error) {
            $caught = $error;
        }
        $this->assertInstanceOf(UpstreamError::class, $caught);
        $this->assertSame('TARGET_TIMEOUT', $caught->errorCode());
        $this->assertTrue($caught->retryable());
        $this->assertTrue($caught->canRetry());
        $this->assertSame(1, $this->transport->requestCount());
        $this->assertSame([], $this->sleeper->delays);
        $this->assertSame(1, $client->health()['node-a']['failures']);
    }

    public function testIdempotentPostRetriesGatewayError(): void
    {
        $client = $this->makeClient(
            ['nodes' => [['id' => 'node-a', 'region' => 'us-east-1', 'endpoint' => 'https://a.example.test']]],
            [
                $this->gatewayError('TARGET_TIMEOUT', 504, 'timeout', true),
                $this->targetResponse(200, 'ok'),
            ]
        );

        $response = $client->post('https://target.example.com/api', ['body' => 'x', 'idempotent' => true]);
        $this->assertSame(200, $response->getStatusCode());
        $this->assertSame(2, $response->attempts());
        $this->assertSame('node-a', $response->nodeId());
        $this->assertSame(2, $this->transport->requestCount());
        $this->assertSame([200], $this->sleeper->delays);
    }

    public function testTargetRetryableStatusRetriedOnGetAndReusesNodeWithoutAlternative(): void
    {
        $client = $this->makeClient(
            [
                'client' => ['timeoutMs' => 25000, 'maxRetries' => 1, 'strategy' => 'auto'],
                'nodes' => [['id' => 'node-a', 'region' => 'us-east-1', 'endpoint' => 'https://a.example.test']],
            ],
            [$this->targetResponse(503, 'first'), $this->targetResponse(503, 'second')]
        );

        $response = $client->get('https://target.example.com/');
        $this->assertSame(503, $response->getStatusCode());
        $this->assertSame('second', (string) $response->getBody());
        $this->assertSame(2, $response->attempts());
        $this->assertSame('node-a', $response->nodeId());
        $this->assertSame(2, $this->transport->requestCount());
        $this->assertSame([200], $this->sleeper->delays);

        $health = $client->health();
        $this->assertSame(2, $health['node-a']['requests']);
        $this->assertSame(2, $health['node-a']['failures']);
        $this->assertSame('healthy', $health['node-a']['state']);
    }

    public function testNoHealthyNodesThrowsWithoutTransportCall(): void
    {
        $client = $this->makeClient([
            'nodes' => [
                ['id' => 'node-a', 'endpoint' => 'https://a.example.test', 'enabled' => false],
                ['id' => 'node-b', 'endpoint' => 'https://b.example.test', 'weight' => 0],
            ],
        ]);

        $caught = null;
        try {
            $client->get('https://target.example.com/');
        } catch (NoHealthyNodesError $error) {
            $caught = $error;
        }
        $this->assertInstanceOf(NoHealthyNodesError::class, $caught);
        $this->assertSame('NO_HEALTHY_NODES', $caught->errorCode());
        $this->assertSame(0, $this->transport->requestCount());
    }

    public function testJitterBackoffUsesInjectedRng(): void
    {
        $client = $this->makeClient(
            [
                'client' => ['timeoutMs' => 10000, 'maxRetries' => 2, 'strategy' => 'round_robin'],
                'retry' => ['jitter' => true, 'backoffBaseMs' => 200, 'backoffMaxMs' => 3000],
                'rng' => new SequenceRng([0.5]),
                'nodes' => [['id' => 'node-a', 'endpoint' => 'https://a.example.test']],
            ],
            [
                $this->gatewayError('TARGET_CONNECT_FAILED', 502, 'connect', true),
                $this->targetResponse(200, 'ok'),
            ]
        );

        $response = $client->get('https://target.example.com/');
        $this->assertSame(200, $response->getStatusCode());
        $this->assertSame(2, $response->attempts());
        $this->assertSame([100], $this->sleeper->delays);
        $this->assertSame(9.9, $this->transport->requests[1]['timeoutSeconds']);
    }

    public function testSharedDeadlineStopsRetriesWhenBackoffWouldExceedDeadline(): void
    {
        $client = $this->makeClient(
            [
                'client' => ['timeoutMs' => 550, 'maxRetries' => 5, 'strategy' => 'round_robin'],
                'retry' => ['jitter' => false, 'backoffBaseMs' => 200, 'backoffMaxMs' => 3000, 'maxAttempts' => 5],
                'nodes' => [['id' => 'node-a', 'endpoint' => 'https://a.example.test']],
            ],
            [
                $this->gatewayError('TARGET_TIMEOUT', 504, 'timeout', true),
                $this->gatewayError('TARGET_TIMEOUT', 504, 'timeout', true),
                $this->gatewayError('TARGET_TIMEOUT', 504, 'timeout', true),
            ]
        );

        $caught = null;
        try {
            $client->get('https://target.example.com/');
        } catch (UpstreamError $error) {
            $caught = $error;
        }
        $this->assertInstanceOf(UpstreamError::class, $caught);
        $this->assertSame('TARGET_TIMEOUT', $caught->errorCode());
        $this->assertSame(2, $this->transport->requestCount());
        $this->assertSame([200], $this->sleeper->delays);
        $this->assertSame(0.55, $this->transport->requests[0]['timeoutSeconds']);
        $this->assertSame(0.35, $this->transport->requests[1]['timeoutSeconds']);

        $firstWire = $this->decodeWire($this->transport->requests[0]['body']);
        $secondWire = $this->decodeWire($this->transport->requests[1]['body']);
        $this->assertSame(1000, $firstWire['options']['timeoutMs']);
        $this->assertSame(1000, $secondWire['options']['timeoutMs']);
        $this->assertSame(2, $client->health()['node-a']['failures']);
    }

    public function testTransportFailuresMapToGatewayErrorsAndNeverBypassProxy(): void
    {
        $client = $this->makeClient(
            [
                'client' => ['timeoutMs' => 25000, 'maxRetries' => 0, 'strategy' => 'auto'],
                'nodes' => [['id' => 'node-a', 'endpoint' => 'https://a.example.test']],
            ],
            [
                new TransportException('Connection refused', false),
                new TransportException('Operation timed out', true),
            ]
        );

        $first = null;
        try {
            $client->get('https://target.example.com/x');
        } catch (GatewayError $error) {
            $first = $error;
        }
        $this->assertInstanceOf(GatewayError::class, $first);
        $this->assertSame('GATEWAY_UNREACHABLE', $first->errorCode());
        $this->assertSame(502, $first->httpStatus());
        $this->assertTrue($first->retryable());
        $this->assertTrue($first->canRetry());

        $second = null;
        try {
            $client->get('https://target.example.com/x');
        } catch (GatewayError $error) {
            $second = $error;
        }
        $this->assertInstanceOf(GatewayError::class, $second);
        $this->assertSame('GATEWAY_TIMEOUT', $second->errorCode());
        $this->assertSame(504, $second->httpStatus());
        $this->assertTrue($second->retryable());

        $this->assertSame(2, $this->transport->requestCount());
        foreach ($this->transport->requests as $sent) {
            $this->assertSame('https://a.example.test/v1/proxy', $sent['url']);
        }
        $this->assertSame(2, $client->health()['node-a']['failures']);
    }

    public function testHealthStateMachineThroughClient(): void
    {
        $client = $this->makeClient(
            [
                'client' => ['timeoutMs' => 25000, 'maxRetries' => 0, 'strategy' => 'auto'],
                'nodes' => [['id' => 'node-a', 'endpoint' => 'https://a.example.test']],
            ],
            [
                $this->gatewayError('TARGET_TIMEOUT', 504, 'timeout', true),
                $this->gatewayError('TARGET_TIMEOUT', 504, 'timeout', true),
                $this->gatewayError('TARGET_TIMEOUT', 504, 'timeout', true),
            ]
        );

        for ($i = 0; $i < 3; $i++) {
            try {
                $client->get('https://target.example.com/');
            } catch (UpstreamError $error) {
                // expected
            }
        }
        $health = $client->health();
        $this->assertSame(3, $health['node-a']['requests']);
        $this->assertSame(3, $health['node-a']['consecutiveFailures']);
        $this->assertSame('open', $health['node-a']['state']);
        $this->assertSame($this->clock->now() + 30000, $health['node-a']['cooldownUntil']);
        $this->assertSame(3, $this->transport->requestCount());

        $caught = null;
        try {
            $client->get('https://target.example.com/');
        } catch (NoHealthyNodesError $error) {
            $caught = $error;
        }
        $this->assertInstanceOf(NoHealthyNodesError::class, $caught);
        $this->assertSame(3, $this->transport->requestCount());

        $this->clock->advance(30000);
        $this->transport->push($this->targetResponse(200, 'recovered'));
        $response = $client->get('https://target.example.com/');
        $this->assertSame(200, $response->getStatusCode());
        $this->assertSame(4, $this->transport->requestCount());

        $health = $client->health();
        $this->assertSame('healthy', $health['node-a']['state']);
        $this->assertSame(4, $health['node-a']['requests']);
        $this->assertSame(1, $health['node-a']['successes']);
        $this->assertSame(3, $health['node-a']['failures']);
        $this->assertSame(0, $health['node-a']['consecutiveFailures']);
        $this->assertArrayNotHasKey('cooldownUntil', $health['node-a']);
    }

    public function testPolicySettingsAffinityRegionAndRequestOverrides(): void
    {
        $options = [
            'client' => ['timeoutMs' => 25000, 'maxRetries' => 2, 'strategy' => 'auto'],
            'nodes' => [
                ['id' => 'node-a', 'region' => 'us-east-1', 'endpoint' => 'https://a.example.test'],
                ['id' => 'node-b', 'region' => 'us-west-2', 'endpoint' => 'https://b.example.test'],
                ['id' => 'node-c', 'region' => 'eu-central-1', 'endpoint' => 'https://c.example.test'],
            ],
            'policies' => [
                [
                    'domain' => 'example.com',
                    'match' => 'suffix',
                    'strategy' => 'round_robin',
                    'timeoutMs' => 8000,
                    'maxRetries' => 0,
                    'affinity' => true,
                    'preferredRegions' => ['us-east-1'],
                ],
                [
                    'domain' => 'api.example.org',
                    'match' => 'exact',
                    'strategy' => 'round_robin',
                    'affinity' => true,
                ],
                [
                    'domain' => 'override.example.org',
                    'match' => 'exact',
                    'timeoutMs' => 9000,
                    'maxRetries' => 1,
                ],
            ],
        ];

        // Policy timeout/maxRetries/preferredRegions: no retry despite client maxRetries 2.
        $client = $this->makeClient($options, [
            $this->gatewayError('TARGET_TIMEOUT', 504, 'timeout', true),
        ]);
        $caught = null;
        try {
            $client->get('https://www.example.com/page');
        } catch (UpstreamError $error) {
            $caught = $error;
        }
        $this->assertInstanceOf(UpstreamError::class, $caught);
        $this->assertSame(1, $this->transport->requestCount());
        $this->assertSame('https://a.example.test/v1/proxy', $this->transport->requests[0]['url']);
        $this->assertSame(8.0, $this->transport->requests[0]['timeoutSeconds']);
        $wire = $this->decodeWire($this->transport->requests[0]['body']);
        $this->assertSame(8000, $wire['options']['timeoutMs']);
        $this->assertSame([], $this->sleeper->delays);

        // Region option on an unmatched host.
        $this->transport->push($this->targetResponse(200, 'ok'));
        $regionResponse = $client->get('https://other.test/x', ['region' => 'us-west-2']);
        $this->assertSame('node-b', $regionResponse->nodeId());
        $regionWire = $this->decodeWire($this->transport->requests[1]['body']);
        $this->assertSame(24000, $regionWire['options']['timeoutMs']);

        // Affinity on an exact policy (bucket computed independently here).
        $this->transport->push($this->targetResponse(200, 'ok'));
        $affinityResponse = $client->get('https://api.example.org/v1', ['session_key' => 'sess-1']);
        $bucket = Scheduler::affinityBucket('sess-1', 'api.example.org', 1, 3)['bucket'];
        $expectedNode = ['node-a', 'node-b', 'node-c'][$bucket];
        $this->assertSame($expectedNode, $affinityResponse->nodeId());
        $this->assertSame('https://' . str_replace('node-', '', $expectedNode) . '.example.test/v1/proxy', $this->transport->requests[2]['url']);
        $affinityWire = $this->decodeWire($this->transport->requests[2]['body']);
        $this->assertSame(24000, $affinityWire['options']['timeoutMs']);

        // Request overrides beat policy: timeoutMs 3000 and maxRetries 1.
        $this->transport->push($this->gatewayError('TARGET_TIMEOUT', 504, 'timeout', true));
        $this->transport->push($this->targetResponse(200, 'ok'));
        $overrideResponse = $client->get('https://override.example.org/x', [
            'timeoutMs' => 3000,
            'max_retries' => 1,
        ]);
        $this->assertSame(200, $overrideResponse->getStatusCode());
        $this->assertSame(2, $overrideResponse->attempts());
        $this->assertSame('node-b', $overrideResponse->nodeId());
        $this->assertSame([200], $this->sleeper->delays);
        $firstAttempt = $this->decodeWire($this->transport->requests[3]['body']);
        $secondAttempt = $this->decodeWire($this->transport->requests[4]['body']);
        $this->assertSame(3000, $firstAttempt['options']['timeoutMs']);
        $this->assertSame(3.0, $this->transport->requests[3]['timeoutSeconds']);
        $this->assertSame(2800, $secondAttempt['options']['timeoutMs']);
        $this->assertSame(2.8, $this->transport->requests[4]['timeoutSeconds']);
    }

    public function testGatewayErrorEnvelopeRetryableDoesNotOverrideTableDecision(): void
    {
        $client = $this->makeClient(
            [
                'client' => ['timeoutMs' => 25000, 'maxRetries' => 1, 'strategy' => 'auto'],
                'nodes' => [['id' => 'node-a', 'endpoint' => 'https://a.example.test']],
            ],
            [
                $this->gatewayError('TARGET_TIMEOUT', 504, 'timeout', false),
                $this->targetResponse(200, 'ok'),
            ]
        );
        $response = $client->get('https://target.example.com/');
        $this->assertSame(200, $response->getStatusCode());
        $this->assertSame(2, $response->attempts());
    }

    public function testRoundRobinCursorAndUnknownStrategy(): void
    {
        $client = $this->makeClient([], [$this->targetResponse(), $this->targetResponse()]);
        $first = $client->get('https://target.example.com/a', ['strategy' => 'round_robin']);
        $second = $client->get('https://target.example.com/b', ['strategy' => 'round_robin']);
        $this->assertSame('node-a', $first->nodeId());
        $this->assertSame('node-b', $second->nodeId());

        $caught = null;
        try {
            $client->get('https://target.example.com/c', ['strategy' => 'fastest']);
        } catch (ConfigError $error) {
            $caught = $error;
        }
        $this->assertInstanceOf(ConfigError::class, $caught);
        $this->assertSame(2, $this->transport->requestCount());
    }

    public function testInvalidInputsThrowWithoutCallingTransport(): void
    {
        $client = $this->makeClient();

        $cases = [
            [fn () => $client->request('TRACE', 'https://target.example.com/'), 'UNSUPPORTED_METHOD'],
            [fn () => $client->get(''), 'INVALID_URL'],
            [fn () => $client->get('https://target.example.com/', ['body' => 'x']), 'INVALID_REQUEST'],
            [fn () => $client->get('https://target.example.com/', ['json' => ['a' => 1]]), 'INVALID_REQUEST'],
            [fn () => $client->post('https://target.example.com/', ['body' => 'x', 'json' => ['a' => 1]]), 'INVALID_REQUEST'],
            [fn () => $client->get('https://target.example.com/', ['timeoutMs' => 0]), 'INVALID_REQUEST'],
        ];
        foreach ($cases as $index => $case) {
            $caught = null;
            try {
                $case[0]();
            } catch (InvalidRequestError $error) {
                $caught = $error;
            }
            $this->assertInstanceOf(InvalidRequestError::class, $caught, 'case #' . $index);
            $this->assertSame($case[1], $caught->errorCode(), 'case #' . $index);
        }
        $this->assertSame(0, $this->transport->requestCount());
    }

    public function testClosePreventsFurtherRequests(): void
    {
        $client = $this->makeClient();
        $this->assertFalse($client->isClosed());
        $client->close();
        $this->assertTrue($client->isClosed());

        $caught = null;
        try {
            $client->get('https://target.example.com/');
        } catch (GatewayError $error) {
            $caught = $error;
        }
        $this->assertInstanceOf(GatewayError::class, $caught);
        $this->assertSame('CLIENT_CLOSED', $caught->errorCode());
        $this->assertSame(0, $this->transport->requestCount());
    }

    public function testNodesHealthAndStatsShapes(): void
    {
        $client = $this->makeClient([
            'nodes' => [
                ['id' => 'node-b', 'region' => 'us-west-2', 'endpoint' => 'https://b.example.test/'],
                ['id' => 'node-a', 'region' => 'us-east-1', 'endpoint' => 'https://a.example.test'],
            ],
        ]);

        $nodes = $client->nodes();
        $this->assertSame([
            ['id' => 'node-b', 'region' => 'us-west-2', 'endpoint' => 'https://b.example.test', 'enabled' => true, 'weight' => 100],
            ['id' => 'node-a', 'region' => 'us-east-1', 'endpoint' => 'https://a.example.test', 'enabled' => true, 'weight' => 100],
        ], $nodes);

        $health = $client->health();
        $this->assertArrayHasKey('node-a', $health);
        $this->assertArrayHasKey('node-b', $health);
        foreach (['nodeId', 'requests', 'successes', 'failures', 'latencyEwmaMs', 'successRate', 'consecutiveFailures', 'consecutiveSuccesses', 'state'] as $key) {
            $this->assertArrayHasKey($key, $health['node-a']);
        }
        $this->assertSame('healthy', $health['node-a']['state']);

        $stats = $client->stats();
        foreach (['requests', 'attempts', 'retries', 'gatewayErrors', 'targetResponses', 'nodes'] as $key) {
            $this->assertArrayHasKey($key, $stats);
        }
    }

    public function testClientFromFileRequiresSecret(): void
    {
        $path = __DIR__ . '/../../../../tests/fixtures/config/spider-proxy.yaml';
        $this->assertFileExists($path);
        $originalEnv = getenv('SP_TEST_SECRET');
        putenv('SP_TEST_SECRET');
        try {
            $caught = null;
            try {
                SpiderProxyClient::fromFile($path, [
                    'transport' => $this->transport,
                    'clock' => $this->clock,
                    'sleeper' => $this->sleeper,
                ]);
            } catch (ConfigError $error) {
                $caught = $error;
            }
            $this->assertInstanceOf(ConfigError::class, $caught);

            $client = SpiderProxyClient::fromFile($path, [
                'secret' => 'file-secret',
                'transport' => $this->transport,
                'clock' => $this->clock,
                'sleeper' => $this->sleeper,
                'nonceGenerator' => fn (): string => $this->nonce,
            ]);
            $this->assertSame('test-a', $client->nodes()[0]['id']);
            $this->assertSame('https://a.example.test', $client->nodes()[0]['endpoint']);
        } finally {
            if ($originalEnv === false) {
                putenv('SP_TEST_SECRET');
            } else {
                putenv('SP_TEST_SECRET=' . $originalEnv);
            }
        }
    }

    /**
     * @param array<string, mixed> $overrides
     * @param array<int, array<string, mixed>|TransportException> $queue
     */
    private function makeClient(array $overrides = [], array $queue = []): SpiderProxyClient
    {
        foreach ($queue as $item) {
            $this->transport->push($item);
        }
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
        return SpiderProxyClient::create(array_merge($base, $overrides));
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

    /**
     * @return array<string, mixed>
     */
    private function decodeWire(string $json): array
    {
        $decoded = json_decode($json, true, 512, JSON_THROW_ON_ERROR);
        $this->assertIsArray($decoded);
        return $decoded;
    }
}
