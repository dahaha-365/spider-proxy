<?php

declare(strict_types=1);

namespace SpiderProxy;

/**
 * Convenience entry points for the Spider Proxy PHP SDK.
 */
final class SpiderProxy
{
    /**
     * @param array<string, mixed> $options config array plus runtime options
     */
    public static function create(array $options = []): Client
    {
        return Client::create($options);
    }

    /**
     * @param array<string, mixed> $options runtime options plus optional secret
     */
    public static function fromFile(string $path, array $options = []): Client
    {
        return Client::fromFile($path, $options);
    }

    /**
     * @param array<string, mixed> $options config array plus runtime options
     */
    public static function async(array $options = []): AsyncClient
    {
        return AsyncClient::create($options);
    }

    /**
     * @param array<string, mixed> $options runtime options plus optional secret
     */
    public static function asyncFromFile(string $path, array $options = []): AsyncClient
    {
        return AsyncClient::fromFile($path, $options);
    }

    /**
     * Normalise a configuration array (same shape as a config file) and return
     * the cross-language normalisation result.
     *
     * @param array<string, mixed> $config
     * @param array<string, mixed> $options
     *
     * @return array<string, mixed>
     */
    public static function normalizeConfig(array $config, array $options = []): array
    {
        return Config::fromArray($config, $options)->normalized();
    }

    /**
     * Load and normalise a configuration file.
     *
     * @param array<string, mixed> $options
     *
     * @return array<string, mixed>
     */
    public static function normalizeConfigFile(string $path, array $options = []): array
    {
        return Config::fromFile($path, $options)->normalized();
    }
}
