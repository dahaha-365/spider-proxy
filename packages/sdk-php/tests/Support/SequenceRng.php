<?php

declare(strict_types=1);

namespace SpiderProxy\Tests\Support;

final class SequenceRng
{
    /** @var float[] */
    private array $values;

    private int $index = 0;

    /**
     * @param float[] $values
     */
    public function __construct(array $values)
    {
        $this->values = array_values(array_map('floatval', $values));
    }

    public function __invoke(): float
    {
        if (count($this->values) === 0) {
            return 0.0;
        }
        $value = $this->values[$this->index % count($this->values)];
        $this->index++;
        return $value;
    }
}
