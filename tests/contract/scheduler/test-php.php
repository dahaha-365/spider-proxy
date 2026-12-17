<?php

declare(strict_types=1);

namespace SpiderProxy\ContractTests\SchedulerVectors;

use PHPUnit\Framework\TestCase;
use SpiderProxy\Models\NodeMetrics;
use SpiderProxy\Models\NodeState;
use SpiderProxy\Models\Policy;
use SpiderProxy\Models\PolicyDefaults;
use SpiderProxy\Models\ProxyNode;
use SpiderProxy\Models\SchedulerConfig;
use SpiderProxy\Policy\PolicyResolver;
use SpiderProxy\Registry\NodeRegistry;
use SpiderProxy\Scheduler\Scheduler;

/**
 * Contract test: all shared scheduler vectors
 * (packages/protocol/test-vectors/scheduler.json).
 */
class SchedulerContractTest extends TestCase
{
    /** @var array<string, mixed> */
    private array $vectors;

    protected function setUp(): void
    {
        $path = __DIR__ . '/../../../packages/protocol/test-vectors/scheduler.json';
        $raw = file_get_contents($path);
        $this->assertNotFalse($raw, 'Unable to read ' . $path);
        $this->vectors = json_decode($raw, true, 512, JSON_THROW_ON_ERROR);
        $this->assertSame(1, $this->vectors['version']);
    }

    public function testSharedSchedulerVectors(): void
    {
        $count = 0;
        foreach ($this->vectors['cases'] as $case) {
            $kind = isset($case['kind']) ? (string) $case['kind'] : 'basic';
            if ($kind === 'basic') {
                $this->runBasicCase($case);
            } elseif ($kind === 'selection') {
                $this->runSelectionCase($case);
            } elseif ($kind === 'affinity' || $kind === 'affinity_remap') {
                $this->runAffinityCase($case);
            } elseif ($kind === 'policy_match') {
                $this->runPolicyMatchCase($case);
            } elseif ($kind === 'health') {
                $this->runHealthCase($case);
            } elseif ($kind === 'scoring') {
                $this->runScoringCase($case);
            } elseif ($kind === 'eligibility') {
                $this->runEligibilityCase($case);
            } else {
                $this->fail('Unknown scheduler vector kind "' . $kind . '" in ' . (string) $case['id']);
            }
            $count++;
        }
        $this->assertGreaterThanOrEqual(11, $count);
    }

    /**
     * @param array<string, mixed> $case
     */
    private function runBasicCase(array $case): void
    {
        $id = (string) $case['id'];
        $strategy = (string) $case['strategy'];
        $registry = $this->buildRegistry($case['nodes']);
        $scheduler = new Scheduler($registry, SchedulerConfig::defaults());

        if (isset($case['expected']) && is_array($case['expected'])) {
            foreach ($case['expected'] as $index => $expectedId) {
                $picked = $scheduler->select($strategy);
                $this->assertSame((string) $expectedId, $picked->id, $id . ' selection #' . $index);
            }
        }

        if (isset($case['expectedEligible']) && is_array($case['expectedEligible'])) {
            $actual = array_map(static fn (ProxyNode $node): string => $node->id, $scheduler->candidates());
            $this->assertSame($case['expectedEligible'], $actual, $id . ' expectedEligible');
        }

        if (isset($case['expectedProbabilities']) && is_array($case['expectedProbabilities'])) {
            $samples = 4000;
            $counts = [];
            foreach (array_keys($case['expectedProbabilities']) as $nodeId) {
                $counts[(string) $nodeId] = 0;
            }
            for ($i = 0; $i < $samples; $i++) {
                $sample = ($i + 0.5) / $samples;
                $rng = static function () use ($sample): float {
                    return $sample;
                };
                $probe = new Scheduler($registry, SchedulerConfig::defaults(), $rng);
                $picked = $probe->select($strategy);
                $counts[$picked->id] = ($counts[$picked->id] ?? 0) + 1;
            }
            foreach ($case['expectedProbabilities'] as $nodeId => $expectedProbability) {
                $actualProbability = $counts[(string) $nodeId] / $samples;
                $this->assertEqualsWithDelta(
                    (float) $expectedProbability,
                    $actualProbability,
                    0.01,
                    $id . ' probability for ' . (string) $nodeId
                );
            }
        }
    }

    /**
     * @param array<string, mixed> $case
     */
    private function runSelectionCase(array $case): void
    {
        $id = (string) $case['id'];
        $strategy = (string) $case['strategy'];
        $rngValues = isset($case['rngValues']) && is_array($case['rngValues']) ? array_values($case['rngValues']) : [];
        $index = 0;
        $rng = static function () use (&$index, $rngValues): float {
            if (count($rngValues) === 0) {
                return 0.0;
            }
            $value = (float) $rngValues[$index % count($rngValues)];
            $index++;
            return $value;
        };

        $config = SchedulerConfig::defaults();
        if (isset($case['minSamples'])) {
            $config = SchedulerConfig::fromArray(['minSamples' => (int) $case['minSamples']]);
        }
        $scheduler = new Scheduler($this->buildRegistry($case['nodes']), $config, $rng);

        $expected = $case['expected'];
        if (is_array($expected)) {
            foreach ($expected as $position => $expectedId) {
                $picked = $scheduler->select($strategy);
                $this->assertSame((string) $expectedId, $picked->id, $id . ' selection #' . $position);
            }
        } else {
            $picked = $scheduler->select($strategy);
            $this->assertSame((string) $expected, $picked->id, $id . ' selection');
        }
    }

    /**
     * @param array<string, mixed> $case
     */
    private function runAffinityCase(array $case): void
    {
        $id = (string) $case['id'];
        $sessionKey = (string) $case['sessionKey'];
        $domain = (string) $case['domain'];
        $policyVersion = (int) $case['policyVersion'];
        $strategy = (string) $case['strategy'];

        $scheduler = new Scheduler($this->buildRegistry($case['nodes']), SchedulerConfig::defaults());
        $picked = $scheduler->select($strategy, [
            'affinity' => true,
            'sessionKey' => $sessionKey,
            'hostname' => $domain,
            'policyVersion' => $policyVersion,
            'now' => 0,
        ]);
        $this->assertSame((string) $case['expected'], $picked->id, $id . ' affinity pick');

        $candidates = $scheduler->candidates(null, [], null, 0);
        $bucket = Scheduler::affinityBucket($sessionKey, $domain, $policyVersion, count($candidates));
        $this->assertSame((int) $case['expectedBucket'], $bucket['bucket'], $id . ' expectedBucket');
    }

    /**
     * @param array<string, mixed> $case
     */
    private function runPolicyMatchCase(array $case): void
    {
        $id = (string) $case['id'];
        $defaults = new PolicyDefaults('auto', 25000, 2, false);
        $policies = [];
        foreach ($case['policies'] as $entry) {
            $policies[] = Policy::fromArray($entry, $defaults);
        }
        $resolver = new PolicyResolver(1, $defaults, $policies);

        foreach ($case['cases'] as $index => $sub) {
            $hostname = (string) $sub['hostname'];
            $matched = $resolver->matchHost($hostname);
            $actual = $matched !== null ? $matched->domain : null;
            $this->assertSame($sub['expected'], $actual, $id . ' case #' . $index . ' host ' . $hostname);
        }
    }

    /**
     * @param array<string, mixed> $case
     */
    private function runHealthCase(array $case): void
    {
        $id = (string) $case['id'];
        $config = SchedulerConfig::fromArray($case['config']);
        $metrics = new NodeMetrics('n', NodeState::Healthy);

        foreach ($case['steps'] as $index => $step) {
            $op = (string) $step['op'];
            $now = (int) $step['now'];
            if ($op === 'success') {
                $metrics->recordSuccess((float) $step['latencyMs'], $now, $config);
            } elseif ($op === 'failure') {
                $metrics->recordFailure($now, $config);
            } elseif ($op === 'refresh') {
                $metrics->refresh($now);
            } else {
                $this->fail($id . ': unknown health step op "' . $op . '"');
            }
            if (isset($step['expectedState'])) {
                $this->assertSame((string) $step['expectedState'], $metrics->state->value, $id . ' step #' . $index);
            }
        }

        $expected = $case['finalMetrics'];
        $this->assertSame((int) $expected['requests'], $metrics->requests, $id . ' requests');
        $this->assertSame((int) $expected['successes'], $metrics->successes, $id . ' successes');
        $this->assertSame((int) $expected['failures'], $metrics->failures, $id . ' failures');
        $this->assertSame((int) $expected['consecutiveFailures'], $metrics->consecutiveFailures, $id . ' consecutiveFailures');
        $this->assertSame((int) $expected['consecutiveSuccesses'], $metrics->consecutiveSuccesses, $id . ' consecutiveSuccesses');
        $this->assertSame((string) $expected['state'], $metrics->state->value, $id . ' final state');
        $this->assertEqualsWithDelta((float) $expected['latencyEwmaMs'], $metrics->latencyEwmaMs, 1e-9, $id . ' latencyEwmaMs');
        $this->assertEqualsWithDelta((float) $expected['successRate'], $metrics->successRate(), 1e-9, $id . ' successRate');
    }

    /**
     * @param array<string, mixed> $case
     */
    private function runScoringCase(array $case): void
    {
        $id = (string) $case['id'];
        $config = SchedulerConfig::fromArray($case['config']);
        $registry = $this->buildRegistry($case['nodes']);
        $scheduler = new Scheduler($registry, $config, static function (): float {
            return 0.0;
        });

        foreach ($case['nodes'] as $nodeData) {
            $nodeId = (string) $nodeData['id'];
            $weight = $nodeData['weight'] ?? 100;
            $score = $registry->metricsFor($nodeId)->score($weight, $config);
            if (isset($case['expectedScores'][$nodeId])) {
                $this->assertEqualsWithDelta(
                    (float) $case['expectedScores'][$nodeId],
                    $score,
                    1e-9,
                    $id . ' score ' . $nodeId
                );
            }
        }

        $eligible = array_map(
            static fn (ProxyNode $node): string => $node->id,
            $scheduler->candidates(null, [], null, 0)
        );
        $this->assertSame($case['expectedEligible'], $eligible, $id . ' expectedEligible');

        $auto = $scheduler->select('auto', ['now' => 0]);
        $this->assertSame((string) $case['expectedAuto'], $auto->id, $id . ' expectedAuto');

        $lowest = $scheduler->select('lowest_latency', ['now' => 0]);
        $this->assertSame((string) $case['expectedLowestLatency'], $lowest->id, $id . ' expectedLowestLatency');

        $highest = $scheduler->select('highest_success_rate', ['now' => 0]);
        $this->assertSame((string) $case['expectedHighestSuccessRate'], $highest->id, $id . ' expectedHighestSuccessRate');
    }

    /**
     * @param array<string, mixed> $case
     */
    private function runEligibilityCase(array $case): void
    {
        $id = (string) $case['id'];
        $registry = new NodeRegistry();
        $maxNow = 0;

        foreach ($case['nodes'] as $nodeData) {
            $nodeId = (string) $nodeData['id'];
            $node = new ProxyNode(
                $nodeId,
                isset($nodeData['region']) && is_string($nodeData['region']) ? $nodeData['region'] : null,
                'https://' . $nodeId . '.example.test',
                !array_key_exists('enabled', $nodeData) || (bool) $nodeData['enabled'],
                100
            );
            $registry->add($node);
            $registry->seedMetrics($nodeId, NodeMetrics::fromArray($nodeId, [
                'state' => $nodeData['state'] ?? 'healthy',
                'cooldownUntil' => $nodeData['cooldownUntil'] ?? null,
            ]));
            $now = isset($nodeData['now']) ? (int) $nodeData['now'] : 0;
            if ($now > $maxNow) {
                $maxNow = $now;
            }
        }

        $scheduler = new Scheduler($registry, SchedulerConfig::defaults());
        $scheduler->refresh($maxNow);

        foreach ($case['requestCases'] as $index => $requestCase) {
            $region = isset($requestCase['region']) && is_string($requestCase['region']) ? $requestCase['region'] : null;
            $preferred = isset($requestCase['preferredRegions']) && is_array($requestCase['preferredRegions'])
                ? array_values($requestCase['preferredRegions'])
                : [];
            $candidates = $scheduler->candidates($region, $preferred, null, $maxNow);
            $ids = array_map(static fn (ProxyNode $node): string => $node->id, $candidates);
            $this->assertSame($requestCase['expected'], $ids, $id . ' requestCase #' . $index);
        }
    }

    /**
     * @param array<int|string, mixed> $nodes
     */
    private function buildRegistry(array $nodes): NodeRegistry
    {
        $registry = new NodeRegistry();
        foreach ($nodes as $nodeData) {
            $nodeId = (string) $nodeData['id'];
            $weightRaw = $nodeData['weight'] ?? 100;
            $weight = is_float($weightRaw) ? $weightRaw : (int) $weightRaw;
            $node = new ProxyNode(
                $nodeId,
                isset($nodeData['region']) && is_string($nodeData['region']) ? $nodeData['region'] : null,
                isset($nodeData['endpoint']) && is_string($nodeData['endpoint'])
                    ? $nodeData['endpoint']
                    : 'https://' . $nodeId . '.example.test',
                !array_key_exists('enabled', $nodeData) || (bool) $nodeData['enabled'],
                $weight
            );
            $registry->add($node);
            if (isset($nodeData['metrics']) && is_array($nodeData['metrics'])) {
                $registry->seedMetrics($nodeId, NodeMetrics::fromArray($nodeId, $nodeData['metrics']));
            } elseif (self::hasInlineMetrics($nodeData)) {
                // Scoring vectors put metric fields directly on the node object.
                $registry->seedMetrics($nodeId, NodeMetrics::fromArray($nodeId, $nodeData));
            }
        }
        return $registry;
    }

    /**
     * @param array<string, mixed> $nodeData
     */
    private static function hasInlineMetrics(array $nodeData): bool
    {
        foreach (['requests', 'successes', 'failures', 'latencyEwmaMs', 'successRate', 'consecutiveFailures', 'consecutiveSuccesses', 'state', 'cooldownUntil'] as $key) {
            if (array_key_exists($key, $nodeData)) {
                return true;
            }
        }
        return false;
    }
}
