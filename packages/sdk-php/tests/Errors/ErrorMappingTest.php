<?php

declare(strict_types=1);

namespace SpiderProxy\Tests\Errors;

use PHPUnit\Framework\TestCase;
use SpiderProxy\Exception\AuthenticationError;
use SpiderProxy\Exception\ConfigError;
use SpiderProxy\Exception\ErrorCatalog;
use SpiderProxy\Exception\GatewayError;
use SpiderProxy\Exception\InvalidRequestError;
use SpiderProxy\Exception\NoHealthyNodesError;
use SpiderProxy\Exception\PayloadTooLargeError;
use SpiderProxy\Exception\RateLimitedError;
use SpiderProxy\Exception\SecurityError;
use SpiderProxy\Exception\SpiderProxyError;
use SpiderProxy\Exception\UpstreamError;
use SpiderProxy\Tests\Support\VectorFiles;

final class ErrorMappingTest extends TestCase
{
    public function testCatalogMatchesSharedErrorsVector(): void
    {
        $vectors = VectorFiles::json('packages/protocol/test-vectors/errors.json');
        $catalog = ErrorCatalog::wireErrors();
        $this->assertCount(count($vectors['errors']), $catalog);

        foreach ($vectors['errors'] as $entry) {
            $code = (string) $entry['code'];
            $this->assertArrayHasKey($code, $catalog);
            $wire = $catalog[$code];
            $this->assertSame($entry['code'], $wire['code']);
            $this->assertSame($entry['httpStatus'], $wire['httpStatus']);
            $this->assertSame($entry['retryable'], $wire['retryable']);
            $this->assertSame($entry['canRetry'], $wire['canRetry']);
            $this->assertSame($entry['canSwitchNode'], $wire['canSwitchNode']);
            $this->assertSame($entry['exception'], $wire['exception']);

            $error = ErrorCatalog::create($code, 'msg', (int) $entry['httpStatus'], 'req-1', (bool) $entry['retryable'], '1.0.0');
            $this->assertInstanceOf(SpiderProxyError::class, $error);
            $this->assertSame($code, $error->errorCode());
            $this->assertSame($code, $error->code());
            $this->assertSame((int) $entry['httpStatus'], $error->httpStatus());
            $this->assertSame((bool) $entry['retryable'], $error->retryable());
            $this->assertSame((bool) $entry['retryable'], $error->isRetryable());
            $this->assertSame((bool) $entry['canRetry'], $error->canRetry());
            $this->assertSame((bool) $entry['canSwitchNode'], $error->canSwitchNode());
            $this->assertSame('req-1', $error->requestId());
            $this->assertSame('1.0.0', $error->gatewayVersion());
            $this->assertSame('msg', $error->getMessage());
            $expectedClass = 'SpiderProxy\\Exception\\' . $entry['exception'];
            $this->assertInstanceOf($expectedClass, $error);
        }
    }

    public function testSpecificExceptionClasses(): void
    {
        $this->assertInstanceOf(AuthenticationError::class, ErrorCatalog::create('AUTH_FAILED'));
        $this->assertInstanceOf(InvalidRequestError::class, ErrorCatalog::create('INVALID_REQUEST'));
        $this->assertInstanceOf(SecurityError::class, ErrorCatalog::create('SSRF_BLOCKED'));
        $this->assertInstanceOf(PayloadTooLargeError::class, ErrorCatalog::create('REQUEST_TOO_LARGE'));
        $this->assertInstanceOf(UpstreamError::class, ErrorCatalog::create('TARGET_TIMEOUT'));
        $this->assertInstanceOf(RateLimitedError::class, ErrorCatalog::create('RATE_LIMITED'));
        $this->assertInstanceOf(GatewayError::class, ErrorCatalog::create('GATEWAY_INTERNAL_ERROR'));
    }

    public function testTransportErrorCodesAreRetryableGatewayErrors(): void
    {
        foreach (['GATEWAY_UNREACHABLE', 'GATEWAY_TIMEOUT'] as $code) {
            $error = ErrorCatalog::create($code, 'transport failure', 0, null, true);
            $this->assertInstanceOf(GatewayError::class, $error);
            $this->assertTrue($error->retryable());
            $this->assertTrue(ErrorCatalog::isRetryable($code));
        }
        $this->assertSame(502, ErrorCatalog::info('GATEWAY_UNREACHABLE')['httpStatus']);
        $this->assertSame(504, ErrorCatalog::info('GATEWAY_TIMEOUT')['httpStatus']);
    }

    public function testUnknownGatewayErrorCodeFallsBackToBaseException(): void
    {
        $error = ErrorCatalog::create('SOMETHING_NEW', 'unknown', 400);
        $this->assertSame(SpiderProxyError::class, get_class($error));
        $this->assertSame('SOMETHING_NEW', $error->errorCode());
        $this->assertFalse($error->retryable());
        $this->assertFalse(ErrorCatalog::isRetryable('SOMETHING_NEW'));
    }

    public function testEnvelopeRetryableFlagCanOverrideTableValue(): void
    {
        $error = ErrorCatalog::create('TARGET_TIMEOUT', 'wire says no', 504, 'req-2', false);
        $this->assertInstanceOf(UpstreamError::class, $error);
        $this->assertFalse($error->retryable());
        $this->assertTrue($error->canRetry());
        // Retry decisions use the protocol table, not the envelope flag.
        $this->assertTrue(ErrorCatalog::isRetryable('TARGET_TIMEOUT'));
    }

    public function testLocalErrorsExposeCodes(): void
    {
        $config = new ConfigError('bad config');
        $this->assertSame('CONFIG_ERROR', $config->errorCode());
        $this->assertSame(0, $config->httpStatus());
        $this->assertFalse($config->retryable());

        $noNodes = new NoHealthyNodesError();
        $this->assertSame('NO_HEALTHY_NODES', $noNodes->errorCode());
        $this->assertSame(503, $noNodes->httpStatus());
        $this->assertInstanceOf(SpiderProxyError::class, $noNodes);
    }
}
