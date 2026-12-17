<?php

declare(strict_types=1);

namespace SpiderProxy\Tests\Models;

use GuzzleHttp\Psr7\Response as GuzzleResponse;
use PHPUnit\Framework\TestCase;
use Psr\Http\Message\ResponseInterface;
use SpiderProxy\Models\ProxyResponse;
use SpiderProxy\Transport\TransportResponse;

final class ProxyResponseTest extends TestCase
{
    public function testImplementsPsr7AndExposesMetadata(): void
    {
        $response = new ProxyResponse(
            200,
            ['content-type' => 'text/plain', 'set-cookie' => ['a=1', 'b=2']],
            'ok',
            'req-1',
            '1.0.0',
            'node-a',
            42.5,
            3
        );
        $this->assertInstanceOf(ResponseInterface::class, $response);
        $this->assertInstanceOf(GuzzleResponse::class, $response);
        $this->assertInstanceOf(ProxyResponse::class, $response);
        $this->assertTrue($response->isSuccess());
        $this->assertSame(200, $response->statusCode());
        $this->assertSame('ok', $response->bodyText());
        $this->assertSame('req-1', $response->requestId());
        $this->assertSame('1.0.0', $response->gatewayVersion());
        $this->assertSame('node-a', $response->nodeId());
        $this->assertSame(42.5, $response->elapsedMs());
        $this->assertSame(3, $response->attempts());
        $this->assertSame(['a=1', 'b=2'], $response->getHeader('Set-Cookie'));
        $this->assertSame(['a=1', 'b=2'], $response->headerLines('set-cookie'));
        $this->assertSame('a=1', $response->header('set-cookie'));
        $this->assertNull($response->header('x-missing'));
    }

    public function testBinaryBodyPreserved(): void
    {
        $binary = "\x00\x01\xfe\xff";
        $response = new ProxyResponse(200, ['content-type' => 'application/octet-stream'], $binary);
        $this->assertSame($binary, (string) $response->getBody());
        $this->assertSame($binary, $response->bodyText());
    }

    public function testJsonDecodesBody(): void
    {
        $response = new ProxyResponse(201, ['content-type' => 'application/json'], '{"a":[1,2]}', 'r', 'v', 'n', 1.0, 1);
        $this->assertTrue($response->isSuccess());
        $this->assertSame(['a' => [1, 2]], $response->json());
        $object = $response->json(false);
        $this->assertIsObject($object);
        $this->assertSame([1, 2], $object->a);
    }

    public function testJsonThrowsOnInvalidBody(): void
    {
        $response = new ProxyResponse(200, [], 'not-json');
        $this->expectException(\JsonException::class);
        $response->json();
    }

    public function testStatusCodeHelpersAndClientErrorNotSuccess(): void
    {
        $response = new ProxyResponse(404, [], 'missing');
        $this->assertSame(404, $response->statusCode());
        $this->assertFalse($response->isSuccess());
    }

    public function testFromTransportPreservesHeaderLines(): void
    {
        $transport = new TransportResponse(302, [
            'location' => ['https://example.com/next'],
            'set-cookie' => ['a=1', 'b=2'],
            'x-sp-request-id' => ['req-9'],
            'x-sp-gateway-version' => ['2.0.0'],
        ], '');
        $response = ProxyResponse::fromTransport($transport, 'req-9', '2.0.0', 'node-b', 3.0, 1);
        $this->assertSame(302, $response->getStatusCode());
        $this->assertFalse($response->isSuccess());
        $this->assertSame('https://example.com/next', $response->header('location'));
        $this->assertSame(['a=1', 'b=2'], $response->getHeader('set-cookie'));
        $this->assertSame('req-9', $response->requestId());
        $this->assertSame('2.0.0', $response->gatewayVersion());
        $this->assertSame('node-b', $response->nodeId());
        $this->assertSame(3.0, $response->elapsedMs());
        $this->assertSame(1, $response->attempts());
    }

    public function testWithStatusKeepsProxyMetadata(): void
    {
        $response = new ProxyResponse(201, ['x-a' => 'b'], 'body', 'req-1', '1.0.0', 'node-a', 5.0, 2);
        $modified = $response->withStatus(204);
        $this->assertNotSame($response, $modified);
        $this->assertInstanceOf(ProxyResponse::class, $modified);
        $this->assertSame(204, $modified->getStatusCode());
        $this->assertSame(201, $response->getStatusCode());
        $this->assertSame('node-a', $modified->nodeId());
        $this->assertSame('req-1', $modified->requestId());
    }
}
