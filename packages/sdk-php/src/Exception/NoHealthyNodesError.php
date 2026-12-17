<?php

declare(strict_types=1);

namespace SpiderProxy\Exception;

/**
 * Raised when no proxy node is eligible. The SDK never bypasses the proxy to
 * reach the target directly.
 */
final class NoHealthyNodesError extends SpiderProxyError
{
    public function __construct(string $message = 'No healthy proxy nodes available')
    {
        parent::__construct('NO_HEALTHY_NODES', $message, 503, null, false);
    }
}
