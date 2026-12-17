<?php

declare(strict_types=1);

namespace SpiderProxy\Tests\Contract;

require_once __DIR__ . '/../../../../tests/contract/retry/test-php.php';

/**
 * Discovers the shared contract test class for PHPUnit (which maps test file
 * names to class names); the canonical test lives in tests/contract/retry/test-php.php.
 */
final class RetryContractTest extends \SpiderProxy\ContractTests\RetryVectors\RetryContractTest
{
}
