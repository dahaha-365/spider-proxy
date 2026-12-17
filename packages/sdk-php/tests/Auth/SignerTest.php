<?php

declare(strict_types=1);

namespace SpiderProxy\Tests\Auth;

use PHPUnit\Framework\TestCase;
use SpiderProxy\Auth\Hmac;
use SpiderProxy\Auth\Signer;
use SpiderProxy\Tests\Support\VectorFiles;

final class SignerTest extends TestCase
{
    public function testSharedHmacVectors(): void
    {
        $data = VectorFiles::json('packages/protocol/test-vectors/hmac.json');
        $this->assertSame(1, $data['version']);
        $this->assertNotEmpty($data['vectors']);

        foreach ($data['vectors'] as $vector) {
            $sha = Hmac::contentSha256($vector['body']);
            $this->assertSame($vector['bodySha256'], $sha, $vector['id']);

            $canonical = Hmac::canonicalRequest(
                $vector['method'],
                $vector['path'],
                $vector['timestamp'],
                $vector['nonce'],
                $sha
            );
            $this->assertSame($vector['canonical'], $canonical, $vector['id']);
            $this->assertSame($vector['signature'], Hmac::signature($vector['secret'], $canonical), $vector['id']);
            $this->assertTrue(Hmac::verify($vector['secret'], $canonical, $vector['signature']), $vector['id']);

            $signer = new Signer('key-1', $vector['secret']);
            $signed = $signer->sign(
                $vector['method'],
                $vector['path'],
                $vector['body'],
                (int) $vector['timestamp'],
                $vector['nonce']
            );
            $this->assertSame($vector['signature'], $signed['signature']);
            $this->assertSame($vector['canonical'], $signed['canonical']);
            $this->assertSame($vector['bodySha256'], $signed['headers']['X-SP-Content-SHA256']);
            $this->assertSame($vector['signature'], $signed['headers']['X-SP-Signature']);
            $this->assertSame('1', $signed['headers']['X-SP-Version']);
            $this->assertSame('key-1', $signed['headers']['X-SP-Key-Id']);
            $this->assertSame($vector['timestamp'], $signed['headers']['X-SP-Timestamp']);
            $this->assertSame($vector['nonce'], $signed['headers']['X-SP-Nonce']);
        }
    }

    public function testCanonicalRequestHasSixLinesAndNoTrailingNewline(): void
    {
        $canonical = Hmac::canonicalRequest('post', '/v1/proxy', '1700000000', 'nonce', 'abc');
        $this->assertSame("SP1\nPOST\n/v1/proxy\n1700000000\nnonce\nabc", $canonical);
        $this->assertStringEndsNotWith("\n", $canonical);
        $this->assertCount(6, explode("\n", $canonical));
    }

    public function testSignatureIsBase64UrlWithoutPadding(): void
    {
        // Force bytes that produce + and / in standard base64.
        $signature = Hmac::signature('secret', "SP1\nPOST\n/v1/proxy\n1\nn\nh");
        $this->assertStringNotContainsString('+', $signature);
        $this->assertStringNotContainsString('/', $signature);
        $this->assertStringNotContainsString('=', $signature);
        $this->assertMatchesRegularExpression('/^[A-Za-z0-9_-]+$/', $signature);
    }

    public function testVerifyRejectsTampering(): void
    {
        $canonical = Hmac::canonicalRequest('POST', '/v1/proxy', '1700000000', 'nonce', 'hash');
        $signature = Hmac::signature('secret', $canonical);
        $this->assertFalse(Hmac::verify('secret', $canonical, $signature . 'x'));
        $this->assertFalse(Hmac::verify('other', $canonical, $signature));
        $this->assertFalse(Hmac::verify('secret', $canonical . "\n", $signature));
    }

    public function testGenerateNonceIs32HexChars(): void
    {
        $nonce = Hmac::generateNonce();
        $this->assertSame(32, strlen($nonce));
        $this->assertMatchesRegularExpression('/^[0-9a-f]{32}$/', $nonce);
    }

    public function testHeadersForSignsPostProxyPath(): void
    {
        $signer = new Signer('personal-01', 'test-secret');
        $signed = $signer->headersFor('{"url":"https://example.com"}', 1700000000, '0123456789abcdef0123456789abcdef');
        $canonical = Hmac::canonicalRequest(
            'POST',
            '/v1/proxy',
            '1700000000',
            '0123456789abcdef0123456789abcdef',
            hash('sha256', '{"url":"https://example.com"}')
        );
        $this->assertSame($canonical, $signed['canonical']);
        $this->assertTrue(Hmac::verify('test-secret', $canonical, $signed['headers']['X-SP-Signature']));
    }
}
