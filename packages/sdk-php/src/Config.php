<?php

declare(strict_types=1);

namespace SpiderProxy;

use SpiderProxy\Exception\ConfigError;
use SpiderProxy\Models\Policy;
use SpiderProxy\Models\PolicyDefaults;
use SpiderProxy\Models\ProxyNode;
use SpiderProxy\Models\SchedulerConfig;
use SpiderProxy\Models\Strategy;
use SpiderProxy\Retry\RetryPolicy;
use SpiderProxy\Support\Numbers;
use SpiderProxy\Support\Yaml;

/**
 * Configuration loader and normaliser implementing docs/configuration.md.
 *
 * normalized() returns exactly the shape of tests/fixtures/config/expected.json:
 *   ['config' => [...], 'nodes' => [...], 'policyDefaults' => [...], 'policies' => [...]]
 */
final class Config
{
    private const CLIENT_KEYS = ['timeoutMs', 'maxRetries', 'strict', 'strategy', 'concurrency'];
    private const CONCURRENCY_KEYS = ['maxGlobal', 'maxPerNode'];
    private const AUTH_KEYS = ['keyId', 'secretEnv', 'secret'];
    private const HEALTH_KEYS = ['activeProbe', 'passiveTracking'];
    private const RETRY_KEYS = ['retryableMethods', 'retryableStatuses', 'maxAttempts', 'backoffBaseMs', 'backoffMaxMs', 'jitter'];
    private const LOGGING_KEYS = ['level', 'requestMetrics', 'sensitiveHeaders'];
    private const POLICY_DEFAULTS_KEYS = ['strategy', 'timeoutMs', 'maxRetries', 'affinity'];
    private const POLICY_KEYS = ['domain', 'match', 'strategy', 'timeoutMs', 'maxRetries', 'affinity', 'preferredRegions'];

    /** @var array<string, mixed> */
    private array $config;

    /** @var array<int, array<string, mixed>> */
    private array $nodes;

    /** @var array<string, mixed> */
    private array $policyDefaults;

    /** @var array<int, array<string, mixed>> */
    private array $policies;

    private int $policyVersion;
    private ?string $baseDir;
    private ?string $secretOverride;

    /**
     * @param array<string, mixed> $config
     * @param array<int, array<string, mixed>> $nodes
     * @param array<string, mixed> $policyDefaults
     * @param array<int, array<string, mixed>> $policies
     */
    private function __construct(
        array $config,
        array $nodes,
        array $policyDefaults,
        array $policies,
        int $policyVersion,
        ?string $baseDir,
        ?string $secretOverride
    ) {
        $this->config = $config;
        $this->nodes = $nodes;
        $this->policyDefaults = $policyDefaults;
        $this->policies = $policies;
        $this->policyVersion = $policyVersion;
        $this->baseDir = $baseDir;
        $this->secretOverride = $secretOverride;
    }

    /**
     * Load a main config YAML file. Relative nodesFile/policiesFile paths are
     * resolved against the directory of this file.
     *
     * @param array<string, mixed> $options baseDir?, secret?
     */
    public static function fromFile(string $path, array $options = []): self
    {
        $document = Yaml::parseFile($path);
        $resolved = realpath($path);
        $baseDir = $resolved !== false ? dirname($resolved) : dirname($path);
        $options['baseDir'] = $options['baseDir'] ?? $baseDir;
        $options['requireVersion'] = true;
        return self::fromArray($document, $options);
    }

    /**
     * Build from a config array. Supports the file layout plus inline
     * "nodes", "policies", "policyDefaults", "keyId" and "secret" keys.
     *
     * @param array<string, mixed> $input
     * @param array<string, mixed> $options baseDir?, secret?, requireVersion?, nodes?, policies?, policyDefaults?
     */
    public static function fromArray(array $input, array $options = []): self
    {
        $baseDir = isset($options['baseDir']) && is_string($options['baseDir']) && $options['baseDir'] !== ''
            ? $options['baseDir']
            : null;
        $requireVersion = (bool) ($options['requireVersion'] ?? false);

        $document = $input;
        if (!isset($document['auth']) || !is_array($document['auth'])) {
            $document['auth'] = [];
        }
        if (!isset($document['auth']['keyId']) && isset($document['keyId']) && is_string($document['keyId'])) {
            $document['auth']['keyId'] = $document['keyId'];
        }

        $secretOverride = null;
        if (array_key_exists('secret', $options) && $options['secret'] !== null) {
            if (!is_string($options['secret'])) {
                throw new ConfigError('secret option must be a string');
            }
            $secretOverride = $options['secret'];
        } elseif (isset($document['secret']) && is_string($document['secret'])) {
            $secretOverride = $document['secret'];
        }

        if ($requireVersion && !array_key_exists('version', $document)) {
            throw new ConfigError('Configuration version is required and must be 1');
        }
        if (!array_key_exists('version', $document)) {
            $document['version'] = 1;
        }

        $config = self::normalizeMain($document);

        $nodes = [];
        if (isset($options['nodes']) && is_array($options['nodes'])) {
            $nodes = self::normalizeNodesList($options['nodes'], 'options.nodes');
        } elseif (isset($document['nodes']) && is_array($document['nodes'])) {
            $nodes = self::normalizeNodesList($document['nodes'], 'nodes');
        } elseif ($config['nodesFile'] !== null) {
            $nodesPath = self::resolvePath($baseDir, (string) $config['nodesFile']);
            $nodesDocument = Yaml::parseFile($nodesPath);
            if (($nodesDocument['version'] ?? null) !== 1) {
                throw new ConfigError(sprintf('Nodes file version must be 1: %s', $nodesPath));
            }
            $list = $nodesDocument['nodes'] ?? null;
            if (!is_array($list)) {
                throw new ConfigError(sprintf('Nodes file must contain a "nodes" list: %s', $nodesPath));
            }
            $nodes = self::normalizeNodesList($list, $nodesPath);
        }

        $policyVersion = 1;
        $rawPolicyDefaults = [];
        $rawPolicies = [];

        if (isset($options['policies']) && is_array($options['policies'])) {
            $rawPolicies = array_values($options['policies']);
            if (isset($options['policyDefaults']) && is_array($options['policyDefaults'])) {
                $rawPolicyDefaults = $options['policyDefaults'];
            }
        } elseif (isset($document['policies']) && is_array($document['policies'])) {
            $rawPolicies = array_values($document['policies']);
            if (isset($document['policyDefaults']) && is_array($document['policyDefaults'])) {
                $rawPolicyDefaults = $document['policyDefaults'];
            }
        } elseif ($config['policiesFile'] !== null) {
            $policiesPath = self::resolvePath($baseDir, (string) $config['policiesFile']);
            $policiesDocument = Yaml::parseFile($policiesPath);
            if (($policiesDocument['version'] ?? null) !== 1) {
                throw new ConfigError(sprintf('Policies file version must be 1: %s', $policiesPath));
            }
            $policyVersion = (int) $policiesDocument['version'];
            if (isset($policiesDocument['defaults']) && is_array($policiesDocument['defaults'])) {
                $rawPolicyDefaults = $policiesDocument['defaults'];
            }
            $list = $policiesDocument['policies'] ?? [];
            if (!is_array($list)) {
                throw new ConfigError(sprintf('Policies file "policies" must be a list: %s', $policiesPath));
            }
            $rawPolicies = array_values($list);
        }

        [$policyDefaults, $policies] = self::normalizePolicies($config['client'], $rawPolicyDefaults, $rawPolicies);

        return new self($config, $nodes, $policyDefaults, $policies, $policyVersion, $baseDir, $secretOverride);
    }

    /**
     * @return array{config: array<string, mixed>, nodes: array<int, array<string, mixed>>, policyDefaults: array<string, mixed>, policies: array<int, array<string, mixed>>}
     */
    public function normalized(): array
    {
        return [
            'config' => $this->config,
            'nodes' => $this->nodes,
            'policyDefaults' => $this->policyDefaults,
            'policies' => $this->policies,
        ];
    }

    /**
     * @return array<string, mixed>
     */
    public function configArray(): array
    {
        return $this->config;
    }

    /**
     * @return array<int, array<string, mixed>>
     */
    public function nodes(): array
    {
        return $this->nodes;
    }

    /**
     * @return array<string, mixed>
     */
    public function policyDefaults(): array
    {
        return $this->policyDefaults;
    }

    /**
     * @return array<int, array<string, mixed>>
     */
    public function policies(): array
    {
        return $this->policies;
    }

    public function policyVersion(): int
    {
        return $this->policyVersion;
    }

    public function baseDir(): ?string
    {
        return $this->baseDir;
    }

    public function nodesFilePath(): ?string
    {
        $file = $this->config['nodesFile'];
        return is_string($file) ? self::resolvePath($this->baseDir, $file) : null;
    }

    public function policiesFilePath(): ?string
    {
        $file = $this->config['policiesFile'];
        return is_string($file) ? self::resolvePath($this->baseDir, $file) : null;
    }

    public function keyId(): string
    {
        return (string) $this->config['auth']['keyId'];
    }

    /**
     * Resolve the HMAC secret: explicit option > literal auth.secret > env var
     * named by auth.secretEnv.
     */
    public function secret(): ?string
    {
        if ($this->secretOverride !== null && $this->secretOverride !== '') {
            return $this->secretOverride;
        }
        $literal = $this->config['auth']['secret'] ?? null;
        if (is_string($literal) && $literal !== '') {
            return $literal;
        }
        $envName = $this->config['auth']['secretEnv'] ?? '';
        if (is_string($envName) && $envName !== '') {
            $value = getenv($envName);
            if (is_string($value) && $value !== '') {
                return $value;
            }
        }
        return null;
    }

    /**
     * @return ProxyNode[]
     */
    public function nodeObjects(): array
    {
        $objects = [];
        foreach ($this->nodes as $node) {
            $objects[] = ProxyNode::fromArray($node);
        }
        return $objects;
    }

    public function policyDefaultsObject(): PolicyDefaults
    {
        return new PolicyDefaults(
            (string) $this->policyDefaults['strategy'],
            (int) $this->policyDefaults['timeoutMs'],
            (int) $this->policyDefaults['maxRetries'],
            (bool) $this->policyDefaults['affinity']
        );
    }

    /**
     * @return Policy[]
     */
    public function policyObjects(): array
    {
        $defaults = $this->policyDefaultsObject();
        $objects = [];
        foreach ($this->policies as $policy) {
            $objects[] = Policy::fromArray($policy, $defaults);
        }
        return $objects;
    }

    /**
     * @param array<string, mixed> $document
     *
     * @return array<string, mixed>
     */
    private static function normalizeMain(array $document): array
    {
        $version = $document['version'] ?? null;
        if ($version !== 1) {
            throw new ConfigError('Configuration version must be 1');
        }

        // auth
        $authIn = $document['auth'] ?? [];
        if (!is_array($authIn)) {
            throw new ConfigError('auth must be a mapping');
        }
        self::assertKnownKeys($authIn, self::AUTH_KEYS, 'auth');
        $keyId = $authIn['keyId'] ?? null;
        if (!is_string($keyId) || trim($keyId) === '') {
            throw new ConfigError('auth.keyId is required and must be a non-empty string');
        }
        $secretEnv = $authIn['secretEnv'] ?? 'SPIDER_PROXY_SECRET';
        if (!is_string($secretEnv) || $secretEnv === '') {
            throw new ConfigError('auth.secretEnv must be a non-empty string');
        }
        $secret = $authIn['secret'] ?? null;
        if ($secret !== null && !is_string($secret)) {
            throw new ConfigError('auth.secret must be a string');
        }

        // client
        $clientIn = $document['client'] ?? [];
        if (!is_array($clientIn)) {
            throw new ConfigError('client must be a mapping');
        }
        self::assertKnownKeys($clientIn, self::CLIENT_KEYS, 'client');
        $concurrencyIn = $clientIn['concurrency'] ?? [];
        if (!is_array($concurrencyIn)) {
            throw new ConfigError('client.concurrency must be a mapping');
        }
        self::assertKnownKeys($concurrencyIn, self::CONCURRENCY_KEYS, 'client.concurrency');

        $strategy = $clientIn['strategy'] ?? 'auto';
        if (!is_string($strategy)) {
            throw new ConfigError('client.strategy must be a string');
        }
        Strategy::assertValid($strategy);

        $client = [
            'timeoutMs' => self::intOption($clientIn, 'timeoutMs', 25000, 100, null, 'client.timeoutMs'),
            'maxRetries' => self::intOption($clientIn, 'maxRetries', 2, 0, null, 'client.maxRetries'),
            'strict' => self::boolOption($clientIn, 'strict', true, 'client.strict'),
            'strategy' => $strategy,
            'concurrency' => [
                'maxGlobal' => self::intOption($concurrencyIn, 'maxGlobal', 20, 1, null, 'client.concurrency.maxGlobal'),
                'maxPerNode' => self::intOption($concurrencyIn, 'maxPerNode', 5, 1, null, 'client.concurrency.maxPerNode'),
            ],
        ];

        // nodesFile / policiesFile
        $nodesFile = $document['nodesFile'] ?? null;
        if ($nodesFile !== null && (!is_string($nodesFile) || trim($nodesFile) === '')) {
            throw new ConfigError('nodesFile must be a non-empty string or null');
        }
        $policiesFile = $document['policiesFile'] ?? null;
        if ($policiesFile !== null && (!is_string($policiesFile) || trim($policiesFile) === '')) {
            throw new ConfigError('policiesFile must be a non-empty string or null');
        }

        // scheduler
        $schedulerIn = $document['scheduler'] ?? [];
        if (!is_array($schedulerIn)) {
            throw new ConfigError('scheduler must be a mapping');
        }
        self::assertKnownKeys($schedulerIn, array_keys(SchedulerConfig::defaultsArray()), 'scheduler');
        $sd = SchedulerConfig::defaultsArray();
        $scheduler = [
            'minSamples' => self::intOption($schedulerIn, 'minSamples', (int) $sd['minSamples'], 1, null, 'scheduler.minSamples'),
            'sampleWindow' => self::intOption($schedulerIn, 'sampleWindow', (int) $sd['sampleWindow'], 1, null, 'scheduler.sampleWindow'),
            'failureThreshold' => self::numberOption($schedulerIn, 'failureThreshold', $sd['failureThreshold'], 0.0, false, 1.0, 'scheduler.failureThreshold'),
            'cooldownMs' => self::intOption($schedulerIn, 'cooldownMs', (int) $sd['cooldownMs'], 0, null, 'scheduler.cooldownMs'),
            'recoverySuccesses' => self::intOption($schedulerIn, 'recoverySuccesses', (int) $sd['recoverySuccesses'], 1, null, 'scheduler.recoverySuccesses'),
            'targetLatencyMs' => self::numberOption($schedulerIn, 'targetLatencyMs', $sd['targetLatencyMs'], 0.0, true, null, 'scheduler.targetLatencyMs'),
            'latencyAlpha' => self::numberOption($schedulerIn, 'latencyAlpha', $sd['latencyAlpha'], 0.0, true, 1.0, 'scheduler.latencyAlpha'),
            'betaAlpha' => self::numberOption($schedulerIn, 'betaAlpha', $sd['betaAlpha'], 0.0, false, null, 'scheduler.betaAlpha'),
            'betaBeta' => self::numberOption($schedulerIn, 'betaBeta', $sd['betaBeta'], 0.0, false, null, 'scheduler.betaBeta'),
            'openAfterConsecutiveFailures' => self::intOption($schedulerIn, 'openAfterConsecutiveFailures', (int) $sd['openAfterConsecutiveFailures'], 1, null, 'scheduler.openAfterConsecutiveFailures'),
        ];

        // health
        $healthIn = $document['health'] ?? [];
        if (!is_array($healthIn)) {
            throw new ConfigError('health must be a mapping');
        }
        self::assertKnownKeys($healthIn, self::HEALTH_KEYS, 'health');
        $health = [
            'activeProbe' => self::boolOption($healthIn, 'activeProbe', false, 'health.activeProbe'),
            'passiveTracking' => self::boolOption($healthIn, 'passiveTracking', true, 'health.passiveTracking'),
        ];

        // retry
        $retryIn = $document['retry'] ?? [];
        if (!is_array($retryIn)) {
            throw new ConfigError('retry must be a mapping');
        }
        self::assertKnownKeys($retryIn, self::RETRY_KEYS, 'retry');
        $methods = RetryPolicy::DEFAULT_METHODS;
        if (array_key_exists('retryableMethods', $retryIn) && $retryIn['retryableMethods'] !== null) {
            if (!is_array($retryIn['retryableMethods'])) {
                throw new ConfigError('retry.retryableMethods must be an array of strings');
            }
            $methods = [];
            foreach ($retryIn['retryableMethods'] as $method) {
                if (!is_string($method) || trim($method) === '') {
                    throw new ConfigError('retry.retryableMethods must contain non-empty strings');
                }
                $methods[] = strtoupper($method);
            }
        }
        $statuses = RetryPolicy::DEFAULT_STATUSES;
        if (array_key_exists('retryableStatuses', $retryIn) && $retryIn['retryableStatuses'] !== null) {
            if (!is_array($retryIn['retryableStatuses'])) {
                throw new ConfigError('retry.retryableStatuses must be an array of integers');
            }
            $statuses = [];
            foreach ($retryIn['retryableStatuses'] as $status) {
                if (!is_int($status) && !(is_float($status) && floor($status) === $status)) {
                    throw new ConfigError('retry.retryableStatuses must contain integers');
                }
                $intStatus = (int) $status;
                if ($intStatus < 100 || $intStatus > 599) {
                    throw new ConfigError('retry.retryableStatuses values must be HTTP status codes');
                }
                $statuses[] = $intStatus;
            }
        }
        $retry = [
            'retryableMethods' => $methods,
            'retryableStatuses' => $statuses,
            'maxAttempts' => self::intOption($retryIn, 'maxAttempts', 3, 1, null, 'retry.maxAttempts'),
            'backoffBaseMs' => self::intOption($retryIn, 'backoffBaseMs', 200, 0, null, 'retry.backoffBaseMs'),
            'backoffMaxMs' => self::intOption($retryIn, 'backoffMaxMs', 3000, 0, null, 'retry.backoffMaxMs'),
            'jitter' => self::boolOption($retryIn, 'jitter', true, 'retry.jitter'),
        ];

        // logging
        $loggingIn = $document['logging'] ?? [];
        if (!is_array($loggingIn)) {
            throw new ConfigError('logging must be a mapping');
        }
        self::assertKnownKeys($loggingIn, self::LOGGING_KEYS, 'logging');
        $level = $loggingIn['level'] ?? 'INFO';
        if (!is_string($level) || trim($level) === '') {
            throw new ConfigError('logging.level must be a non-empty string');
        }
        $logging = [
            'level' => $level,
            'requestMetrics' => self::boolOption($loggingIn, 'requestMetrics', true, 'logging.requestMetrics'),
            'sensitiveHeaders' => self::boolOption($loggingIn, 'sensitiveHeaders', false, 'logging.sensitiveHeaders'),
        ];

        return [
            'version' => 1,
            'client' => $client,
            'auth' => [
                'keyId' => $keyId,
                'secretEnv' => $secretEnv,
                'secret' => $secret,
            ],
            'nodesFile' => $nodesFile,
            'policiesFile' => $policiesFile,
            'scheduler' => $scheduler,
            'health' => $health,
            'retry' => $retry,
            'logging' => $logging,
        ];
    }

    /**
     * @param array<string, mixed> $client normalized client config
     * @param array<string, mixed> $rawDefaults
     * @param array<int|string, mixed> $rawPolicies
     *
     * @return array{0: array<string, mixed>, 1: array<int, array<string, mixed>>}
     */
    private static function normalizePolicies(array $client, array $rawDefaults, array $rawPolicies): array
    {
        self::assertKnownKeys($rawDefaults, self::POLICY_DEFAULTS_KEYS, 'policies.defaults');

        if (array_key_exists('strategy', $rawDefaults) && $rawDefaults['strategy'] !== null) {
            if (!is_string($rawDefaults['strategy'])) {
                throw new ConfigError('policies.defaults.strategy must be a string');
            }
            Strategy::assertValid($rawDefaults['strategy']);
        }
        if (array_key_exists('timeoutMs', $rawDefaults) && $rawDefaults['timeoutMs'] !== null) {
            self::assertIntRange($rawDefaults['timeoutMs'], 'policies.defaults.timeoutMs', 1000, 24000);
        }
        if (array_key_exists('maxRetries', $rawDefaults) && $rawDefaults['maxRetries'] !== null) {
            self::assertIntRange($rawDefaults['maxRetries'], 'policies.defaults.maxRetries', 0, 10);
        }
        if (array_key_exists('affinity', $rawDefaults) && $rawDefaults['affinity'] !== null && !is_bool($rawDefaults['affinity'])) {
            throw new ConfigError('policies.defaults.affinity must be a boolean');
        }

        $policyDefaults = [
            'strategy' => $rawDefaults['strategy'] ?? $client['strategy'],
            'timeoutMs' => isset($rawDefaults['timeoutMs']) ? (int) $rawDefaults['timeoutMs'] : (int) $client['timeoutMs'],
            'maxRetries' => isset($rawDefaults['maxRetries']) ? (int) $rawDefaults['maxRetries'] : (int) $client['maxRetries'],
            'affinity' => $rawDefaults['affinity'] ?? false,
        ];

        $defaultsObject = new PolicyDefaults(
            (string) $policyDefaults['strategy'],
            (int) $policyDefaults['timeoutMs'],
            (int) $policyDefaults['maxRetries'],
            (bool) $policyDefaults['affinity']
        );

        $policies = [];
        foreach ($rawPolicies as $entry) {
            if (!is_array($entry)) {
                throw new ConfigError('Policy entry must be a mapping');
            }
            self::assertKnownKeys($entry, self::POLICY_KEYS, 'policies[]');

            if (array_key_exists('strategy', $entry) && $entry['strategy'] !== null) {
                if (!is_string($entry['strategy'])) {
                    throw new ConfigError('Policy strategy must be a string');
                }
                Strategy::assertValid($entry['strategy']);
            }
            if (array_key_exists('timeoutMs', $entry) && $entry['timeoutMs'] !== null) {
                self::assertIntRange($entry['timeoutMs'], 'policies[].timeoutMs', 1000, 24000);
            }
            if (array_key_exists('maxRetries', $entry) && $entry['maxRetries'] !== null) {
                self::assertIntRange($entry['maxRetries'], 'policies[].maxRetries', 0, 10);
            }

            $policy = Policy::fromArray($entry, $defaultsObject);
            Strategy::assertValid($policy->strategy);
            $policies[] = $policy->toArray();
        }

        return [$policyDefaults, $policies];
    }

    /**
     * @param array<int|string, mixed> $list
     *
     * @return array<int, array<string, mixed>>
     */
    private static function normalizeNodesList(array $list, string $source): array
    {
        $nodes = [];
        $seen = [];
        foreach ($list as $entry) {
            if (!is_array($entry)) {
                throw new ConfigError(sprintf('Node entry must be a mapping (%s)', $source));
            }
            $id = $entry['id'] ?? null;
            if (!is_string($id) || trim($id) === '') {
                throw new ConfigError(sprintf('Node entry requires a non-empty string id (%s)', $source));
            }
            if (isset($seen[$id])) {
                throw new ConfigError(sprintf('Duplicate node id "%s"', $id));
            }
            $seen[$id] = true;

            $endpoint = $entry['endpoint'] ?? null;
            if (!is_string($endpoint) || trim($endpoint) === '') {
                throw new ConfigError(sprintf('Node "%s" requires a non-empty string endpoint', $id));
            }
            if (preg_match('#^https?://#i', $endpoint) !== 1) {
                throw new ConfigError(sprintf('Node "%s" endpoint must be an http(s) URL', $id));
            }
            $region = $entry['region'] ?? null;
            if ($region !== null && !is_string($region)) {
                throw new ConfigError(sprintf('Node "%s" region must be a string or null', $id));
            }
            $enabled = $entry['enabled'] ?? true;
            if (!is_bool($enabled)) {
                throw new ConfigError(sprintf('Node "%s" enabled must be a boolean', $id));
            }
            $weightRaw = $entry['weight'] ?? 100;
            if (!is_int($weightRaw) && !is_float($weightRaw)) {
                throw new ConfigError(sprintf('Node "%s" weight must be a number', $id));
            }
            if ($weightRaw < 0 || $weightRaw > 1000) {
                throw new ConfigError(sprintf('Node "%s" weight must be between 0 and 1000', $id));
            }

            $nodes[] = [
                'id' => $id,
                'region' => $region,
                'endpoint' => $endpoint,
                'enabled' => $enabled,
                'weight' => Numbers::clean($weightRaw),
            ];
        }
        return $nodes;
    }

    /**
     * @param array<string, mixed> $data
     * @param string[] $allowed
     */
    private static function assertKnownKeys(array $data, array $allowed, string $section): void
    {
        foreach (array_keys($data) as $key) {
            if (!in_array((string) $key, $allowed, true)) {
                throw new ConfigError(sprintf('Unknown configuration key "%s" in %s', (string) $key, $section));
            }
        }
    }

    /**
     * @param array<string, mixed> $data
     */
    private static function intOption(
        array $data,
        string $key,
        int $default,
        int $min,
        ?int $max,
        string $name
    ): int {
        if (!array_key_exists($key, $data) || $data[$key] === null) {
            return $default;
        }
        $value = $data[$key];
        if (is_int($value)) {
            $int = $value;
        } elseif (is_float($value) && floor($value) === $value) {
            $int = (int) $value;
        } else {
            throw new ConfigError(sprintf('%s must be an integer', $name));
        }
        if ($int < $min) {
            throw new ConfigError(sprintf('%s must be at least %d', $name, $min));
        }
        if ($max !== null && $int > $max) {
            throw new ConfigError(sprintf('%s must be at most %d', $name, $max));
        }
        return $int;
    }

    /**
     * @param array<string, mixed> $data
     */
    private static function boolOption(array $data, string $key, bool $default, string $name): bool
    {
        if (!array_key_exists($key, $data) || $data[$key] === null) {
            return $default;
        }
        if (!is_bool($data[$key])) {
            throw new ConfigError(sprintf('%s must be a boolean', $name));
        }
        return $data[$key];
    }

    /**
     * @param array<string, mixed> $data
     */
    private static function numberOption(
        array $data,
        string $key,
        int|float $default,
        ?float $min,
        bool $minExclusive,
        ?float $max,
        string $name
    ): int|float {
        if (!array_key_exists($key, $data) || $data[$key] === null) {
            return $default;
        }
        $value = $data[$key];
        if (!is_int($value) && !is_float($value)) {
            throw new ConfigError(sprintf('%s must be a number', $name));
        }
        $float = (float) $value;
        if (!is_finite($float)) {
            throw new ConfigError(sprintf('%s must be a finite number', $name));
        }
        if ($min !== null) {
            if ($minExclusive ? $float <= $min : $float < $min) {
                throw new ConfigError(sprintf(
                    '%s must be %s %s',
                    $name,
                    $minExclusive ? 'greater than' : 'at least',
                    (string) $min
                ));
            }
        }
        if ($max !== null && $float > $max) {
            throw new ConfigError(sprintf('%s must be at most %s', $name, (string) $max));
        }
        return Numbers::clean($value);
    }

    private static function assertIntRange(mixed $value, string $name, int $min, int $max): void
    {
        if (!is_int($value) && !(is_float($value) && floor($value) === $value)) {
            throw new ConfigError(sprintf('%s must be an integer', $name));
        }
        $int = (int) $value;
        if ($int < $min || $int > $max) {
            throw new ConfigError(sprintf('%s must be between %d and %d', $name, $min, $max));
        }
    }

    private static function resolvePath(?string $baseDir, string $path): string
    {
        if (self::isAbsolutePath($path)) {
            return $path;
        }
        if ($baseDir === null || $baseDir === '') {
            return $path;
        }
        return rtrim($baseDir, '/') . '/' . $path;
    }

    private static function isAbsolutePath(string $path): bool
    {
        return str_starts_with($path, '/') || preg_match('#^[A-Za-z]:[\\/]#', $path) === 1;
    }
}
