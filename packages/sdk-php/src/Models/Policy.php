<?php

declare(strict_types=1);

namespace SpiderProxy\Models;

use SpiderProxy\Exception\ConfigError;

/**
 * Domain policy entry with effective settings resolved.
 */
final class Policy
{
    public readonly string $domain;
    public readonly string $match;
    public readonly string $strategy;
    public readonly int $timeoutMs;
    public readonly int $maxRetries;
    public readonly bool $affinity;

    /** @var string[] */
    public readonly array $preferredRegions;

    /**
     * @param string[] $preferredRegions
     */
    public function __construct(
        string $domain,
        string $match,
        string $strategy,
        int $timeoutMs,
        int $maxRetries,
        bool $affinity,
        array $preferredRegions = []
    ) {
        if ($domain === '') {
            throw new ConfigError('Policy domain must not be empty');
        }
        if ($match !== 'exact' && $match !== 'suffix') {
            throw new ConfigError(sprintf('Policy match for "%s" must be "exact" or "suffix"', $domain));
        }
        $this->domain = $domain;
        $this->match = $match;
        $this->strategy = $strategy;
        $this->timeoutMs = $timeoutMs;
        $this->maxRetries = $maxRetries;
        $this->affinity = $affinity;
        $regions = [];
        foreach ($preferredRegions as $region) {
            $regions[] = (string) $region;
        }
        $this->preferredRegions = $regions;
    }

    /**
     * Build a policy from raw config, filling missing fields from defaults.
     *
     * @param array<string, mixed> $data
     */
    public static function fromArray(array $data, PolicyDefaults $defaults): self
    {
        $domain = $data['domain'] ?? null;
        if (!is_string($domain) || $domain === '') {
            throw new ConfigError('Policy entry requires a non-empty string domain');
        }
        $match = $data['match'] ?? 'suffix';
        if ($match !== 'exact' && $match !== 'suffix') {
            throw new ConfigError(sprintf('Policy "%s" has invalid match "%s"', $domain, (string) $match));
        }
        $strategy = $data['strategy'] ?? $defaults->strategy;
        if (!is_string($strategy)) {
            throw new ConfigError(sprintf('Policy "%s" strategy must be a string', $domain));
        }
        $timeoutMs = $data['timeoutMs'] ?? $defaults->timeoutMs;
        if (!is_int($timeoutMs) && !(is_float($timeoutMs) && floor($timeoutMs) === $timeoutMs)) {
            throw new ConfigError(sprintf('Policy "%s" timeoutMs must be an integer', $domain));
        }
        $timeoutMs = (int) $timeoutMs;
        $maxRetries = $data['maxRetries'] ?? $defaults->maxRetries;
        if (!is_int($maxRetries) && !(is_float($maxRetries) && floor($maxRetries) === $maxRetries)) {
            throw new ConfigError(sprintf('Policy "%s" maxRetries must be an integer', $domain));
        }
        $maxRetries = (int) $maxRetries;
        if ($maxRetries < 0) {
            throw new ConfigError(sprintf('Policy "%s" maxRetries must not be negative', $domain));
        }
        $affinity = $data['affinity'] ?? $defaults->affinity;
        if (!is_bool($affinity)) {
            throw new ConfigError(sprintf('Policy "%s" affinity must be a boolean', $domain));
        }
        $regionsRaw = $data['preferredRegions'] ?? [];
        if (!is_array($regionsRaw)) {
            throw new ConfigError(sprintf('Policy "%s" preferredRegions must be an array', $domain));
        }
        $regions = [];
        foreach ($regionsRaw as $region) {
            if (!is_string($region)) {
                throw new ConfigError(sprintf('Policy "%s" preferredRegions must contain strings', $domain));
            }
            $regions[] = $region;
        }

        return new self($domain, $match, $strategy, $timeoutMs, $maxRetries, $affinity, $regions);
    }

    /**
     * @return array<string, mixed>
     */
    public function toArray(): array
    {
        return [
            'domain' => $this->domain,
            'match' => $this->match,
            'strategy' => $this->strategy,
            'timeoutMs' => $this->timeoutMs,
            'maxRetries' => $this->maxRetries,
            'affinity' => $this->affinity,
            'preferredRegions' => $this->preferredRegions,
        ];
    }
}
