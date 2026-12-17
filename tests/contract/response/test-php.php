<?php

declare(strict_types=1);

namespace SpiderProxy\ContractTests\ResponseContract;

use GuzzleHttp\Psr7\Response as GuzzleResponse;
use PHPUnit\Framework\TestCase;
use Psr\Http\Message\ResponseInterface;
use SpiderProxy\Models\ProxyRequest;
use SpiderProxy\Models\ProxyResponse;
use SpiderProxy\Transport\TransportResponse;

/**
 * Contract test: Protocol V1 request payload shape and transparent response
 * representation (PSR-7 ResponseInterface + proxy metadata).
 */
class ResponseContractTest extends TestCase
{
    public function testProxyRequestWireShapeMatchesRequestSchema(): void
    {
        $schemaPath = __DIR__ . '/../../../packages/protocol/schemas/request.schema.json';
        $rawSchema = file_get_contents($schemaPath);
        $this->assertNotFalse($rawSchema);
        $schema = json_decode($rawSchema, true, 512, JSON_THROW_ON_ERROR);

        $request = new ProxyRequest('GET', 'https://example.com/search?q=test', [], null, 5000, true, 3, 1024);
        $wire = $request->toWireArray();

        foreach ($schema['required'] as $key) {
            $this->assertArrayHasKey($key, $wire, 'missing required wire key ' . $key);
        }
        $this->assertSame(['url', 'method', 'headers', 'body', 'options'], array_keys($wire));
        $this->assertSame('GET', $wire['method']);
        $this->assertSame('https://example.com/search?q=test', $wire['url']);
        $this->assertNull($wire['body']);
        $this->assertSame(['timeoutMs', 'followRedirects', 'maxRedirects', 'maxResponseBytes'], array_keys($wire['options']));
        $this->assertSame(5000, $wire['options']['timeoutMs']);
        $this->assertTrue($wire['options']['followRedirects']);
        $this->assertSame(3, $wire['options']['maxRedirects']);
        $this->assertSame(1024, $wire['options']['maxResponseBytes']);

        $json = $request->toJson();
        $this->assertStringContainsString('"headers":{}', $json);
        $decoded = json_decode($json, true, 512, JSON_THROW_ON_ERROR);
        $this->assertSame($wire['url'], $decoded['url']);
        $this->assertSame($wire['options'], $decoded['options']);

        $schemaOptions = $schema['properties']['options'];
        $this->assertSame($schemaOptions['required'], array_keys($wire['options']));
        foreach ($schemaOptions['required'] as $key) {
            $this->assertArrayHasKey($key, $wire['options']);
        }
    }

    public function testProxyRequestBinaryBodyRoundTripsThroughBase64(): void
    {
        $binary = "\x00\x01\xfe\xffpayload";
        $request = new ProxyRequest('POST', 'https://example.com/upload', ['x-test' => 'Value'], $binary);
        $wire = $request->toWireArray();
        $this->assertSame(['encoding' => 'base64', 'data' => base64_encode($binary)], $wire['body']);
        $this->assertSame(['x-test' => 'Value'], $wire['headers']);
        $decoded = base64_decode($wire['body']['data'], true);
        $this->assertSame($binary, $decoded);
        $this->assertSame('POST', $wire['method']);
        $json = $request->toJson();
        $roundTrip = json_decode($json, true, 512, JSON_THROW_ON_ERROR);
        $this->assertSame(base64_encode($binary), $roundTrip['body']['data']);
    }

    public function testProxyResponseIsPsr7AndPreservesMultipleSetCookie(): void
    {
        $transport = new TransportResponse(201, [
            'content-type' => ['application/octet-stream'],
            'set-cookie' => ['a=1; Path=/', 'b=2; Path=/; HttpOnly'],
            'x-sp-request-id' => ['req-123'],
            'x-sp-gateway-version' => ['1.4.0'],
        ], "\x00\xffbinary");
        $response = ProxyResponse::fromTransport($transport, 'req-123', '1.4.0', 'node-a', 12.5, 2);

        $this->assertInstanceOf(ResponseInterface::class, $response);
        $this->assertInstanceOf(GuzzleResponse::class, $response);
        $this->assertSame(201, $response->getStatusCode());
        $this->assertSame(201, $response->statusCode());
        $this->assertTrue($response->isSuccess());
        $this->assertSame(['a=1; Path=/', 'b=2; Path=/; HttpOnly'], $response->getHeader('Set-Cookie'));
        $this->assertSame(['a=1; Path=/', 'b=2; Path=/; HttpOnly'], $response->headerLines('set-cookie'));
        $this->assertSame('a=1; Path=/', $response->header('set-cookie'));
        $this->assertSame('req-123', $response->requestId());
        $this->assertSame('1.4.0', $response->gatewayVersion());
        $this->assertSame('node-a', $response->nodeId());
        $this->assertSame(12.5, $response->elapsedMs());
        $this->assertSame(2, $response->attempts());
        $this->assertSame("\x00\xffbinary", (string) $response->getBody());

        $changed = $response->withStatus(200);
        $this->assertNotSame($response, $changed);
        $this->assertInstanceOf(ProxyResponse::class, $changed);
        $this->assertSame(200, $changed->getStatusCode());
        $this->assertSame('node-a', $changed->nodeId());
        $this->assertSame(['a=1; Path=/', 'b=2; Path=/; HttpOnly'], $changed->getHeader('Set-Cookie'));
    }

    public function testProxyResponseJsonHelper(): void
    {
        $response = new ProxyResponse(
            200,
            ['content-type' => 'application/json'],
            '{"ok":true,"n":1}',
            'req-1',
            '1.0.0',
            'n1',
            1.0,
            1
        );
        $this->assertTrue($response->isSuccess());
        $this->assertSame(['ok' => true, 'n' => 1], $response->json());
        $this->assertSame('{"ok":true,"n":1}', $response->bodyText());
    }
}
