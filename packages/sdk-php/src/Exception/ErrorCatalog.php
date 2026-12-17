<?php

declare(strict_types=1);

namespace SpiderProxy\Exception;

/**
 * Protocol error table. The wire entries mirror
 * packages/protocol/test-vectors/errors.json exactly; the contract tests
 * compare this catalog against that shared vector file.
 */
final class ErrorCatalog
{
    /**
     * @var array<string, array{code: string, httpStatus: int, retryable: bool, canRetry: bool, canSwitchNode: bool, exception: string}>
     */
    private const WIRE_ERRORS = [
        'AUTH_FAILED' => [
            'code' => 'AUTH_FAILED',
            'httpStatus' => 401,
            'retryable' => false,
            'canRetry' => false,
            'canSwitchNode' => false,
            'exception' => 'AuthenticationError',
        ],
        'AUTH_TIMESTAMP_EXPIRED' => [
            'code' => 'AUTH_TIMESTAMP_EXPIRED',
            'httpStatus' => 401,
            'retryable' => false,
            'canRetry' => false,
            'canSwitchNode' => false,
            'exception' => 'AuthenticationError',
        ],
        'INVALID_REQUEST' => [
            'code' => 'INVALID_REQUEST',
            'httpStatus' => 400,
            'retryable' => false,
            'canRetry' => false,
            'canSwitchNode' => false,
            'exception' => 'InvalidRequestError',
        ],
        'INVALID_URL' => [
            'code' => 'INVALID_URL',
            'httpStatus' => 400,
            'retryable' => false,
            'canRetry' => false,
            'canSwitchNode' => false,
            'exception' => 'InvalidRequestError',
        ],
        'SSRF_BLOCKED' => [
            'code' => 'SSRF_BLOCKED',
            'httpStatus' => 403,
            'retryable' => false,
            'canRetry' => false,
            'canSwitchNode' => false,
            'exception' => 'SecurityError',
        ],
        'UNSUPPORTED_METHOD' => [
            'code' => 'UNSUPPORTED_METHOD',
            'httpStatus' => 405,
            'retryable' => false,
            'canRetry' => false,
            'canSwitchNode' => false,
            'exception' => 'InvalidRequestError',
        ],
        'REQUEST_TOO_LARGE' => [
            'code' => 'REQUEST_TOO_LARGE',
            'httpStatus' => 413,
            'retryable' => false,
            'canRetry' => false,
            'canSwitchNode' => false,
            'exception' => 'PayloadTooLargeError',
        ],
        'RESPONSE_TOO_LARGE' => [
            'code' => 'RESPONSE_TOO_LARGE',
            'httpStatus' => 502,
            'retryable' => false,
            'canRetry' => false,
            'canSwitchNode' => false,
            'exception' => 'PayloadTooLargeError',
        ],
        'TARGET_DNS_FAILED' => [
            'code' => 'TARGET_DNS_FAILED',
            'httpStatus' => 502,
            'retryable' => true,
            'canRetry' => true,
            'canSwitchNode' => true,
            'exception' => 'UpstreamError',
        ],
        'TARGET_CONNECT_FAILED' => [
            'code' => 'TARGET_CONNECT_FAILED',
            'httpStatus' => 502,
            'retryable' => true,
            'canRetry' => true,
            'canSwitchNode' => true,
            'exception' => 'UpstreamError',
        ],
        'TARGET_TLS_FAILED' => [
            'code' => 'TARGET_TLS_FAILED',
            'httpStatus' => 502,
            'retryable' => false,
            'canRetry' => false,
            'canSwitchNode' => true,
            'exception' => 'UpstreamError',
        ],
        'TARGET_TIMEOUT' => [
            'code' => 'TARGET_TIMEOUT',
            'httpStatus' => 504,
            'retryable' => true,
            'canRetry' => true,
            'canSwitchNode' => true,
            'exception' => 'UpstreamError',
        ],
        'TARGET_REDIRECT_BLOCKED' => [
            'code' => 'TARGET_REDIRECT_BLOCKED',
            'httpStatus' => 502,
            'retryable' => false,
            'canRetry' => false,
            'canSwitchNode' => false,
            'exception' => 'SecurityError',
        ],
        'TARGET_RESPONSE_ERROR' => [
            'code' => 'TARGET_RESPONSE_ERROR',
            'httpStatus' => 502,
            'retryable' => true,
            'canRetry' => true,
            'canSwitchNode' => true,
            'exception' => 'UpstreamError',
        ],
        'RATE_LIMITED' => [
            'code' => 'RATE_LIMITED',
            'httpStatus' => 429,
            'retryable' => true,
            'canRetry' => true,
            'canSwitchNode' => true,
            'exception' => 'RateLimitedError',
        ],
        'GATEWAY_INTERNAL_ERROR' => [
            'code' => 'GATEWAY_INTERNAL_ERROR',
            'httpStatus' => 500,
            'retryable' => true,
            'canRetry' => true,
            'canSwitchNode' => true,
            'exception' => 'GatewayError',
        ],
        'LEGACY_DISABLED' => [
            'code' => 'LEGACY_DISABLED',
            'httpStatus' => 410,
            'retryable' => false,
            'canRetry' => false,
            'canSwitchNode' => false,
            'exception' => 'InvalidRequestError',
        ],
    ];

    /**
     * SDK-local error codes that are not part of the gateway wire envelope.
     *
     * @var array<string, array{code: string, httpStatus: int, retryable: bool, canRetry: bool, canSwitchNode: bool, exception: string}>
     */
    private const LOCAL_ERRORS = [
        'GATEWAY_UNREACHABLE' => [
            'code' => 'GATEWAY_UNREACHABLE',
            'httpStatus' => 502,
            'retryable' => true,
            'canRetry' => true,
            'canSwitchNode' => true,
            'exception' => 'GatewayError',
        ],
        'GATEWAY_TIMEOUT' => [
            'code' => 'GATEWAY_TIMEOUT',
            'httpStatus' => 504,
            'retryable' => true,
            'canRetry' => true,
            'canSwitchNode' => true,
            'exception' => 'GatewayError',
        ],
        'CLIENT_CLOSED' => [
            'code' => 'CLIENT_CLOSED',
            'httpStatus' => 0,
            'retryable' => false,
            'canRetry' => false,
            'canSwitchNode' => false,
            'exception' => 'GatewayError',
        ],
        'NO_HEALTHY_NODES' => [
            'code' => 'NO_HEALTHY_NODES',
            'httpStatus' => 503,
            'retryable' => false,
            'canRetry' => false,
            'canSwitchNode' => false,
            'exception' => 'NoHealthyNodesError',
        ],
        'CONFIG_ERROR' => [
            'code' => 'CONFIG_ERROR',
            'httpStatus' => 0,
            'retryable' => false,
            'canRetry' => false,
            'canSwitchNode' => false,
            'exception' => 'ConfigError',
        ],
    ];

    /**
     * @return array{code: string, httpStatus: int, retryable: bool, canRetry: bool, canSwitchNode: bool, exception: string}|null
     */
    public static function info(string $code): ?array
    {
        if (isset(self::WIRE_ERRORS[$code])) {
            return self::WIRE_ERRORS[$code];
        }
        if (isset(self::LOCAL_ERRORS[$code])) {
            return self::LOCAL_ERRORS[$code];
        }
        return null;
    }

    /**
     * Wire error entries keyed by error code (mirrors errors.json).
     *
     * @return array<string, array{code: string, httpStatus: int, retryable: bool, canRetry: bool, canSwitchNode: bool, exception: string}>
     */
    public static function wireErrors(): array
    {
        return self::WIRE_ERRORS;
    }

    /** Retry spec check: table entry exists with retryable && canRetry. */
    public static function isRetryable(string $code): bool
    {
        $info = self::info($code);
        if ($info === null) {
            return false;
        }
        return $info['retryable'] === true && $info['canRetry'] === true;
    }

    /**
     * Build the exception matching a protocol error code.
     */
    public static function create(
        string $code,
        string $message = '',
        int $httpStatus = 0,
        ?string $requestId = null,
        ?bool $retryable = null,
        ?string $gatewayVersion = null
    ): SpiderProxyError {
        $info = self::info($code);
        $status = $httpStatus > 0 ? $httpStatus : (int) ($info['httpStatus'] ?? 0);
        $exception = $info !== null ? $info['exception'] : 'SpiderProxyError';
        $text = $message !== '' ? $message : $code;

        switch ($exception) {
            case 'AuthenticationError':
                return new AuthenticationError($code, $text, $status, $requestId, $retryable, $gatewayVersion);
            case 'InvalidRequestError':
                return new InvalidRequestError($code, $text, $status, $requestId, $retryable, $gatewayVersion);
            case 'SecurityError':
                return new SecurityError($code, $text, $status, $requestId, $retryable, $gatewayVersion);
            case 'PayloadTooLargeError':
                return new PayloadTooLargeError($code, $text, $status, $requestId, $retryable, $gatewayVersion);
            case 'RateLimitedError':
                return new RateLimitedError($code, $text, $status, $requestId, $retryable, $gatewayVersion);
            case 'UpstreamError':
                return new UpstreamError($code, $text, $status, $requestId, $retryable, $gatewayVersion);
            case 'GatewayError':
                return new GatewayError($code, $text, $status, $requestId, $retryable, $gatewayVersion);
            case 'NoHealthyNodesError':
                return new NoHealthyNodesError($text);
            case 'ConfigError':
                return new ConfigError($text);
            default:
                return new SpiderProxyError($code, $text, $status, $requestId, $retryable, $gatewayVersion);
        }
    }
}
