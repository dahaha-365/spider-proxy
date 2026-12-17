<?php

declare(strict_types=1);

namespace SpiderProxy\Models;

use SpiderProxy\Exception\ConfigError;
use SpiderProxy\Support\Numbers;

/**
 * Per-node health state and metrics (health-state.md + scoring.md).
 */
final class NodeMetrics
{
    public string $nodeId;
    public int $requests = 0;
    public int $successes = 0;
    public int $failures = 0;
    public float $latencyEwmaMs = 0.0;
    public int $consecutiveFailures = 0;
    public int $consecutiveSuccesses = 0;
    public NodeState $state;
    public ?int $cooldownUntil = null;
    public ?int $lastSuccessAt = null;
    public ?int $lastFailureAt = null;

    /** @var bool[] rolling window of the newest outcomes */
    public array $window = [];

    /**
     * Explicit success rate used only when metrics are seeded from snapshot
     * data that has no rolling window (e.g. shared scoring vectors). Any
     * recorded success or failure clears it and switches to the rolling window.
     */
    private ?float $successRateOverride = null;

    public function __construct(string $nodeId, NodeState $state = NodeState::Healthy)
    {
        $this->nodeId = $nodeId;
        $this->state = $state;
    }

    /**
     * @param array<string, mixed> $data
     */
    public static function fromArray(string $nodeId, array $data): self
    {
        $state = NodeState::Healthy;
        if (isset($data['state'])) {
            $parsed = NodeState::tryFrom((string) $data['state']);
            if ($parsed === null) {
                throw new ConfigError(sprintf('Unknown node state "%s"', (string) $data['state']));
            }
            $state = $parsed;
        }

        $metrics = new self($nodeId, $state);
        $metrics->requests = (int) ($data['requests'] ?? 0);
        $metrics->successes = (int) ($data['successes'] ?? 0);
        $metrics->failures = (int) ($data['failures'] ?? 0);
        $metrics->latencyEwmaMs = (float) ($data['latencyEwmaMs'] ?? 0.0);
        $metrics->consecutiveFailures = (int) ($data['consecutiveFailures'] ?? 0);
        $metrics->consecutiveSuccesses = (int) ($data['consecutiveSuccesses'] ?? 0);
        $metrics->cooldownUntil = isset($data['cooldownUntil']) ? (int) $data['cooldownUntil'] : null;
        $metrics->lastSuccessAt = isset($data['lastSuccessAt']) ? (int) $data['lastSuccessAt'] : null;
        $metrics->lastFailureAt = isset($data['lastFailureAt']) ? (int) $data['lastFailureAt'] : null;

        if (array_key_exists('successRate', $data) && $data['successRate'] !== null) {
            $metrics->successRateOverride = (float) $data['successRate'];
        }
        if (isset($data['window']) && is_array($data['window'])) {
            $window = [];
            foreach ($data['window'] as $outcome) {
                $window[] = (bool) $outcome;
            }
            $metrics->window = $window;
        }

        return $metrics;
    }

    /** Success rate over the rolling window (0.0 when the window is empty). */
    public function successRate(): float
    {
        if ($this->successRateOverride !== null) {
            return $this->successRateOverride;
        }
        $total = count($this->window);
        if ($total === 0) {
            return 0.0;
        }
        $ok = 0;
        foreach ($this->window as $outcome) {
            if ($outcome) {
                $ok++;
            }
        }
        return $ok / $total;
    }

    public function sampleCount(): int
    {
        return count($this->window);
    }

    public function recordSuccess(float $latencyMs, int $now, SchedulerConfig $config): void
    {
        $this->successRateOverride = null;
        $this->appendWindow(true, $config->sampleWindow);
        $this->requests += 1;
        $this->successes += 1;
        $this->consecutiveFailures = 0;
        $this->consecutiveSuccesses += 1;

        if ($this->requests === 1) {
            $this->latencyEwmaMs = $latencyMs;
        } else {
            $this->latencyEwmaMs = (1.0 - $config->latencyAlpha) * $this->latencyEwmaMs
                + $config->latencyAlpha * $latencyMs;
        }

        $this->lastSuccessAt = $now;

        if ($this->state === NodeState::HalfOpen) {
            $this->state = NodeState::Healthy;
            $this->cooldownUntil = null;
            return;
        }
        if ($this->state === NodeState::Degraded) {
            if (
                count($this->window) >= $config->minSamples
                && $this->successRate() >= $config->failureThreshold
                && $this->consecutiveSuccesses >= $config->recoverySuccesses
            ) {
                $this->state = NodeState::Healthy;
                $this->cooldownUntil = null;
            }
        }
    }

    public function recordFailure(int $now, SchedulerConfig $config): void
    {
        $this->successRateOverride = null;
        $this->appendWindow(false, $config->sampleWindow);
        $this->requests += 1;
        $this->failures += 1;
        $this->consecutiveFailures += 1;
        $this->consecutiveSuccesses = 0;
        $this->lastFailureAt = $now;

        if ($this->state === NodeState::HalfOpen) {
            $this->state = NodeState::Open;
            $this->cooldownUntil = $now + $config->cooldownMs;
            return;
        }

        if ($this->state === NodeState::Healthy || $this->state === NodeState::Degraded) {
            $samples = count($this->window);
            $rate = $this->successRate();
            if (
                $this->consecutiveFailures >= $config->openAfterConsecutiveFailures
                || ($samples >= $config->minSamples && $rate < $config->failureThreshold / 2.0)
            ) {
                $this->state = NodeState::Open;
                $this->cooldownUntil = $now + $config->cooldownMs;
                return;
            }
            if (
                $this->state === NodeState::Healthy
                && $samples >= $config->minSamples
                && $rate < $config->failureThreshold
            ) {
                $this->state = NodeState::Degraded;
            }
        }
    }

    /** open with an elapsed cooldown becomes half_open. */
    public function refresh(int $nowMs): void
    {
        if ($this->state !== NodeState::Open) {
            return;
        }
        if ($this->cooldownUntil === null || $nowMs >= $this->cooldownUntil) {
            $this->state = NodeState::HalfOpen;
        }
    }

    public function disable(int $nowMs): void
    {
        $this->state = NodeState::Disabled;
        $this->cooldownUntil = null;
    }

    /**
     * Composite score (scoring.md):
     * 0.45*S + 0.30*L + 0.15*R + 0.10*W
     */
    public function score(int|float $weight, SchedulerConfig $config): float
    {
        $s = ($this->successes + $config->betaAlpha)
            / ($this->requests + $config->betaAlpha + $config->betaBeta);
        $latency = $this->latencyEwmaMs > 0.0 ? $this->latencyEwmaMs : $config->targetLatencyMs;
        $l = exp(-($latency / $config->targetLatencyMs));
        $r = $config->recoverySuccesses > 0
            ? min(1.0, $this->consecutiveSuccesses / $config->recoverySuccesses)
            : 1.0;
        $w = max(0.0, min(100.0, (float) $weight)) / 100.0;

        return 0.45 * $s + 0.30 * $l + 0.15 * $r + 0.10 * $w;
    }

    /**
     * Metrics snapshot fields per health-state.md.
     *
     * @return array<string, mixed>
     */
    public function toArray(): array
    {
        $snapshot = [
            'nodeId' => $this->nodeId,
            'requests' => $this->requests,
            'successes' => $this->successes,
            'failures' => $this->failures,
            'latencyEwmaMs' => $this->latencyEwmaMs,
            'successRate' => $this->successRate(),
            'consecutiveFailures' => $this->consecutiveFailures,
            'consecutiveSuccesses' => $this->consecutiveSuccesses,
            'state' => $this->state->value,
        ];
        if ($this->cooldownUntil !== null) {
            $snapshot['cooldownUntil'] = $this->cooldownUntil;
        }
        if ($this->lastSuccessAt !== null) {
            $snapshot['lastSuccessAt'] = $this->lastSuccessAt;
        }
        if ($this->lastFailureAt !== null) {
            $snapshot['lastFailureAt'] = $this->lastFailureAt;
        }
        return $snapshot;
    }

    private function appendWindow(bool $success, int $sampleWindow): void
    {
        $this->window[] = $success;
        $limit = max(1, $sampleWindow);
        $overflow = count($this->window) - $limit;
        if ($overflow > 0) {
            $this->window = array_slice($this->window, $overflow);
        }
    }
}
