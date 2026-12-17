<?php

declare(strict_types=1);

namespace SpiderProxy\Tests\Support;

final class VectorFiles
{
    public static function repoRoot(): string
    {
        return dirname(__DIR__, 4);
    }

    public static function path(string $relative): string
    {
        return self::repoRoot() . '/' . ltrim($relative, '/');
    }

    /**
     * @return array<string, mixed>
     */
    public static function json(string $relative): array
    {
        $path = self::path($relative);
        if (!is_file($path)) {
            throw new \RuntimeException('Missing shared vector file: ' . $path);
        }
        $raw = file_get_contents($path);
        if ($raw === false) {
            throw new \RuntimeException('Unable to read shared vector file: ' . $path);
        }
        $data = json_decode($raw, true, 512, JSON_THROW_ON_ERROR);
        if (!is_array($data)) {
            throw new \RuntimeException('Invalid JSON in shared vector file: ' . $path);
        }
        return $data;
    }
}
