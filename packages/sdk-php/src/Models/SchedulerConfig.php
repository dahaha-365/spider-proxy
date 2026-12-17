<?php

declare(strict_types=1);

namespace SpiderProxy\Models;

use SpiderProxy\Exception\ConfigError;
use SpiderProxy\Support\Numbers;

/**
 * Scheduler + health state machine settings (scoring.md defaults).
 */
final class SchedulerConfig
{
    public readonly int $minSamples;
    public readonly int $sampleWindow;
    public readonly float $failureThreshold;
    public readonly int $cooldownMs;
    public readonly int $recoverySuccesses;
    public readonly float $targetLatencyMs;
    public readonly float $latencyAlpha;
    public readonly float $betaAlpha;
    public readonly float $betaBeta;
    public readonly int $openAfterConsecutiveFailures;

    public function __construct(
        int $minSamples = 5,
        int $sampleWindow = 100,
        float $failureThreshold = 0.5,
        int $cooldownMs = 30000,
        int $recoverySuccesses = 3,
        float $targetLatencyMs = 1000.0,
        float $latencyAlpha = 0.2,
        float $betaAlpha = 1.0,
        float $betaBeta = 1.0,
        int $openAfterConsecutiveFailures = 3
    ) {
        $this->minSamples = $minSamples;
        $this->sampleWindow = $sampleWindow;
        $this->failureThreshold = $failureThreshold;
        $this->cooldownMs = $cooldownMs;
        $this->recoverySuccesses = $recoverySuccesses;
        $this->targetLatencyMs = $targetLatencyMs;
        $this->latencyAlpha = $latencyAlpha;
        $this->betaAlpha = $betaAlpha;
        $this->betaBeta = $betaBeta;
        $this->openAfterConsecutiveFailures = $openAfterConsecutiveFailures;
    }

    public static function defaults(): self
    {
        return new self();
    }

    /**
     * Build from a partial configuration array; missing keys use defaults.
     *
     * @param array<string, mixed> $data
     */
    public static function fromArray(array $data): self
    {
        $defaults = self::defaultsArray();
        $value = static function (array $source, string $key) use ($defaults): mixed {
            return array_key_exists($key, $source) && $source[$key] !== null ? $source[$key] : $defaults[$key];
        };

        $minSamples = self::toInt($value($data, 'minSamples'), 'scheduler.minSamples', 1);
        $sampleWindow = self::toInt($value($data, 'sampleWindow'), 'scheduler.sampleWindow', 1);
        $failureThreshold = self::toFloat($value($data, 'failureThreshold'), 'scheduler.failureThreshold');
        if ($failureThreshold < 0.0 || $failureThreshold > 1.0) {
            throw new ConfigError('scheduler.failureThreshold must be between 0 and 1');
        }
        $cooldownMs = self::toInt($value($data, 'cooldownMs'), 'scheduler.cooldownMs', 0);
        $recoverySuccesses = self::toInt($value($data, 'recoverySuccesses'), 'scheduler.recoverySuccesses', 1);
        $targetLatencyMs = self::toFloat($value($data, 'targetLatencyMs'), 'scheduler.targetLatencyMs');
        if ($targetLatencyMs <= 0.0) {
            throw new ConfigError('scheduler.targetLatencyMs must be greater than 0');
        }
        $latencyAlpha = self::toFloat($value($data, 'latencyAlpha'), 'scheduler.latencyAlpha');
        if ($latencyAlpha <= 0.0 || $latencyAlpha > 1.0) {
            throw new ConfigError('scheduler.latencyAlpha must be greater than 0 and at most 1');
        }
        $betaAlpha = self::toFloat($value($data, 'betaAlpha'), 'scheduler.betaAlpha');
        if ($betaAlpha < 0.0) {
            throw new ConfigError('scheduler.betaAlpha must not be negative');
        }
        $betaBeta = self::toFloat($value($data, 'betaBeta'), 'scheduler.betaBeta');
        if ($betaBeta < 0.0) {
            throw new ConfigError('scheduler.betaBeta must not be negative');
        }
        $openAfter = self::toInt($value($data, 'openAfterConsecutiveFailures'), 'scheduler.openAfterConsecutiveFailures', 1);

        return new self(
            $minSamples,
            $sampleWindow,
            $failureThreshold,
            $cooldownMs,
            $recoverySuccesses,
            $targetLatencyMs,
            $latencyAlpha,
            $betaAlpha,
            $betaBeta,
            $openAfter
        );
    }

    /**
     * @return array<string, int|float>
     */
    public static function defaultsArray(): array
    {
        return [
            'minSamples' => 5,
            'sampleWindow' => 100,
            'failureThreshold' => 0.5,
            'cooldownMs' => 30000,
            'recoverySuccesses' => 3,
            'targetLatencyMs' => 1000,
            'latencyAlpha' => 0.2,
            'betaAlpha' => 1,
            'betaBeta' => 1,
            'openAfterConsecutiveFailures' => 3,
        ];
    }

    /**
     * @return array<string, int|float>
     */
    public function toArray(): array
    {
        return [
            'minSamples' => $this->minSamples,
            'sampleWindow' => $this->sampleWindow,
            'failureThreshold' => Numbers::clean($this->failureThreshold),
            'cooldownMs' => $this->cooldownMs,
            'recoverySuccesses' => $this->recoverySuccesses,
            'targetLatencyMs' => Numbers::clean($this->targetLatencyMs),
            'latencyAlpha' => Numbers::clean($this->latencyAlpha),
            'betaAlpha' => Numbers::clean($this->betaAlpha),
            'betaBeta' => Numbers::clean($this->betaBeta),
            'openAfterConsecutiveFailures' => $this->openAfterConsecutiveFailures,
        ];
    }

    private static function toInt(mixed $value, string $name, int $min): int
    {
        if (is_int($value)) {
            $int = $value;
        } elseif (is_float($value) && floor($value) === $value) {
            $int = (int) $value;
        } else {
            throw new ConfigError(sprintf('%s must be an integer', $name));
        }
        if ($int < $min) {
            throw new ConfigError(sprintf('%s must be at least %d', $name, $min));
        }
        return $int;
    }

    private static function toFloat(mixed $value, string $name): float
    {
        if (is_int($value) || is_float($value)) {
            return (float) $value;
        }
        throw new ConfigError(sprintf('%s must be a number', $name));
    }
}
