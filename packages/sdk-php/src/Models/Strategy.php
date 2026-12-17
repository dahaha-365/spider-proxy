<?php

declare(strict_types=1);

namespace SpiderProxy\Models;

use SpiderProxy\Exception\ConfigError;

enum Strategy: string
{
    case Auto = 'auto';
    case RoundRobin = 'round_robin';
    case Random = 'random';
    case WeightedRandom = 'weighted_random';
    case LowestLatency = 'lowest_latency';
    case HighestSuccessRate = 'highest_success_rate';

    /**
     * @return string[]
     */
    public static function names(): array
    {
        $names = [];
        foreach (self::cases() as $case) {
            $names[] = $case->value;
        }
        return $names;
    }

    public static function isValid(string $name): bool
    {
        return self::tryFrom($name) !== null;
    }

    public static function assertValid(string $name): void
    {
        if (self::tryFrom($name) === null) {
            throw new ConfigError(sprintf(
                'Unknown scheduler strategy "%s"; expected one of: %s',
                $name,
                implode(', ', self::names())
            ));
        }
    }
}
