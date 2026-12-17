<?php

declare(strict_types=1);

namespace SpiderProxy\Exception;

/** Raised for invalid configuration, config files or unknown strategies. */
final class ConfigError extends SpiderProxyError
{
    public function __construct(string $message, ?\Throwable $previous = null)
    {
        parent::__construct('CONFIG_ERROR', $message, 0, null, false, null, $previous);
    }
}
