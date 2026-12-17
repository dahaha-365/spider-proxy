<?php

declare(strict_types=1);

namespace SpiderProxy\Contract;

use Psr\Http\Message\ResponseInterface;

/**
 * Public contract of the Spider Proxy PHP SDK client (plan section 6.6).
 */
interface SpiderProxyInterface
{
    public function get(string $url, array $options = []): ResponseInterface;

    public function post(string $url, array $options = []): ResponseInterface;

    public function request(string $method, string $url, array $options = []): ResponseInterface;

    /**
     * Configured proxy nodes in file order.
     *
     * @return array<int, array{id: string, region: ?string, endpoint: string, enabled: bool, weight: int|float}>
     */
    public function nodes(): array;

    /**
     * Per-node health snapshots keyed by node id.
     *
     * @return array<string, array<string, mixed>>
     */
    public function health(): array;

    /**
     * Client request counters plus per-node health snapshots.
     *
     * @return array<string, mixed>
     */
    public function stats(): array;

    public function close(): void;
}
