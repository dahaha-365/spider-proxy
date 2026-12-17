<?php

declare(strict_types=1);

namespace SpiderProxy\Models;

enum NodeState: string
{
    case Healthy = 'healthy';
    case Degraded = 'degraded';
    case Open = 'open';
    case HalfOpen = 'half_open';
    case Disabled = 'disabled';

    public function isEligible(): bool
    {
        return $this === self::Healthy || $this === self::Degraded || $this === self::HalfOpen;
    }
}
