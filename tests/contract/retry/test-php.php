<?php

declare(strict_types=1);

namespace SpiderProxy\ContractTests\RetryVectors;

use PHPUnit\Framework\TestCase;
use SpiderProxy\Retry\RetryPolicy;

/**
 * Contract test: shared retry decision table and backoff cases
 * (packages/protocol/test-vectors/retry.json).
 */
class RetryContractTest extends TestCase
{
    /** @var array<string, mixed> */
    private array $vectors;

    protected function setUp(): void
    {
        $path = __DIR__ . '/../../../packages/protocol/test-vectors/retry.json';
        $raw = file_get_contents($path);
        $this->assertNotFalse($raw, 'Unable to read ' . $path);
        $this->vectors = json_decode($raw, true, 512, JSON_THROW_ON_ERROR);
        $this->assertSame(1, $this->vectors['version']);
    }

    public function testSharedDecisionTable(): void
    {
        $policy = RetryPolicy::fromArray($this->vectors['config']);
        $this->assertNotEmpty($this->vectors['cases']);

        foreach ($this->vectors['cases'] as $case) {
            $actual = $policy->shouldRetry(
                (string) $case['method'],
                $case['outcome'],
                (int) $case['attempt'],
                (int) $case['maxAttempts'],
                (bool) $case['idempotent'],
                (bool) $case['deadlineExceeded']
            );
            $this->assertSame((bool) $case['expected'], $actual, 'retry case ' . (string) $case['id']);
        }
    }

    public function testSharedBackoffCases(): void
    {
        $this->assertNotEmpty($this->vectors['backoffCases']);

        foreach ($this->vectors['backoffCases'] as $case) {
            $policy = new RetryPolicy([
                'jitter' => (bool) $case['jitter'],
                'backoffBaseMs' => (int) $case['backoffBaseMs'],
                'backoffMaxMs' => (int) $case['backoffMaxMs'],
            ]);
            $rngValue = (float) $case['rng'];
            $delay = $policy->computeBackoffMs(
                (int) $case['attempt'],
                static function () use ($rngValue): float {
                    return $rngValue;
                }
            );
            $this->assertSame((int) $case['expectedMs'], $delay, 'backoff case ' . (string) $case['id']);
        }
    }

    public function testDefaultConfigMatchesVectorConfig(): void
    {
        $defaults = new RetryPolicy();
        $config = $this->vectors['config'];
        $this->assertSame($config['retryableMethods'], $defaults->retryableMethods());
        $this->assertSame($config['retryableStatuses'], $defaults->retryableStatuses());
        $this->assertSame((int) $config['maxAttempts'], $defaults->maxAttempts());
        $this->assertSame((int) $config['backoffBaseMs'], $defaults->backoffBaseMs());
        $this->assertSame((int) $config['backoffMaxMs'], $defaults->backoffMaxMs());
        $this->assertSame((bool) $config['jitter'], $defaults->jitter());
    }
}
