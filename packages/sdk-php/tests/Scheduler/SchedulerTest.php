<?php

declare(strict_types=1);

namespace SpiderProxy\Tests\Scheduler;

use PHPUnit\Framework\TestCase;
use SpiderProxy\Exception\ConfigError;
use SpiderProxy\Exception\NoHealthyNodesError;
use SpiderProxy\Models\NodeMetrics;
use SpiderProxy\Models\NodeState;
use SpiderProxy\Models\Policy;
use SpiderProxy\Models\PolicyDefaults;
use SpiderProxy\Models\ProxyNode;
use SpiderProxy\Models\SchedulerConfig;
use SpiderProxy\Policy\PolicyResolver;
use SpiderProxy\Registry\NodeRegistry;
use SpiderProxy\Scheduler\Scheduler as NodeScheduler;
use SpiderProxy\Tests\Support\SequenceRng;
use SpiderProxy\Tests\Support\VectorFiles;

final class SchedulerTest extends TestCase
{
    public function testSharedSchedulerVectors(): void
    {
        $vectors = VectorFiles::json('packages/protocol/test-vectors/scheduler.json');
        $this->assertSame(1, $vectors['version']);

        foreach ($vectors['cases'] as $case) {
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
                $this->fail('Unknown scheduler vector kind ' . $kind);
            }
        }
    }

    public function testAllNodesFailedThrowsNoHealthyNodesError(): void
    {
        $registry = new NodeRegistry();
        $registry->add(new ProxyNode('a', 'us-east-1', 'https://a.example.test'));
        $config = new SchedulerConfig(cooldownMs: 1000);
        $scheduler = new NodeScheduler($registry, $config);
        $metrics = $registry->metricsFor('a');
        for ($i = 0; $i < 3; $i++) {
            $metrics->recordFailure(1000 + $i, $config);
        }
        $this->assertSame(NodeState::Open, $metrics->state);
        $this->expectException(NoHealthyNodesError::class);
        $scheduler->select('auto', ['now' => 2000]);
    }

    public function testRoundRobinSkipsIneligibleNodes(): void
    {
        $registry = new NodeRegistry();
        $registry->add(new ProxyNode('a', null, 'https://a.example.test'));
        $registry->add(new ProxyNode('b', null, 'https://b.example.test'));
        $registry->add(new ProxyNode('c', null, 'https://c.example.test', false));
        $scheduler = new NodeScheduler($registry, SchedulerConfig::defaults());

        $this->assertSame('a', $scheduler->select('round_robin', ['now' => 0])->id);
        $this->assertSame('b', $scheduler->select('round_robin', ['now' => 0])->id);
        $this->assertSame('a', $scheduler->select('round_robin', ['now' => 0])->id);
    }

    public function testWeightZeroNodeIsNeverEligible(): void
    {
        $registry = new NodeRegistry();
        $registry->add(new ProxyNode('a', null, 'https://a.example.test', true, 0));
        $registry->add(new ProxyNode('b', null, 'https://b.example.test', true, 10));
        $scheduler = new NodeScheduler($registry, SchedulerConfig::defaults());
        $ids = array_map(static fn (ProxyNode $n): string => $n->id, $scheduler->candidates(null, [], null, 0));
        $this->assertSame(['b'], $ids);
    }

    public function testOpenNodeBecomesHalfOpenAfterCooldown(): void
    {
        $registry = new NodeRegistry();
        $registry->add(new ProxyNode('a', null, 'https://a.example.test'));
        $config = new SchedulerConfig(cooldownMs: 1000);
        $scheduler = new NodeScheduler($registry, $config);
        $metrics = $registry->metricsFor('a');
        $metrics->recordFailure(500, $config);
        $metrics->recordFailure(500, $config);
        $metrics->recordFailure(500, $config);
        $this->assertSame(NodeState::Open, $metrics->state);
        $this->assertSame(1500, $metrics->cooldownUntil);

        $this->assertSame([], $scheduler->candidates(null, [], null, 1499));
        $candidates = $scheduler->candidates(null, [], null, 1500);
        $this->assertCount(1, $candidates);
        $this->assertSame(NodeState::HalfOpen, $metrics->state);

        // A failed half-open probe always re-opens the circuit.
        $metrics->recordFailure(1600, $config);
        $this->assertSame(NodeState::Open, $metrics->state);
        $this->assertSame(2600, $metrics->cooldownUntil);
    }

    public function testExcludeFallsBackToFailedNodeWhenNoAlternative(): void
    {
        $registry = new NodeRegistry();
        $registry->add(new ProxyNode('a', 'us-east-1', 'https://a.example.test'));
        $scheduler = new NodeScheduler($registry, SchedulerConfig::defaults());
        $picked = $scheduler->select('auto', ['exclude' => 'a', 'now' => 0]);
        $this->assertSame('a', $picked->id);
    }

    public function testExcludeAvoidsFailedNodeWhenAlternativeExists(): void
    {
        $registry = new NodeRegistry();
        $registry->add(new ProxyNode('a', 'us-east-1', 'https://a.example.test'));
        $registry->add(new ProxyNode('b', 'us-west-2', 'https://b.example.test'));
        $scheduler = new NodeScheduler($registry, SchedulerConfig::defaults());
        $picked = $scheduler->select('auto', ['exclude' => 'a', 'now' => 0]);
        $this->assertSame('b', $picked->id);
    }

    public function testAffinityRemapsWhenMappedNodeBecomesOpen(): void
    {
        $registry = new NodeRegistry();
        $registry->add(new ProxyNode('a', null, 'https://a.example.test'));
        $registry->add(new ProxyNode('b', null, 'https://b.example.test'));
        $registry->add(new ProxyNode('c', null, 'https://c.example.test'));
        $config = SchedulerConfig::defaults();
        $scheduler = new NodeScheduler($registry, $config);
        $options = [
            'affinity' => true,
            'sessionKey' => 'sess-1',
            'hostname' => 'example.com',
            'policyVersion' => 1,
            'now' => 0,
        ];
        $first = $scheduler->select('round_robin', $options);
        $this->assertSame('a', $first->id);

        $metrics = $registry->metricsFor('a');
        $metrics->recordFailure(1, $config);
        $metrics->recordFailure(1, $config);
        $metrics->recordFailure(1, $config);
        // a is open now: candidates are [b, c]; bucket 1 maps to c.
        $remapped = $scheduler->select('round_robin', $options);
        $this->assertSame('c', $remapped->id);
        $bucket = NodeScheduler::affinityBucket('sess-1', 'example.com', 1, 2);
        $this->assertSame(1, $bucket['bucket']);
    }

    public function testUnknownStrategyThrowsConfigError(): void
    {
        $registry = new NodeRegistry();
        $registry->add(new ProxyNode('a', null, 'https://a.example.test'));
        $scheduler = new NodeScheduler($registry, SchedulerConfig::defaults());
        $this->expectException(ConfigError::class);
        $scheduler->select('fastest', ['now' => 0]);
    }

    public function testScoreClampsWeightAtOneHundred(): void
    {
        $config = SchedulerConfig::defaults();
        $metrics = NodeMetrics::fromArray('a', [
            'requests' => 10,
            'successes' => 9,
            'failures' => 1,
            'latencyEwmaMs' => 200,
            'consecutiveSuccesses' => 5,
        ]);
        $normalized = $metrics->score(100, $config);
        $clamped = $metrics->score(1000, $config);
        $this->assertEqualsWithDelta($normalized, $clamped, 1e-12);
        $this->assertEqualsWithDelta(0.870619225923, $normalized, 1e-9);
    }

    public function testPrefixHostDoesNotMatchSuffixPolicy(): void
    {
        $defaults = new PolicyDefaults('auto', 25000, 2, false);
        $resolver = new PolicyResolver(1, $defaults, [
            new Policy('example.com', 'suffix', 'auto', 25000, 2, false, []),
        ]);
        $this->assertNull($resolver->matchHost('notexample.com'));
        $this->assertNotNull($resolver->matchHost('example.com'));
        $this->assertNotNull($resolver->matchHost('a.example.com'));
        $this->assertNotNull($resolver->matchHost('A.EXAMPLE.COM.'));
    }

    public function testExactPolicyTakesPrecedenceOverLongerSuffix(): void
    {
        $defaults = new PolicyDefaults('auto', 25000, 2, false);
        $resolver = new PolicyResolver(1, $defaults, [
            new Policy('sub.example.com', 'suffix', 'auto', 25000, 2, false, []),
            new Policy('sub.example.com', 'exact', 'auto', 25000, 2, false, []),
        ]);
        $matched = $resolver->matchHost('sub.example.com');
        $this->assertNotNull($matched);
        $this->assertSame('exact', $matched->match);
    }

    /**
     * @param array<string, mixed> $case
     */
    private function runBasicCase(array $case): void
    {
        $id = (string) $case['id'];
        $strategy = (string) $case['strategy'];
        $registry = $this->buildRegistry($case['nodes']);
        $scheduler = new NodeScheduler($registry, SchedulerConfig::defaults());

        if (isset($case['expected']) && is_array($case['expected'])) {
            foreach ($case['expected'] as $index => $expectedId) {
                $picked = $scheduler->select($strategy);
                $this->assertSame((string) $expectedId, $picked->id, $id . ' selection #' . $index);
            }
        }
        if (isset($case['expectedEligible']) && is_array($case['expectedEligible'])) {
            $actual = array_map(static fn (ProxyNode $n): string => $n->id, $scheduler->candidates());
            $this->assertSame($case['expectedEligible'], $actual, $id . ' expectedEligible');
        }
        if (isset($case['expectedProbabilities']) && is_array($case['expectedProbabilities'])) {
            $samples = 4000;
            $counts = [];
            foreach (array_keys($case['expectedProbabilities']) as $nodeId) {
                $counts[(string) $nodeId] = 0;
            }
            for ($i = 0; $i < $samples; $i++) {
                $rng = new SequenceRng([($i + 0.5) / $samples]);
                $probe = new NodeScheduler($registry, SchedulerConfig::defaults(), $rng);
                $picked = $probe->select($strategy);
                $counts[$picked->id] = ($counts[$picked->id] ?? 0) + 1;
            }
            foreach ($case['expectedProbabilities'] as $nodeId => $expectedProbability) {
                $this->assertEqualsWithDelta(
                    (float) $expectedProbability,
                    $counts[(string) $nodeId] / $samples,
                    0.01,
                    $id . ' probability ' . (string) $nodeId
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
        $rngValues = isset($case['rngValues']) && is_array($case['rngValues']) ? $case['rngValues'] : [];
        $rng = new SequenceRng($rngValues);

        $config = SchedulerConfig::defaults();
        if (isset($case['minSamples'])) {
            $config = SchedulerConfig::fromArray(['minSamples' => (int) $case['minSamples']]);
        }
        $scheduler = new NodeScheduler($this->buildRegistry($case['nodes']), $config, $rng);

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
        $scheduler = new NodeScheduler($this->buildRegistry($case['nodes']), SchedulerConfig::defaults());
        $options = [
            'affinity' => true,
            'sessionKey' => $sessionKey,
            'hostname' => $domain,
            'policyVersion' => $policyVersion,
            'now' => 0,
        ];
        $picked = $scheduler->select((string) $case['strategy'], $options);
        $this->assertSame((string) $case['expected'], $picked->id, $id . ' affinity pick');
        $candidates = $scheduler->candidates(null, [], null, 0);
        $bucket = NodeScheduler::affinityBucket($sessionKey, $domain, $policyVersion, count($candidates));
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
            $this->assertSame($sub['expected'], $actual, $id . ' case #' . $index);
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
                $this->fail($id . ' unknown op ' . $op);
            }
            if (isset($step['expectedState'])) {
                $this->assertSame((string) $step['expectedState'], $metrics->state->value, $id . ' step #' . $index);
            }
        }
        $expected = $case['finalMetrics'];
        $this->assertSame((int) $expected['requests'], $metrics->requests, $id);
        $this->assertSame((int) $expected['successes'], $metrics->successes, $id);
        $this->assertSame((int) $expected['failures'], $metrics->failures, $id);
        $this->assertSame((int) $expected['consecutiveFailures'], $metrics->consecutiveFailures, $id);
        $this->assertSame((int) $expected['consecutiveSuccesses'], $metrics->consecutiveSuccesses, $id);
        $this->assertSame((string) $expected['state'], $metrics->state->value, $id);
        $this->assertEqualsWithDelta((float) $expected['latencyEwmaMs'], $metrics->latencyEwmaMs, 1e-9, $id);
        $this->assertEqualsWithDelta((float) $expected['successRate'], $metrics->successRate(), 1e-9, $id);
    }

    /**
     * @param array<string, mixed> $case
     */
    private function runScoringCase(array $case): void
    {
        $id = (string) $case['id'];
        $config = SchedulerConfig::fromArray($case['config']);
        $registry = $this->buildRegistry($case['nodes']);
        $scheduler = new NodeScheduler($registry, $config, new SequenceRng([0.0]));
        foreach ($case['nodes'] as $nodeData) {
            $nodeId = (string) $nodeData['id'];
            $score = $registry->metricsFor($nodeId)->score($nodeData['weight'] ?? 100, $config);
            if (isset($case['expectedScores'][$nodeId])) {
                $this->assertEqualsWithDelta((float) $case['expectedScores'][$nodeId], $score, 1e-9, $id . ' ' . $nodeId);
            }
        }
        $eligible = array_map(static fn (ProxyNode $n): string => $n->id, $scheduler->candidates(null, [], null, 0));
        $this->assertSame($case['expectedEligible'], $eligible, $id);
        $this->assertSame((string) $case['expectedAuto'], $scheduler->select('auto', ['now' => 0])->id, $id);
        $this->assertSame((string) $case['expectedLowestLatency'], $scheduler->select('lowest_latency', ['now' => 0])->id, $id);
        $this->assertSame((string) $case['expectedHighestSuccessRate'], $scheduler->select('highest_success_rate', ['now' => 0])->id, $id);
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
            $registry->add(new ProxyNode(
                $nodeId,
                isset($nodeData['region']) && is_string($nodeData['region']) ? $nodeData['region'] : null,
                'https://' . $nodeId . '.example.test',
                !array_key_exists('enabled', $nodeData) || (bool) $nodeData['enabled'],
                100
            ));
            $registry->seedMetrics($nodeId, NodeMetrics::fromArray($nodeId, [
                'state' => $nodeData['state'] ?? 'healthy',
                'cooldownUntil' => $nodeData['cooldownUntil'] ?? null,
            ]));
            $now = isset($nodeData['now']) ? (int) $nodeData['now'] : 0;
            if ($now > $maxNow) {
                $maxNow = $now;
            }
        }
        $scheduler = new NodeScheduler($registry, SchedulerConfig::defaults());
        $scheduler->refresh($maxNow);
        foreach ($case['requestCases'] as $index => $requestCase) {
            $region = isset($requestCase['region']) && is_string($requestCase['region']) ? $requestCase['region'] : null;
            $preferred = isset($requestCase['preferredRegions']) && is_array($requestCase['preferredRegions'])
                ? array_values($requestCase['preferredRegions'])
                : [];
            $candidates = $scheduler->candidates($region, $preferred, null, $maxNow);
            $ids = array_map(static fn (ProxyNode $n): string => $n->id, $candidates);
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
            $registry->add(new ProxyNode(
                $nodeId,
                isset($nodeData['region']) && is_string($nodeData['region']) ? $nodeData['region'] : null,
                isset($nodeData['endpoint']) && is_string($nodeData['endpoint'])
                    ? $nodeData['endpoint']
                    : 'https://' . $nodeId . '.example.test',
                !array_key_exists('enabled', $nodeData) || (bool) $nodeData['enabled'],
                $weight
            ));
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
