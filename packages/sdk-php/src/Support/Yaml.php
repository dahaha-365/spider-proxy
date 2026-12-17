<?php

declare(strict_types=1);

namespace SpiderProxy\Support;

use SpiderProxy\Exception\ConfigError;
use Symfony\Component\Yaml\Yaml as SymfonyYaml;

final class Yaml
{
    /**
     * Parse a YAML mapping file, converting parse/IO failures to ConfigError.
     *
     * @return array<string, mixed>
     */
    public static function parseFile(string $path): array
    {
        if (!is_file($path) || !is_readable($path)) {
            throw new ConfigError(sprintf('YAML file not found or not readable: %s', $path));
        }
        if (!class_exists(SymfonyYaml::class)) {
            throw new ConfigError('symfony/yaml is required to read YAML configuration files');
        }
        try {
            $data = SymfonyYaml::parseFile($path);
        } catch (\Throwable $error) {
            throw new ConfigError(
                sprintf('Unable to parse YAML file %s: %s', $path, $error->getMessage()),
                $error
            );
        }
        if (!is_array($data)) {
            throw new ConfigError(sprintf('YAML file must contain a mapping: %s', $path));
        }
        return $data;
    }
}
