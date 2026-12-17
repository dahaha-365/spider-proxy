<?php

declare(strict_types=1);

namespace SpiderProxy\Auth;

/**
 * Signs Protocol V1 gateway requests with SP-HMAC-SHA256.
 */
final class Signer
{
    private string $keyId;
    private string $secret;

    public function __construct(string $keyId, string $secret)
    {
        $this->keyId = $keyId;
        $this->secret = $secret;
    }

    public function keyId(): string
    {
        return $this->keyId;
    }

    /**
     * Sign an already serialized request body.
     *
     * @return array{
     *   timestamp: string,
     *   nonce: string,
     *   contentSha256: string,
     *   canonical: string,
     *   signature: string,
     *   headers: array<string, string>
     * }
     */
    public function sign(
        string $method,
        string $path,
        string $body,
        ?int $timestamp = null,
        ?string $nonce = null
    ): array {
        $timestampValue = $timestamp ?? time();
        $timestampString = (string) $timestampValue;
        $nonceValue = $nonce ?? Hmac::generateNonce();
        $contentSha256 = Hmac::contentSha256($body);
        $canonical = Hmac::canonicalRequest($method, $path, $timestampString, $nonceValue, $contentSha256);
        $signature = Hmac::signature($this->secret, $canonical);

        return [
            'timestamp' => $timestampString,
            'nonce' => $nonceValue,
            'contentSha256' => $contentSha256,
            'canonical' => $canonical,
            'signature' => $signature,
            'headers' => [
                'X-SP-Version' => Hmac::VERSION,
                'X-SP-Key-Id' => $this->keyId,
                'X-SP-Timestamp' => $timestampString,
                'X-SP-Nonce' => $nonceValue,
                'X-SP-Content-SHA256' => $contentSha256,
                'X-SP-Signature' => $signature,
            ],
        ];
    }

    /**
     * Sign a POST /v1/proxy call.
     *
     * @return array{
     *   timestamp: string,
     *   nonce: string,
     *   contentSha256: string,
     *   canonical: string,
     *   signature: string,
     *   headers: array<string, string>
     * }
     */
    public function headersFor(string $body, ?int $timestamp = null, ?string $nonce = null): array
    {
        return $this->sign('POST', Hmac::PROXY_PATH, $body, $timestamp, $nonce);
    }
}
