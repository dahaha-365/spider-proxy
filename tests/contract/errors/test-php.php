<?php

declare(strict_types=1);

namespace SpiderProxy\ContractTests\ErrorVectors;

use PHPUnit\Framework\TestCase;
use SpiderProxy\Exception\ErrorCatalog;
use SpiderProxy\Exception\SpiderProxyError;
use SpiderProxy\Retry\RetryPolicy;

/**
 * Contract test: shared error table (packages/protocol/test-vectors/errors.json)
 * mapped to exception classes, http status and retry flags.
 */
class ErrorsContractTest extends TestCase
{
    /** @var array<string, mixed> */
    private array $vectors;

    protected function setUp(): void
    {
        $path = __DIR__ . '/../../../packages/protocol/test-vectors/errors.json';
        $raw = file_get_contents($path);
        $this->assertNotFalse($raw, 'Unable to read ' . $path);
        $this->vectors = json_decode($raw, true, 512, JSON_THROW_ON_ERROR);
        $this->assertSame(1, $this->vectors['version']);
    }

    public function testEveryWireErrorMatchesCatalogAndExceptionClass(): void
    {
        $retry = new RetryPolicy();
        $catalog = ErrorCatalog::wireErrors();
        $this->assertCount(count($this->vectors['errors']), $catalog);

        foreach ($this->vectors['errors'] as $entry) {
            $code = (string) $entry['code'];

            $this->assertArrayHasKey($code, $catalog, 'catalog missing ' . $code);
            $wire = $catalog[$code];
            $this->assertSame($entry['httpStatus'], $wire['httpStatus'], $code . ' httpStatus');
            $this->assertSame($entry['retryable'], $wire['retryable'], $code . ' retryable');
            $this->assertSame($entry['canRetry'], $wire['canRetry'], $code . ' canRetry');
            $this->assertSame($entry['canSwitchNode'], $wire['canSwitchNode'], $code . ' canSwitchNode');
            $this->assertSame($entry['exception'], $wire['exception'], $code . ' exception');

            $error = ErrorCatalog::create(
                $code,
                'message for ' . $code,
                (int) $entry['httpStatus'],
                'req-' . $code,
                (bool) $entry['retryable'],
                '1.2.3'
            );
            $this->assertInstanceOf(SpiderProxyError::class, $error, $code . ' base class');
            $expectedClass = 'SpiderProxy\\Exception\\' . $entry['exception'];
            $this->assertInstanceOf($expectedClass, $error, $code . ' exception class');
            $this->assertSame($code, $error->errorCode(), $code . ' errorCode');
            $this->assertSame($code, $error->code(), $code . ' code alias');
            $this->assertSame((int) $entry['httpStatus'], $error->httpStatus(), $code . ' error httpStatus');
            $this->assertSame((bool) $entry['retryable'], $error->retryable(), $code . ' error retryable');
            $this->assertSame((bool) $entry['canRetry'], $error->canRetry(), $code . ' error canRetry');
            $this->assertSame((bool) $entry['canSwitchNode'], $error->canSwitchNode(), $code . ' error canSwitchNode');
            $this->assertSame('req-' . $code, $error->requestId(), $code . ' requestId');
            $this->assertSame('1.2.3', $error->gatewayVersion(), $code . ' gatewayVersion');
            $this->assertSame('message for ' . $code, $error->getMessage(), $code . ' message');

            $decision = $retry->shouldRetry(
                'GET',
                ['kind' => 'gateway_error', 'code' => $code],
                1,
                3,
                false,
                false
            );
            $expectedDecision = (bool) $entry['retryable'] && (bool) $entry['canRetry'];
            $this->assertSame($expectedDecision, $decision, $code . ' retry decision');
            $this->assertSame($expectedDecision, ErrorCatalog::isRetryable($code), $code . ' isRetryable');
        }
    }

    public function testNonIdempotentMethodNeverRetriesGatewayError(): void
    {
        $retry = new RetryPolicy();
        $this->assertFalse($retry->shouldRetry(
            'POST',
            ['kind' => 'gateway_error', 'code' => 'TARGET_CONNECT_FAILED'],
            1,
            3,
            false,
            false
        ));
        $this->assertTrue($retry->shouldRetry(
            'POST',
            ['kind' => 'gateway_error', 'code' => 'TARGET_CONNECT_FAILED'],
            1,
            3,
            true,
            false
        ));
    }
}
