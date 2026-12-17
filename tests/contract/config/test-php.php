<?php

declare(strict_types=1);

namespace SpiderProxy\ContractTests\ConfigNormalization;

use PHPUnit\Framework\TestCase;
use SpiderProxy\Config;

/**
 * Contract test: configuration normalisation against tests/fixtures/config
 * and tests/fixtures/config/expected.json.
 */
class ConfigContractTest extends TestCase
{
    public function testFixtureNormalisationMatchesExpectedJson(): void
    {
        $dir = __DIR__ . '/../../../tests/fixtures/config';
        $config = Config::fromFile($dir . '/spider-proxy.yaml');
        $normalized = $config->normalized();

        $rawExpected = file_get_contents($dir . '/expected.json');
        $this->assertNotFalse($rawExpected);
        $expected = json_decode($rawExpected, true, 512, JSON_THROW_ON_ERROR);

        $this->assertSame($expected, $normalized);
    }

    public function testRelativeFilesAreResolvedAgainstConfigDirectory(): void
    {
        $dir = __DIR__ . '/../../../tests/fixtures/config';
        $config = Config::fromFile($dir . '/spider-proxy.yaml');
        $nodesPath = $config->nodesFilePath();
        $policiesPath = $config->policiesFilePath();
        $this->assertNotNull($nodesPath);
        $this->assertNotNull($policiesPath);
        $this->assertFileExists($nodesPath);
        $this->assertFileExists($policiesPath);
        $this->assertSame('test-a', $config->nodeObjects()[0]->id);
        $this->assertCount(2, $config->policyObjects());
        $this->assertSame(1, $config->policyVersion());
    }

    public function testFixturesMatchExpectedSummary(): void
    {
        $dir = __DIR__ . '/../../../tests/fixtures/config';
        $normalized = Config::fromFile($dir . '/spider-proxy.yaml')->normalized();
        $expected = json_decode((string) file_get_contents($dir . '/expected.json'), true, 512, JSON_THROW_ON_ERROR);

        $this->assertSame($expected['config']['client']['timeoutMs'], $normalized['config']['client']['timeoutMs']);
        $this->assertSame($expected['config']['retry']['maxAttempts'], $normalized['config']['retry']['maxAttempts']);
        $this->assertSame($expected['policyDefaults'], $normalized['policyDefaults']);
        $this->assertSame($expected['policies'], $normalized['policies']);
        $this->assertSame($expected['nodes'], $normalized['nodes']);
    }
}
