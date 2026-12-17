<?php

declare(strict_types=1);

namespace SpiderProxy\Tests\Models;

use PHPUnit\Framework\TestCase;
use SpiderProxy\Models\ProxyRequest;

final class ProxyRequestTest extends TestCase
{
    public function testWireArrayShape(): void
    {
        $request = new ProxyRequest('post', 'https://example.com/a', ['X-Test' => 'One', 'Accept' => '*/*'], 'hello', 5000, false, 2, 512);
        $wire = $request->toWireArray();

        $this->assertSame(['url', 'method', 'headers', 'body', 'options'], array_keys($wire));
        $this->assertSame('POST', $wire['method']);
        $this->assertSame('https://example.com/a', $wire['url']);
        $this->assertSame(['accept' => '*/*', 'x-test' => 'One'], $wire['headers']);
        $this->assertSame(['encoding' => 'base64', 'data' => base64_encode('hello')], $wire['body']);
        $this->assertSame([
            'timeoutMs' => 5000,
            'followRedirects' => false,
            'maxRedirects' => 2,
            'maxResponseBytes' => 512,
        ], $wire['options']);
    }

    public function testEmptyHeadersEncodeAsJsonObject(): void
    {
        $request = new ProxyRequest('GET', 'https://example.com');
        $json = $request->toJson();
        $this->assertStringContainsString('"headers":{}', $json);
        $this->assertStringContainsString('"body":null', $json);
        $this->assertStringContainsString('"method":"GET"', $json);
        $this->assertStringContainsString('"timeoutMs":24000', $json);
    }

    public function testJsonIsCompactAndRoundTrips(): void
    {
        $binary = "\x00\x01\xff";
        $request = new ProxyRequest('PUT', 'https://example.com/\u4e2d', ['x-bin' => '1'], $binary);
        $json = $request->toJson();
        $this->assertStringNotContainsString("\n", $json);
        $decoded = json_decode($json, true, 512, JSON_THROW_ON_ERROR);
        $this->assertSame('PUT', $decoded['method']);
        $this->assertSame(base64_encode($binary), $decoded['body']['data']);
        $this->assertSame('base64', $decoded['body']['encoding']);
    }

    public function testEmptyBodyBecomesNull(): void
    {
        $request = new ProxyRequest('POST', 'https://example.com', [], '');
        $this->assertNull($request->toWireArray()['body']);
    }
}
