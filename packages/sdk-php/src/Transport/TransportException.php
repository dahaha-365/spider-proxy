<?php

declare(strict_types=1);

namespace SpiderProxy\Transport;

/**
 * Transport-level failure: the gateway node could not be reached or the
 * exchange failed before a usable HTTP response was received.
 */
final class TransportException extends \RuntimeException
{
    private bool $timeout;
    private ?int $statusCode;

    public function __construct(
        string $message,
        bool $timeout = false,
        ?int $statusCode = null,
        ?\Throwable $previous = null
    ) {
        parent::__construct($message, 0, $previous);
        $this->timeout = $timeout;
        $this->statusCode = $statusCode;
    }

    public function isTimeout(): bool
    {
        return $this->timeout;
    }

    public function statusCode(): ?int
    {
        return $this->statusCode;
    }

    public static function fromThrowable(\Throwable $error): self
    {
        $message = $error->getMessage() !== '' ? $error->getMessage() : 'Gateway transport error';
        $lower = strtolower($message);
        $timeout = str_contains($lower, 'timed out')
            || str_contains($lower, 'timeout')
            || str_contains($lower, 'curl error 28');

        $statusCode = null;
        if ($error instanceof \GuzzleHttp\Exception\RequestException) {
            $response = $error->getResponse();
            if ($response !== null) {
                $statusCode = $response->getStatusCode();
            }
        }

        return new self($message, $timeout, $statusCode, $error);
    }
}
