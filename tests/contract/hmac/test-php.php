<?php

declare(strict_types=1);

namespace SpiderProxy\ContractTests\HmacVectors;

use PHPUnit\Framework\TestCase;
use SpiderProxy\Auth\Hmac;
use SpiderProxy\Auth\Signer;

/**
 * Contract test: shared SP-HMAC-SHA256 vectors
 * (packages/protocol/test-vectors/hmac.json).
 */
class HmacContractTest extends TestCase
{
    public function testSharedVectors(): void
    {
        $path = __DIR__ . '/../../../packages/protocol/test-vectors/hmac.json';
        $raw = file_get_contents($path);
        $this->assertNotFalse($raw, 'Unable to read ' . $path);
        $data = json_decode($raw, true, 512, JSON_THROW_ON_ERROR);
        $this->assertSame(1, $data['version']);
        $this->assertNotEmpty($data['vectors']);

        foreach ($data['vectors'] as $vector) {
            $id = (string) $vector['id'];

            $sha = Hmac::contentSha256($vector['body']);
            $this->assertSame($vector['bodySha256'], $sha, $id . ': content sha256');

            $canonical = Hmac::canonicalRequest(
                $vector['method'],
                $vector['path'],
                $vector['timestamp'],
                $vector['nonce'],
                $sha
            );
            $this->assertSame($vector['canonical'], $canonical, $id . ': canonical request');

            $signature = Hmac::signature($vector['secret'], $canonical);
            $this->assertSame($vector['signature'], $signature, $id . ': signature');
            $this->assertTrue(Hmac::verify($vector['secret'], $canonical, $signature), $id . ': verify');
            $this->assertFalse(Hmac::verify($vector['secret'], $canonical . "x", $signature), $id . ': verify tampered');
            $this->assertFalse(Hmac::verify('wrong-secret', $canonical, $signature), $id . ': wrong secret');

            $signer = new Signer('test-key', $vector['secret']);
            $signed = $signer->sign(
                $vector['method'],
                $vector['path'],
                $vector['body'],
                (int) $vector['timestamp'],
                $vector['nonce']
            );
            $this->assertSame($vector['signature'], $signed['signature'], $id . ': signer signature');
            $this->assertSame($vector['canonical'], $signed['canonical'], $id . ': signer canonical');
            $this->assertSame($vector['bodySha256'], $signed['contentSha256'], $id . ': signer content sha');

            $headers = $signed['headers'];
            $this->assertSame('1', $headers['X-SP-Version'], $id . ': X-SP-Version');
            $this->assertSame('test-key', $headers['X-SP-Key-Id'], $id . ': X-SP-Key-Id');
            $this->assertSame($vector['timestamp'], $headers['X-SP-Timestamp'], $id . ': X-SP-Timestamp');
            $this->assertSame($vector['nonce'], $headers['X-SP-Nonce'], $id . ': X-SP-Nonce');
            $this->assertSame($vector['bodySha256'], $headers['X-SP-Content-SHA256'], $id . ': X-SP-Content-SHA256');
            $this->assertSame($vector['signature'], $headers['X-SP-Signature'], $id . ': X-SP-Signature');
            $this->assertGreaterThanOrEqual(32, strlen($headers['X-SP-Nonce']), $id . ': nonce length');
            $this->assertLessThanOrEqual(128, strlen($headers['X-SP-Nonce']), $id . ': nonce length');
            $this->assertStringNotContainsString('=', $headers['X-SP-Signature'], $id . ': base64url has no padding');
        }
    }

    public function testGeneratedNonceIsFullEntropyHex(): void
    {
        $nonce = Hmac::generateNonce();
        $this->assertSame(32, strlen($nonce));
        $this->assertMatchesRegularExpression('/^[0-9a-f]{32}$/', $nonce);
        $this->assertNotSame($nonce, Hmac::generateNonce());
    }

    public function testHeadersForUsesPostV1ProxyPath(): void
    {
        $signer = new Signer('personal-01', 'test-secret');
        $signed = $signer->headersFor('', 1700000000, '0123456789abcdef0123456789abcdef');
        $expected = Hmac::canonicalRequest(
            'POST',
            '/v1/proxy',
            '1700000000',
            '0123456789abcdef0123456789abcdef',
            hash('sha256', '')
        );
        $this->assertSame($expected, $signed['canonical']);
        $this->assertSame(Hmac::signature('test-secret', $expected), $signed['headers']['X-SP-Signature']);
    }
}
