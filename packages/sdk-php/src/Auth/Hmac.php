<?php

declare(strict_types=1);

namespace SpiderProxy\Auth;

/**
 * Pure SP-HMAC-SHA256 primitives (Protocol V1).
 *
 * Canonical request (six lines joined with LF, no trailing newline):
 *   SP1
 *   <METHOD>
 *   <PATH>
 *   <TIMESTAMP>
 *   <NONCE>
 *   <CONTENT_SHA256>
 */
final class Hmac
{
    public const VERSION = '1';
    public const PREFIX = 'SP1';
    public const PROXY_PATH = '/v1/proxy';

    public static function contentSha256(string $body): string
    {
        return hash('sha256', $body);
    }

    public static function canonicalRequest(
        string $method,
        string $path,
        string $timestamp,
        string $nonce,
        string $contentSha256
    ): string {
        return implode("\n", [
            self::PREFIX,
            strtoupper($method),
            $path,
            $timestamp,
            $nonce,
            $contentSha256,
        ]);
    }

    public static function base64UrlEncode(string $binary): string
    {
        return rtrim(strtr(base64_encode($binary), '+/', '-_'), '=');
    }

    public static function signature(string $secret, string $canonical): string
    {
        $raw = hash_hmac('sha256', $canonical, $secret, true);
        return self::base64UrlEncode($raw);
    }

    public static function verify(string $secret, string $canonical, string $signature): bool
    {
        return hash_equals(self::signature($secret, $canonical), $signature);
    }

    /** 16 random bytes as lowercase hex (32 characters). */
    public static function generateNonce(): string
    {
        return bin2hex(random_bytes(16));
    }
}
