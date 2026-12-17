<?php

declare(strict_types=1);

namespace SpiderProxy\Tests\Config;

use PHPUnit\Framework\TestCase;
use SpiderProxy\Config as SpiderProxyConfig;
use SpiderProxy\Exception\ConfigError;
use SpiderProxy\Tests\Support\VectorFiles;

final class ConfigTest extends TestCase
{
    public function testFixtureNormalizationMatchesExpected(): void
    {
        $dir = VectorFiles::path('tests/fixtures/config');
        $normalized = SpiderProxyConfig::fromFile($dir . '/spider-proxy.yaml')->normalized();
        $expected = VectorFiles::json('tests/fixtures/config/expected.json');
        $this->assertSame($expected, $normalized);
    }

    public function testDefaultsWhenSectionsOmitted(): void
    {
        $config = SpiderProxyConfig::fromArray([
            'version' => 1,
            'auth' => ['keyId' => 'k1'],
            'nodes' => [
                ['id' => 'n1', 'endpoint' => 'https://n1.example.test'],
            ],
        ]);
        $normalized = $config->normalized();
        $main = $normalized['config'];

        $this->assertSame(25000, $main['client']['timeoutMs']);
        $this->assertSame(2, $main['client']['maxRetries']);
        $this->assertTrue($main['client']['strict']);
        $this->assertSame('auto', $main['client']['strategy']);
        $this->assertSame(20, $main['client']['concurrency']['maxGlobal']);
        $this->assertSame(5, $main['client']['concurrency']['maxPerNode']);
        $this->assertSame('SPIDER_PROXY_SECRET', $main['auth']['secretEnv']);
        $this->assertNull($main['auth']['secret']);
        $this->assertNull($main['nodesFile']);
        $this->assertNull($main['policiesFile']);
        $this->assertSame(5, $main['scheduler']['minSamples']);
        $this->assertSame(100, $main['scheduler']['sampleWindow']);
        $this->assertSame(0.5, $main['scheduler']['failureThreshold']);
        $this->assertSame(30000, $main['scheduler']['cooldownMs']);
        $this->assertSame(3, $main['scheduler']['recoverySuccesses']);
        $this->assertSame(1000, $main['scheduler']['targetLatencyMs']);
        $this->assertSame(0.2, $main['scheduler']['latencyAlpha']);
        $this->assertSame(1, $main['scheduler']['betaAlpha']);
        $this->assertSame(1, $main['scheduler']['betaBeta']);
        $this->assertSame(3, $main['scheduler']['openAfterConsecutiveFailures']);
        $this->assertFalse($main['health']['activeProbe']);
        $this->assertTrue($main['health']['passiveTracking']);
        $this->assertSame(['GET', 'HEAD', 'OPTIONS'], $main['retry']['retryableMethods']);
        $this->assertSame([408, 425, 429, 500, 502, 503, 504], $main['retry']['retryableStatuses']);
        $this->assertSame(3, $main['retry']['maxAttempts']);
        $this->assertSame(200, $main['retry']['backoffBaseMs']);
        $this->assertSame(3000, $main['retry']['backoffMaxMs']);
        $this->assertTrue($main['retry']['jitter']);
        $this->assertSame('INFO', $main['logging']['level']);
        $this->assertTrue($main['logging']['requestMetrics']);
        $this->assertFalse($main['logging']['sensitiveHeaders']);

        $this->assertSame([
            ['id' => 'n1', 'region' => null, 'endpoint' => 'https://n1.example.test', 'enabled' => true, 'weight' => 100],
        ], $normalized['nodes']);
        $this->assertSame([
            'strategy' => 'auto',
            'timeoutMs' => 25000,
            'maxRetries' => 2,
            'affinity' => false,
        ], $normalized['policyDefaults']);
        $this->assertSame([], $normalized['policies']);
    }

    public function testInlinePoliciesResolveAgainstDefaults(): void
    {
        $config = SpiderProxyConfig::fromArray([
            'version' => 1,
            'auth' => ['keyId' => 'k1'],
            'client' => ['strategy' => 'round_robin', 'timeoutMs' => 12000, 'maxRetries' => 4],
            'policyDefaults' => ['affinity' => true],
            'policies' => [
                ['domain' => 'example.com'],
                ['domain' => 'api.example.org', 'match' => 'exact', 'timeoutMs' => 6000, 'affinity' => false, 'preferredRegions' => ['us-east-1']],
            ],
        ]);
        $normalized = $config->normalized();
        $this->assertSame([
            'strategy' => 'round_robin',
            'timeoutMs' => 12000,
            'maxRetries' => 4,
            'affinity' => true,
        ], $normalized['policyDefaults']);
        $this->assertSame([
            'domain' => 'example.com',
            'match' => 'suffix',
            'strategy' => 'round_robin',
            'timeoutMs' => 12000,
            'maxRetries' => 4,
            'affinity' => true,
            'preferredRegions' => [],
        ], $normalized['policies'][0]);
        $this->assertSame('exact', $normalized['policies'][1]['match']);
        $this->assertSame(6000, $normalized['policies'][1]['timeoutMs']);
        $this->assertFalse($normalized['policies'][1]['affinity']);
        $this->assertSame(['us-east-1'], $normalized['policies'][1]['preferredRegions']);
    }

    public function testNodesFileRelativeToConfigFile(): void
    {
        $dir = VectorFiles::path('tests/fixtures/config');
        $config = SpiderProxyConfig::fromFile($dir . '/spider-proxy.yaml');
        $nodes = $config->nodeObjects();
        $this->assertCount(2, $nodes);
        $this->assertSame('test-a', $nodes[0]->id);
        $this->assertSame('https://a.example.test', $nodes[0]->endpoint);
        $this->assertTrue($nodes[0]->enabled);
        $this->assertSame(100, $nodes[0]->weight);
        $this->assertSame('test-b', $nodes[1]->id);
        $this->assertFalse($nodes[1]->enabled);
        $this->assertSame(50, $nodes[1]->weight);
        $this->assertSame(1, $config->policyVersion());
    }

    public function testSecretResolutionPrecedence(): void
    {
        $envName = 'SP_TEST_SECRET_CONFIG_TEST';
        putenv($envName . '=env-secret-value');
        try {
            $fromEnv = SpiderProxyConfig::fromArray([
                'version' => 1,
                'auth' => ['keyId' => 'k1', 'secretEnv' => $envName],
            ]);
            $this->assertSame('env-secret-value', $fromEnv->secret());

            $literal = SpiderProxyConfig::fromArray([
                'version' => 1,
                'auth' => ['keyId' => 'k1', 'secretEnv' => $envName, 'secret' => 'literal-secret'],
            ]);
            $this->assertSame('literal-secret', $literal->secret());

            $override = SpiderProxyConfig::fromArray(
                ['version' => 1, 'auth' => ['keyId' => 'k1', 'secret' => 'literal-secret']],
                ['secret' => 'override-secret']
            );
            $this->assertSame('override-secret', $override->secret());
            $this->assertSame('literal-secret', $override->normalized()['config']['auth']['secret']);
        } finally {
            putenv($envName);
        }
    }

    public function testMissingSecretIsNull(): void
    {
        $config = SpiderProxyConfig::fromArray([
            'version' => 1,
            'auth' => ['keyId' => 'k1', 'secretEnv' => 'SP_DEFINITELY_MISSING_ENV_VAR_XYZ'],
        ]);
        $this->assertNull($config->secret());
    }

    public function testVersionRequiredForFilesAndValidated(): void
    {
        $this->expectException(ConfigError::class);
        SpiderProxyConfig::fromArray(['auth' => ['keyId' => 'k1']], ['requireVersion' => true]);
    }

    public function testInvalidVersionThrows(): void
    {
        $this->expectException(ConfigError::class);
        SpiderProxyConfig::fromArray(['version' => 2, 'auth' => ['keyId' => 'k1']]);
    }

    public function testMissingKeyIdThrows(): void
    {
        $this->expectException(ConfigError::class);
        SpiderProxyConfig::fromArray(['version' => 1, 'auth' => []]);
    }

    public function testUnknownStrategyThrows(): void
    {
        $this->expectException(ConfigError::class);
        SpiderProxyConfig::fromArray([
            'version' => 1,
            'auth' => ['keyId' => 'k1'],
            'client' => ['strategy' => 'fastest'],
        ]);
    }

    public function testDuplicateNodeIdsThrow(): void
    {
        $this->expectException(ConfigError::class);
        SpiderProxyConfig::fromArray([
            'version' => 1,
            'auth' => ['keyId' => 'k1'],
            'nodes' => [
                ['id' => 'dup', 'endpoint' => 'https://a.example.test'],
                ['id' => 'dup', 'endpoint' => 'https://b.example.test'],
            ],
        ]);
    }

    public function testNodeWeightRangeValidated(): void
    {
        $this->expectException(ConfigError::class);
        SpiderProxyConfig::fromArray([
            'version' => 1,
            'auth' => ['keyId' => 'k1'],
            'nodes' => [
                ['id' => 'a', 'endpoint' => 'https://a.example.test', 'weight' => 1001],
            ],
        ]);
    }

    public function testNodeEndpointSchemeValidated(): void
    {
        $this->expectException(ConfigError::class);
        SpiderProxyConfig::fromArray([
            'version' => 1,
            'auth' => ['keyId' => 'k1'],
            'nodes' => [
                ['id' => 'a', 'endpoint' => 'ftp://a.example.test'],
            ],
        ]);
    }

    public function testUnknownConfigKeyInSectionThrows(): void
    {
        $this->expectException(ConfigError::class);
        SpiderProxyConfig::fromArray([
            'version' => 1,
            'auth' => ['keyId' => 'k1'],
            'client' => ['timeout' => 1000],
        ]);
    }

    public function testMissingConfigFileThrows(): void
    {
        $this->expectException(ConfigError::class);
        SpiderProxyConfig::fromFile('/nonexistent/spider-proxy-' . uniqid('', true) . '.yaml');
    }

    public function testInvalidPolicyMatchThrows(): void
    {
        $this->expectException(ConfigError::class);
        SpiderProxyConfig::fromArray([
            'version' => 1,
            'auth' => ['keyId' => 'k1'],
            'policies' => [
                ['domain' => 'example.com', 'match' => 'regex'],
            ],
        ]);
    }

    public function testInvalidRetryStatusThrows(): void
    {
        $this->expectException(ConfigError::class);
        SpiderProxyConfig::fromArray([
            'version' => 1,
            'auth' => ['keyId' => 'k1'],
            'retry' => ['retryableStatuses' => [42]],
        ]);
    }

    public function testInvalidTimeoutRangeThrows(): void
    {
        $this->expectException(ConfigError::class);
        SpiderProxyConfig::fromArray([
            'version' => 1,
            'auth' => ['keyId' => 'k1'],
            'client' => ['timeoutMs' => 50],
        ]);
    }
}
