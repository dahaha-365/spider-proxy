<?php

declare(strict_types=1);

namespace SpiderProxy\Scheduler;

use SpiderProxy\Exception\ConfigError;
use SpiderProxy\Exception\NoHealthyNodesError;
use SpiderProxy\Models\ProxyNode;
use SpiderProxy\Models\SchedulerConfig;
use SpiderProxy\Models\Strategy;
use SpiderProxy\Registry\NodeRegistry;

/**
 * Local node scheduler (scoring.md + health-state.md).
 *
 * Candidates are always ordered by id ascending (byte-wise) before every
 * selection strategy so results are deterministic across SDKs.
 */
final class Scheduler
{
    private NodeRegistry $registry;
    private SchedulerConfig $config;

    /** @var callable(): float */
    private $rng;

    /** @var callable(): int */
    private $clock;

    private int $roundRobinCursor = 0;

    /**
     * @param callable(): float|null $rng
     * @param callable(): int|null $clock returns epoch milliseconds
     */
    public function __construct(
        NodeRegistry $registry,
        ?SchedulerConfig $config = null,
        ?callable $rng = null,
        ?callable $clock = null
    ) {
        $this->registry = $registry;
        $this->config = $config ?? SchedulerConfig::defaults();
        $this->rng = $rng ?? static function (): float {
            return random_int(0, 1000000000) / 1000000001.0;
        };
        $this->clock = $clock ?? static function (): int {
            return (int) floor(microtime(true) * 1000);
        };
    }

    public function config(): SchedulerConfig
    {
        return $this->config;
    }

    public function registry(): NodeRegistry
    {
        return $this->registry;
    }

    /**
     * refresh(now) for every node: open nodes whose cooldown elapsed become
     * half_open.
     */
    public function refresh(int $nowMs): void
    {
        foreach ($this->registry->allMetrics() as $metrics) {
            $metrics->refresh($nowMs);
        }
    }

    /**
     * Ordered eligible candidates after refresh, region filter, preferred
     * region filter and optional node exclusion.
     *
     * @param string[] $preferredRegions
     *
     * @return ProxyNode[] ordered by id ascending
     */
    public function candidates(
        ?string $region = null,
        array $preferredRegions = [],
        ?string $excludeNodeId = null,
        ?int $nowMs = null
    ): array {
        $now = $nowMs ?? ($this->clock)();
        $this->refresh($now);

        $eligible = [];
        foreach ($this->registry->sorted() as $node) {
            if ($excludeNodeId !== null && $node->id === $excludeNodeId) {
                continue;
            }
            if (!$node->enabled || $node->weight <= 0) {
                continue;
            }
            $metrics = $this->registry->metricsFor($node->id);
            if (!$metrics->state->isEligible()) {
                continue;
            }
            $eligible[] = $node;
        }

        if ($region !== null && $region !== '') {
            $filtered = [];
            foreach ($eligible as $node) {
                if ($node->region === $region) {
                    $filtered[] = $node;
                }
            }
            $eligible = $filtered;
        }

        if (count($preferredRegions) > 0) {
            $preferred = [];
            foreach ($eligible as $node) {
                if ($node->region !== null && in_array($node->region, $preferredRegions, true)) {
                    $preferred[] = $node;
                }
            }
            if (count($preferred) > 0) {
                $eligible = $preferred;
            }
        }

        return $eligible;
    }

    /**
     * Select a node for one attempt.
     *
     * Options:
     *   region (string|null), preferredRegions (string[]), exclude (string|null),
     *   now (int|null), affinity (bool), sessionKey (string|null),
     *   hostname (string), policyVersion (int)
     *
     * @param array<string, mixed> $options
     */
    public function select(string $strategy, array $options = []): ProxyNode
    {
        Strategy::assertValid($strategy);

        $region = isset($options['region']) && is_string($options['region']) ? $options['region'] : null;
        $preferredRegions = [];
        if (isset($options['preferredRegions']) && is_array($options['preferredRegions'])) {
            foreach ($options['preferredRegions'] as $value) {
                $preferredRegions[] = (string) $value;
            }
        }
        $exclude = isset($options['exclude']) && is_string($options['exclude']) ? $options['exclude'] : null;
        $now = isset($options['now']) && is_int($options['now']) ? $options['now'] : null;
        $affinity = (bool) ($options['affinity'] ?? false);
        $sessionKey = isset($options['sessionKey']) && is_string($options['sessionKey']) ? $options['sessionKey'] : null;
        $hostname = isset($options['hostname']) && is_string($options['hostname']) ? $options['hostname'] : '';
        $policyVersion = isset($options['policyVersion']) ? (int) $options['policyVersion'] : 1;

        $candidates = $this->candidates($region, $preferredRegions, $exclude, $now);
        if (count($candidates) === 0 && $exclude !== null) {
            // No alternative node: the retry may reuse the failed node.
            $candidates = $this->candidates($region, $preferredRegions, null, $now);
        }
        if (count($candidates) === 0) {
            $parts = ['No eligible proxy nodes'];
            if ($region !== null && $region !== '') {
                $parts[] = 'region=' . $region;
            }
            if (count($preferredRegions) > 0) {
                $parts[] = 'preferredRegions=' . implode(',', $preferredRegions);
            }
            throw new NoHealthyNodesError(implode(' ', $parts));
        }

        if ($affinity && $sessionKey !== null && $sessionKey !== '') {
            $bucket = self::affinityBucket($sessionKey, $hostname, $policyVersion, count($candidates))['bucket'];
            return $candidates[$bucket];
        }

        return $this->selectByStrategy($strategy, $candidates);
    }

    /**
     * Session affinity bucket (scoring.md):
     *   digest = SHA-256(UTF8(sessionKey + "\n" + hostname + "\n" + str(policyVersion)))
     *   bucket = uint32_be(digest[0..4]) % count
     *
     * @return array{bucket: int, digest: string}
     */
    public static function affinityBucket(
        string $sessionKey,
        string $hostname,
        int $policyVersion,
        int $count
    ): array {
        if ($count <= 0) {
            throw new ConfigError('Affinity bucket requires at least one candidate');
        }
        $material = $sessionKey . "\n" . $hostname . "\n" . (string) $policyVersion;
        $raw = hash('sha256', $material, true);
        $unpacked = unpack('N', substr($raw, 0, 4));
        $value = is_array($unpacked) && isset($unpacked[1]) ? (int) $unpacked[1] : 0;
        return [
            'bucket' => $value % $count,
            'digest' => bin2hex($raw),
        ];
    }

    /**
     * @param ProxyNode[] $candidates ordered by id ascending
     */
    private function selectByStrategy(string $strategy, array $candidates): ProxyNode
    {
        switch ($strategy) {
            case Strategy::RoundRobin->value:
                return $this->selectRoundRobin($candidates);
            case Strategy::Random->value:
                return $this->selectRandom($candidates);
            case Strategy::WeightedRandom->value:
                return $this->selectWeightedRandom($candidates);
            case Strategy::LowestLatency->value:
                return $this->selectLowestLatency($candidates);
            case Strategy::HighestSuccessRate->value:
                return $this->selectHighestSuccessRate($candidates);
            case Strategy::Auto->value:
                return $this->selectAuto($candidates);
            default:
                throw new ConfigError(sprintf('Unknown scheduler strategy "%s"', $strategy));
        }
    }

    /**
     * @param ProxyNode[] $candidates
     */
    private function selectRoundRobin(array $candidates): ProxyNode
    {
        $count = count($candidates);
        $index = $this->roundRobinCursor % $count;
        $this->roundRobinCursor++;
        return $candidates[$index];
    }

    /**
     * @param ProxyNode[] $candidates
     */
    private function selectRandom(array $candidates): ProxyNode
    {
        $count = count($candidates);
        $index = (int) floor($this->randomFloat() * $count);
        if ($index >= $count) {
            $index = $count - 1;
        }
        if ($index < 0) {
            $index = 0;
        }
        return $candidates[$index];
    }

    /**
     * @param ProxyNode[] $candidates
     */
    private function selectWeightedRandom(array $candidates): ProxyNode
    {
        $total = 0.0;
        foreach ($candidates as $node) {
            $total += (float) $node->weight;
        }
        $r = $this->randomFloat() * $total;
        $cumulative = 0.0;
        $selected = $candidates[count($candidates) - 1];
        foreach ($candidates as $node) {
            $cumulative += (float) $node->weight;
            if ($r < $cumulative) {
                $selected = $node;
                break;
            }
        }
        return $selected;
    }

    /**
     * @param ProxyNode[] $candidates
     */
    private function selectLowestLatency(array $candidates): ProxyNode
    {
        $sampled = [];
        foreach ($candidates as $node) {
            if ($this->registry->metricsFor($node->id)->requests >= $this->config->minSamples) {
                $sampled[] = $node;
            }
        }
        if (count($sampled) === 0) {
            return $this->selectHighestWeight($candidates);
        }

        // Smallest latencyEwmaMs; ties: higher weight, then smaller id.
        $best = $sampled[0];
        $bestLatency = $this->registry->metricsFor($best->id)->latencyEwmaMs;
        for ($i = 1; $i < count($sampled); $i++) {
            $candidate = $sampled[$i];
            $latency = $this->registry->metricsFor($candidate->id)->latencyEwmaMs;
            if ($latency < $bestLatency) {
                $best = $candidate;
                $bestLatency = $latency;
                continue;
            }
            if ($latency == $bestLatency && $candidate->weight > $best->weight) {
                $best = $candidate;
                $bestLatency = $latency;
            }
        }
        return $best;
    }

    /**
     * @param ProxyNode[] $candidates
     */
    private function selectHighestSuccessRate(array $candidates): ProxyNode
    {
        $sampled = [];
        foreach ($candidates as $node) {
            if ($this->registry->metricsFor($node->id)->requests >= $this->config->minSamples) {
                $sampled[] = $node;
            }
        }
        if (count($sampled) === 0) {
            return $this->selectHighestWeight($candidates);
        }

        // Highest successRate; ties: smaller latencyEwmaMs, higher weight, smaller id.
        $best = $sampled[0];
        $bestMetrics = $this->registry->metricsFor($best->id);
        $bestRate = $bestMetrics->successRate();
        $bestLatency = $bestMetrics->latencyEwmaMs;
        for ($i = 1; $i < count($sampled); $i++) {
            $candidate = $sampled[$i];
            $metrics = $this->registry->metricsFor($candidate->id);
            $rate = $metrics->successRate();
            $latency = $metrics->latencyEwmaMs;
            $better = false;
            if ($rate > $bestRate) {
                $better = true;
            } elseif ($rate == $bestRate) {
                if ($latency < $bestLatency) {
                    $better = true;
                } elseif ($latency == $bestLatency && $candidate->weight > $best->weight) {
                    $better = true;
                }
            }
            if ($better) {
                $best = $candidate;
                $bestRate = $rate;
                $bestLatency = $latency;
            }
        }
        return $best;
    }

    /**
     * @param ProxyNode[] $candidates
     */
    private function selectAuto(array $candidates): ProxyNode
    {
        $best = null;
        $bestScore = null;
        foreach ($candidates as $node) {
            $metrics = $this->registry->metricsFor($node->id);
            if ($metrics->requests < $this->config->minSamples) {
                continue;
            }
            $score = $metrics->score($node->weight, $this->config);
            if ($best === null || $bestScore === null || $score > $bestScore) {
                $best = $node;
                $bestScore = $score;
            }
        }
        if ($best !== null) {
            return $best;
        }
        return $this->selectHighestWeight($candidates);
    }

    /**
     * Highest weight; ties keep the smaller id (candidates are ordered by id).
     *
     * @param ProxyNode[] $candidates
     */
    private function selectHighestWeight(array $candidates): ProxyNode
    {
        $best = $candidates[0];
        for ($i = 1; $i < count($candidates); $i++) {
            if ($candidates[$i]->weight > $best->weight) {
                $best = $candidates[$i];
            }
        }
        return $best;
    }

    private function randomFloat(): float
    {
        $value = ($this->rng)();
        if (!is_int($value) && !is_float($value)) {
            return 0.0;
        }
        $float = (float) $value;
        if ($float < 0.0) {
            return 0.0;
        }
        if ($float > 1.0) {
            return 1.0;
        }
        return $float;
    }
}
