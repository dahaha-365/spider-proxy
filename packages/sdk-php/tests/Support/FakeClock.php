<?php

declare(strict_types=1);

namespace SpiderProxy\Tests\Support;

final class FakeClock
{
    private int $now;

    public function __construct(int $nowMs = 1700000000000)
    {
        $this->now = $nowMs;
    }

    public function __invoke(): int
    {
        return $this->now;
    }

    public function now(): int
    {
        return $this->now;
    }

    public function advance(int $ms): void
    {
        $this->now += $ms;
    }

    public function set(int $ms): void
    {
        $this->now = $ms;
    }
}
