<?php

declare(strict_types=1);

namespace SpiderProxy\Exception;

/** Raised for AUTH_FAILED and AUTH_TIMESTAMP_EXPIRED gateway errors. */
final class AuthenticationError extends SpiderProxyError
{
}
