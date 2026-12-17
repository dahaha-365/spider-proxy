<?php

declare(strict_types=1);

namespace SpiderProxy\Exception;

/** Raised for TARGET_DNS_FAILED, TARGET_CONNECT_FAILED, TARGET_TLS_FAILED, TARGET_TIMEOUT and TARGET_RESPONSE_ERROR. */
final class UpstreamError extends SpiderProxyError
{
}
