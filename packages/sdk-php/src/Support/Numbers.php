<?php

declare(strict_types=1);

namespace SpiderProxy\Support;

final class Numbers
{
    /**
     * Return an int when the numeric value is integral, otherwise the float.
     */
    public static function clean(int|float $value): int|float
    {
        if (is_int($value)) {
            return $value;
        }
        if (is_finite($value) && floor($value) === $value && abs($value) < 9007199254740992.0) {
            return (int) $value;
        }
        return $value;
    }
}
