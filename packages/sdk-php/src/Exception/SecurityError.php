<?php

declare(strict_types=1);

namespace SpiderProxy\Exception;

/** Raised for SSRF_BLOCKED and TARGET_REDIRECT_BLOCKED gateway errors. */
final class SecurityError extends SpiderProxyError
{
}
