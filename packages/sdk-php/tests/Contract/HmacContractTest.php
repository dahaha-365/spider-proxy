<?php

declare(strict_types=1);

namespace SpiderProxy\Tests\Contract;

require_once __DIR__ . '/../../../../tests/contract/hmac/test-php.php';

/**
 * Discovers the shared contract test class for PHPUnit (which maps test file
 * names to class names); the canonical test lives in tests/contract/hmac/test-php.php.
 */
final class HmacContractTest extends \SpiderProxy\ContractTests\HmacVectors\HmacContractTest
{
}
