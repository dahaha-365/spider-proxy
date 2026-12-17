<?php

declare(strict_types=1);

namespace SpiderProxy\Exception;

/**
 * Base exception for every error surfaced by the Spider Proxy PHP SDK.
 *
 * Instances created from gateway error envelopes expose the wire error code,
 * HTTP status, request id, retryable flag and gateway version. Local client
 * errors (config errors, no healthy nodes...) use the same class hierarchy
 * with a synthetic error code.
 */
class SpiderProxyError extends \RuntimeException
{
    protected string $errorCode;
    protected int $httpStatus;
    protected ?string $requestId;
    protected bool $retryable;
    protected ?string $gatewayVersion;
    protected bool $canRetry;
    protected bool $canSwitchNode;

    public function __construct(
        string $errorCode,
        string $message = '',
        int $httpStatus = 0,
        ?string $requestId = null,
        ?bool $retryable = null,
        ?string $gatewayVersion = null,
        ?\Throwable $previous = null
    ) {
        $this->errorCode = $errorCode;
        $this->httpStatus = $httpStatus;
        $this->requestId = $requestId;
        $this->gatewayVersion = $gatewayVersion;

        $info = ErrorCatalog::info($errorCode);
        $this->retryable = $retryable ?? (bool) ($info['retryable'] ?? false);
        $this->canRetry = (bool) ($info['canRetry'] ?? false);
        $this->canSwitchNode = (bool) ($info['canSwitchNode'] ?? false);

        parent::__construct($message !== '' ? $message : $errorCode, 0, $previous);
    }

    /** Protocol error code, e.g. AUTH_FAILED or TARGET_TIMEOUT. */
    public function errorCode(): string
    {
        return $this->errorCode;
    }

    /** Alias for errorCode(). */
    public function code(): string
    {
        return $this->errorCode;
    }

    public function httpStatus(): int
    {
        return $this->httpStatus;
    }

    public function requestId(): ?string
    {
        return $this->requestId;
    }

    /** Retryable flag reported for this occurrence (wire flag when present). */
    public function retryable(): bool
    {
        return $this->retryable;
    }

    public function isRetryable(): bool
    {
        return $this->retryable;
    }

    /** Whether the protocol error table marks this code retryable. */
    public function canRetry(): bool
    {
        return $this->canRetry;
    }

    /** Whether the protocol error table allows switching nodes for this code. */
    public function canSwitchNode(): bool
    {
        return $this->canSwitchNode;
    }

    public function gatewayVersion(): ?string
    {
        return $this->gatewayVersion;
    }
}
