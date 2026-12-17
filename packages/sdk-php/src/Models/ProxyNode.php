<?php

declare(strict_types=1);

namespace SpiderProxy\Models;

use SpiderProxy\Exception\ConfigError;
use SpiderProxy\Support\Numbers;

final class ProxyNode
{
    public readonly string $id;
    public readonly ?string $region;
    public readonly string $endpoint;
    public readonly bool $enabled;
    public readonly int|float $weight;

    public function __construct(
        string $id,
        ?string $region,
        string $endpoint,
        bool $enabled = true,
        int|float $weight = 100
    ) {
        if (trim($id) === '') {
            throw new ConfigError('Node id must not be empty');
        }
        if (trim($endpoint) === '') {
            throw new ConfigError(sprintf('Node "%s" must define an endpoint', $id));
        }
        if (preg_match('#^https?://#i', $endpoint) !== 1) {
            throw new ConfigError(sprintf('Node "%s" endpoint must be an http(s) URL', $id));
        }
        if ($weight < 0 || $weight > 1000) {
            throw new ConfigError(sprintf('Node "%s" weight must be between 0 and 1000', $id));
        }

        $this->id = $id;
        $this->region = $region;
        $this->endpoint = rtrim($endpoint, '/');
        $this->enabled = $enabled;
        $this->weight = Numbers::clean($weight);
    }

    /**
     * @param array<string, mixed> $data
     */
    public static function fromArray(array $data): self
    {
        $id = $data['id'] ?? null;
        if (!is_string($id) || trim($id) === '') {
            throw new ConfigError('Node is missing a non-empty string id');
        }
        $endpoint = $data['endpoint'] ?? null;
        if (!is_string($endpoint) || trim($endpoint) === '') {
            throw new ConfigError(sprintf('Node "%s" is missing a string endpoint', $id));
        }
        $region = $data['region'] ?? null;
        if ($region !== null && !is_string($region)) {
            throw new ConfigError(sprintf('Node "%s" region must be a string or null', $id));
        }
        $enabled = $data['enabled'] ?? true;
        if (!is_bool($enabled)) {
            throw new ConfigError(sprintf('Node "%s" enabled must be a boolean', $id));
        }
        $weight = $data['weight'] ?? 100;
        if (!is_int($weight) && !is_float($weight)) {
            throw new ConfigError(sprintf('Node "%s" weight must be a number', $id));
        }

        return new self($id, $region, $endpoint, $enabled, $weight);
    }

    public function endpointFor(string $path): string
    {
        return $this->endpoint . '/' . ltrim($path, '/');
    }

    /**
     * @return array{id: string, region: ?string, endpoint: string, enabled: bool, weight: int|float}
     */
    public function toArray(): array
    {
        return [
            'id' => $this->id,
            'region' => $this->region,
            'endpoint' => $this->endpoint,
            'enabled' => $this->enabled,
            'weight' => $this->weight,
        ];
    }
}
