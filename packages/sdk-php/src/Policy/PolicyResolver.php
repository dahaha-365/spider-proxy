<?php

declare(strict_types=1);

namespace SpiderProxy\Policy;

use SpiderProxy\Models\Policy;
use SpiderProxy\Models\PolicyDefaults;

/**
 * Domain policy matching (scoring.md): exact matches win over suffix matches;
 * among suffix matches the longest domain wins; remaining ties keep file order.
 */
final class PolicyResolver
{
    private int $version;
    private PolicyDefaults $defaults;

    /** @var Policy[] */
    private array $policies;

    /**
     * @param Policy[] $policies
     */
    public function __construct(int $version, PolicyDefaults $defaults, array $policies = [])
    {
        $this->version = $version;
        $this->defaults = $defaults;
        $list = [];
        foreach ($policies as $policy) {
            if ($policy instanceof Policy) {
                $list[] = $policy;
            }
        }
        $this->policies = $list;
    }

    public function version(): int
    {
        return $this->version;
    }

    public function defaults(): PolicyDefaults
    {
        return $this->defaults;
    }

    /**
     * @return Policy[]
     */
    public function policies(): array
    {
        return $this->policies;
    }

    /** Hostname is lowercased with any trailing dot removed. */
    public static function normalizeHostname(string $hostname): string
    {
        return rtrim(strtolower(trim($hostname)), '.');
    }

    public static function hostnameFromUrl(string $url): string
    {
        $host = parse_url($url, PHP_URL_HOST);
        if (!is_string($host)) {
            return '';
        }
        return self::normalizeHostname($host);
    }

    /**
     * Return the matching policy for a hostname, or null when defaults apply.
     */
    public function matchHost(string $hostname): ?Policy
    {
        $host = self::normalizeHostname($hostname);
        if ($host === '') {
            return null;
        }

        $exact = null;
        $suffix = null;
        $suffixLength = -1;

        foreach ($this->policies as $policy) {
            $domain = self::normalizeHostname($policy->domain);
            if ($domain === '') {
                continue;
            }
            if ($policy->match === 'exact') {
                if ($host === $domain && $exact === null) {
                    $exact = $policy;
                }
                continue;
            }
            $matches = $host === $domain || str_ends_with($host, '.' . $domain);
            if ($matches) {
                $length = strlen($domain);
                if ($length > $suffixLength) {
                    $suffix = $policy;
                    $suffixLength = $length;
                }
            }
        }

        return $exact !== null ? $exact : $suffix;
    }

    public function matchUrl(string $url): ?Policy
    {
        return $this->matchHost(self::hostnameFromUrl($url));
    }
}
