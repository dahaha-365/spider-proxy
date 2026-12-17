<?php

declare(strict_types=1);

namespace SpiderProxy\Tests\Support;

final class RecordingSleeper
{
    /** @var int[] */
    public array $delays = [];

    private FakeClock $clock;

    public function __construct(FakeClock $clock)
    {
        $this->clock = $clock;
    }

    public function __invoke(int $ms): void
    {
        $this->delays[] = $ms;
        if ($ms > 0) {
            $this->clock->advance($ms);
        }
    }
}
