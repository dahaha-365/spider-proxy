<?php

declare(strict_types=1);

namespace SpiderProxy\Registry;

use SpiderProxy\Exception\ConfigError;
use SpiderProxy\Models\NodeMetrics;
use SpiderProxy\Models\NodeState;
use SpiderProxy\Models\ProxyNode;

/**
 * In-memory node registry. Holds node configuration (file order) and the
 * mutable health metrics for each node. No database or shared store.
 */
final class NodeRegistry
{
    /** @var array<string, ProxyNode> */
    private array $nodes = [];

    /** @var array<string, NodeMetrics> */
    private array $metrics = [];

    /**
     * @param ProxyNode[] $nodes
     */
    public function __construct(array $nodes = [])
    {
        foreach ($nodes as $node) {
            if (!$node instanceof ProxyNode) {
                throw new ConfigError('NodeRegistry expects ProxyNode instances');
            }
            $this->add($node);
        }
    }

    /**
     * @param array<int, array<string, mixed>|ProxyNode> $nodes
     */
    public static function fromArrays(array $nodes): self
    {
        $registry = new self();
        foreach ($nodes as $node) {
            $registry->add($node instanceof ProxyNode ? $node : ProxyNode::fromArray($node));
        }
        return $registry;
    }

    public function add(ProxyNode $node): void
    {
        if (isset($this->nodes[$node->id])) {
            throw new ConfigError(sprintf('Duplicate node id "%s"', $node->id));
        }
        $this->nodes[$node->id] = $node;
        $this->metrics[$node->id] = new NodeMetrics(
            $node->id,
            $node->enabled ? NodeState::Healthy : NodeState::Disabled
        );
    }

    public function has(string $id): bool
    {
        return isset($this->nodes[$id]);
    }

    public function get(string $id): ?ProxyNode
    {
        return $this->nodes[$id] ?? null;
    }

    /**
     * Nodes in file/insertion order.
     *
     * @return ProxyNode[]
     */
    public function all(): array
    {
        return array_values($this->nodes);
    }

    /**
     * Nodes ordered by id ascending (byte-wise UTF-8).
     *
     * @return ProxyNode[]
     */
    public function sorted(): array
    {
        $nodes = array_values($this->nodes);
        usort($nodes, static function (ProxyNode $a, ProxyNode $b): int {
            return strcmp($a->id, $b->id);
        });
        return $nodes;
    }

    /**
     * @return array<string, NodeMetrics>
     */
    public function allMetrics(): array
    {
        return $this->metrics;
    }

    public function metricsFor(string $id): NodeMetrics
    {
        if (!isset($this->metrics[$id])) {
            throw new ConfigError(sprintf('Unknown node id "%s"', $id));
        }
        return $this->metrics[$id];
    }

    /** Replace the metrics for an existing node (used to seed health state). */
    public function seedMetrics(string $id, NodeMetrics $metrics): void
    {
        if (!isset($this->nodes[$id])) {
            throw new ConfigError(sprintf('Cannot seed metrics for unknown node "%s"', $id));
        }
        $this->metrics[$id] = $metrics;
    }

    public function count(): int
    {
        return count($this->nodes);
    }

    /**
     * @return array<string, array<string, mixed>>
     */
    public function healthSnapshots(): array
    {
        $snapshots = [];
        foreach ($this->metrics as $id => $metrics) {
            $snapshots[$id] = $metrics->toArray();
        }
        return $snapshots;
    }
}
