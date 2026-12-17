<?php

declare(strict_types=1);

namespace SpiderProxy\Exception;

/** Raised for REQUEST_TOO_LARGE and RESPONSE_TOO_LARGE gateway errors. */
final class PayloadTooLargeError extends SpiderProxyError
{
}
