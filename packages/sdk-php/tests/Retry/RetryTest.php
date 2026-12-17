<?php

declare(strict_types=1);

namespace SpiderProxy\Tests\Retry;

use PHPUnit\Framework\TestCase;
use SpiderProxy\Retry\RetryPolicy;
use SpiderProxy\Tests\Support\VectorFiles;

final class RetryTest extends TestCase
{
    public function testSharedDecisionCases(): void
    {
        $vectors = VectorFiles::json('packages/protocol/test-vectors/retry.json');
        $policy = RetryPolicy::fromArray($vectors['config']);
        foreach ($vectors['cases'] as $case) {
            $actual = $policy->shouldRetry(
                (string) $case['method'],
                $case['outcome'],
                (int) $case['attempt'],
                (int) $case['maxAttempts'],
                (bool) $case['idempotent'],
                (bool) $case['deadlineExceeded']
            );
            $this->assertSame((bool) $case['expected'], $actual, (string) $case['id']);
        }
    }

    public function testSharedBackoffCases(): void
    {
        $vectors = VectorFiles::json('packages/protocol/test-vectors/retry.json');
        foreach ($vectors['backoffCases'] as $case) {
            $policy = new RetryPolicy([
                'jitter' => (bool) $case['jitter'],
                'backoffBaseMs' => (int) $case['backoffBaseMs'],
                'backoffMaxMs' => (int) $case['backoffMaxMs'],
            ]);
            $rngValue = (float) $case['rng'];
            $delay = $policy->computeBackoffMs((int) $case['attempt'], static function () use ($rngValue): float {
                return $rngValue;
            });
            $this->assertSame((int) $case['expectedMs'], $delay, (string) $case['id']);
        }
    }

    public function testSuccessOutcomeNeverRetries(): void
    {
        $policy = new RetryPolicy();
        $this->assertFalse($policy->shouldRetry('GET', ['kind' => 'success', 'status' => 200], 1, 3, false, false));
        $this->assertFalse($policy->shouldRetry('GET', ['kind' => 'success', 'status' => 200], 1, 3, true, false));
    }

    public function testJitterStaysWithinBoundsAndUsesRng(): void
    {
        $policy = new RetryPolicy(['jitter' => true, 'backoffBaseMs' => 200, 'backoffMaxMs' => 3000]);
        $seen = [];
        foreach ([0.0, 0.25, 0.5, 0.999999] as $sample) {
            $delay = $policy->computeBackoffMs(2, static function () use ($sample): float {
                return $sample;
            });
            $this->assertGreaterThanOrEqual(0, $delay);
            $this->assertLessThan(400, $delay);
            $seen[] = $delay;
        }
        $this->assertSame([0, 100, 200, 399], $seen);
    }

    public function testRetryableMethodsAreUppercased(): void
    {
        $policy = new RetryPolicy(['retryableMethods' => ['get', 'Head']]);
        $this->assertTrue($policy->secureReplay('GET'));
        $this->assertTrue($policy->secureReplay('head'));
        $this->assertFalse($policy->secureReplay('POST'));
        $this->assertTrue($policy->secureReplay('POST', true));
    }
}
