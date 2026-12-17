<?php

declare(strict_types=1);

namespace SpiderProxy;

use GuzzleHttp\Promise\Create;
use GuzzleHttp\Promise\PromiseInterface;
use Psr\Http\Message\ResponseInterface;
use Psr\Log\LoggerInterface;
use Psr\Log\NullLogger;
use SpiderProxy\Auth\Signer;
use SpiderProxy\Contract\SpiderProxyInterface;
use SpiderProxy\Exception\ConfigError;
use SpiderProxy\Exception\ErrorCatalog;
use SpiderProxy\Exception\GatewayError;
use SpiderProxy\Exception\SpiderProxyError;
use SpiderProxy\Models\NodeMetrics;
use SpiderProxy\Models\ProxyNode;
use SpiderProxy\Models\ProxyRequest;
use SpiderProxy\Models\ProxyResponse;
use SpiderProxy\Models\ProxyStats;
use SpiderProxy\Models\SchedulerConfig;
use SpiderProxy\Models\Strategy;
use SpiderProxy\Policy\PolicyResolver;
use SpiderProxy\Registry\NodeRegistry;
use SpiderProxy\Retry\RetryPolicy;
use SpiderProxy\Scheduler\Scheduler;
use SpiderProxy\Transport\GuzzleTransport;
use SpiderProxy\Transport\TransportException;
use SpiderProxy\Transport\TransportInterface;
use SpiderProxy\Transport\TransportResponse;

/**
 * Spider Proxy PHP SDK client (Protocol V1).
 *
 * The client keeps node selection, health tracking, domain policies,
 * session affinity, retries and HMAC signing local. It never contacts the
 * target website directly: every attempt goes to a gateway node.
 */
final class Client implements SpiderProxyInterface
{
    public const PROXY_PATH = '/v1/proxy';
    public const DEFAULT_MAX_REDIRECTS = 5;
    public const DEFAULT_MAX_RESPONSE_BYTES = 4194304;

    /**
     * Gateway error codes caused by the caller's request/credentials. They do
     * not change node health.
     */
    private const HEALTH_NEUTRAL_GATEWAY_CODES = [
        'AUTH_FAILED',
        'AUTH_TIMESTAMP_EXPIRED',
        'INVALID_REQUEST',
        'INVALID_URL',
        'SSRF_BLOCKED',
        'UNSUPPORTED_METHOD',
        'REQUEST_TOO_LARGE',
        'RESPONSE_TOO_LARGE',
        'TARGET_REDIRECT_BLOCKED',
        'LEGACY_DISABLED',
    ];

    private Config $config;
    private NodeRegistry $registry;
    private Scheduler $scheduler;
    private PolicyResolver $policyResolver;
    private RetryPolicy $retryPolicy;
    private SchedulerConfig $schedulerConfig;
    private TransportInterface $transport;
    private LoggerInterface $logger;
    private Signer $signer;
    private ProxyStats $stats;

    /** @var callable(): float */
    private $rng;

    /** @var callable(): int epoch milliseconds */
    private $clock;

    /** @var callable(int): void */
    private $sleeper;

    /** @var callable(): string */
    private $nonceGenerator;

    private bool $closed = false;

    /**
     * Runtime options: transport (TransportInterface), logger (LoggerInterface),
     * rng (callable(): float), clock (callable(): int ms),
     * sleeper (callable(int ms): void), nonceGenerator (callable(): string),
     * nodeMetrics (array<string, array> seed snapshots).
     *
     * @param array<string, mixed> $runtime
     */
    public function __construct(Config $config, array $runtime = [])
    {
        $this->config = $config;
        $configArray = $config->normalized()['config'];

        $this->schedulerConfig = SchedulerConfig::fromArray($configArray['scheduler']);
        $this->retryPolicy = RetryPolicy::fromArray($configArray['retry']);

        $this->rng = self::resolveCallable($runtime['rng'] ?? null, 'rng') ?? static function (): float {
            return random_int(0, 1000000000) / 1000000001.0;
        };
        $this->clock = self::resolveCallable($runtime['clock'] ?? null, 'clock') ?? static function (): int {
            return (int) floor(microtime(true) * 1000);
        };
        $this->sleeper = self::resolveCallable($runtime['sleeper'] ?? null, 'sleeper') ?? static function (int $delayMs): void {
            if ($delayMs > 0) {
                usleep($delayMs * 1000);
            }
        };
        $this->nonceGenerator = self::resolveCallable($runtime['nonceGenerator'] ?? null, 'nonceGenerator') ?? static function (): string {
            return bin2hex(random_bytes(16));
        };

        $transport = $runtime['transport'] ?? null;
        if ($transport !== null && !$transport instanceof TransportInterface) {
            throw new ConfigError('transport option must implement SpiderProxy\\Transport\\TransportInterface');
        }
        $this->transport = $transport ?? new GuzzleTransport();

        $logger = $runtime['logger'] ?? null;
        if ($logger !== null && !$logger instanceof LoggerInterface) {
            throw new ConfigError('logger option must implement Psr\\Log\\LoggerInterface');
        }
        $this->logger = $logger ?? new NullLogger();

        $secret = $config->secret();
        if (!is_string($secret) || $secret === '') {
            throw new ConfigError(
                'Missing proxy secret: set the environment variable named by auth.secretEnv, '
                . 'provide auth.secret, or pass the secret option'
            );
        }
        $this->signer = new Signer($config->keyId(), $secret);

        $this->registry = new NodeRegistry($config->nodeObjects());
        $this->policyResolver = new PolicyResolver(
            $config->policyVersion(),
            $config->policyDefaultsObject(),
            $config->policyObjects()
        );

        if (isset($runtime['nodeMetrics']) && is_array($runtime['nodeMetrics'])) {
            foreach ($runtime['nodeMetrics'] as $nodeId => $data) {
                if (!is_string($nodeId) || !is_array($data)) {
                    throw new ConfigError('nodeMetrics must map node ids to metric arrays');
                }
                $this->registry->seedMetrics($nodeId, NodeMetrics::fromArray($nodeId, $data));
            }
        }

        $this->scheduler = new Scheduler($this->registry, $this->schedulerConfig, $this->rng, $this->clock);
        $this->stats = new ProxyStats();
    }

    /**
     * Build a client from a config array (file layout plus inline "nodes",
     * "policies", "policyDefaults", "keyId", "secret") and runtime options.
     *
     * @param array<string, mixed> $options
     */
    public static function create(array $options = []): self
    {
        $config = Config::fromArray($options, [
            'secret' => array_key_exists('secret', $options) ? $options['secret'] : null,
            'baseDir' => $options['baseDir'] ?? null,
        ]);
        return new self($config, $options);
    }

    /**
     * Build a client from a YAML configuration file.
     *
     * @param array<string, mixed> $options runtime options plus optional secret
     */
    public static function fromFile(string $path, array $options = []): self
    {
        $config = Config::fromFile($path, [
            'secret' => array_key_exists('secret', $options) ? $options['secret'] : null,
        ]);
        return new self($config, $options);
    }

    public function config(): Config
    {
        return $this->config;
    }

    public function get(string $url, array $options = []): ResponseInterface
    {
        return $this->request('GET', $url, $options);
    }

    public function post(string $url, array $options = []): ResponseInterface
    {
        return $this->request('POST', $url, $options);
    }

    public function put(string $url, array $options = []): ResponseInterface
    {
        return $this->request('PUT', $url, $options);
    }

    public function patch(string $url, array $options = []): ResponseInterface
    {
        return $this->request('PATCH', $url, $options);
    }

    public function delete(string $url, array $options = []): ResponseInterface
    {
        return $this->request('DELETE', $url, $options);
    }

    public function head(string $url, array $options = []): ResponseInterface
    {
        return $this->request('HEAD', $url, $options);
    }

    public function getAsync(string $url, array $options = []): PromiseInterface
    {
        return $this->requestAsync('GET', $url, $options);
    }

    public function postAsync(string $url, array $options = []): PromiseInterface
    {
        return $this->requestAsync('POST', $url, $options);
    }

    /**
     * Execute a logical proxy request and wait for the target response.
     *
     * @param array<string, mixed> $options
     */
    public function request(string $method, string $url, array $options = []): ResponseInterface
    {
        $response = $this->requestAsync($method, $url, $options)->wait();
        if (!$response instanceof ResponseInterface) {
            throw new GatewayError('GATEWAY_INTERNAL_ERROR', 'Client produced an invalid response object');
        }
        return $response;
    }

    /**
     * Execute a logical proxy request asynchronously.
     *
     * @param array<string, mixed> $options
     *
     * @return PromiseInterface resolving to ProxyResponse
     */
    public function requestAsync(string $method, string $url, array $options = []): PromiseInterface
    {
        try {
            $ctx = $this->prepare($method, $url, $options);
        } catch (\Throwable $error) {
            return Create::rejectionFor($error);
        }
        return $this->attemptAsync($ctx, 1, null, null);
    }

    /**
     * @return array<int, array{id: string, region: ?string, endpoint: string, enabled: bool, weight: int|float}>
     */
    public function nodes(): array
    {
        $nodes = [];
        foreach ($this->registry->all() as $node) {
            $nodes[] = $node->toArray();
        }
        return $nodes;
    }

    /**
     * @return array<string, array<string, mixed>>
     */
    public function health(): array
    {
        return $this->registry->healthSnapshots();
    }

    /**
     * @return array<string, mixed>
     */
    public function stats(): array
    {
        return array_merge($this->stats->toArray(), [
            'nodes' => $this->registry->healthSnapshots(),
        ]);
    }

    /**
     * Release client resources. Subsequent requests fail with CLIENT_CLOSED.
     */
    public function close(): void
    {
        $this->closed = true;
        if (method_exists($this->transport, 'close')) {
            $this->transport->close();
        }
    }

    public function isClosed(): bool
    {
        return $this->closed;
    }

    /**
     * Normalise the logical request and resolve effective settings.
     *
     * @param array<string, mixed> $options
     *
     * @return array<string, mixed>
     */
    private function prepare(string $method, string $url, array $options): array
    {
        if ($this->closed) {
            throw ErrorCatalog::create('CLIENT_CLOSED', 'SpiderProxy client is closed');
        }

        $normalizedMethod = strtoupper(trim($method));
        if (!in_array($normalizedMethod, ProxyRequest::SUPPORTED_METHODS, true)) {
            throw ErrorCatalog::create('UNSUPPORTED_METHOD', sprintf('Unsupported HTTP method "%s"', $method), 405);
        }
        if (trim($url) === '') {
            throw ErrorCatalog::create('INVALID_URL', 'URL must not be empty', 400);
        }
        if (
            array_key_exists('json', $options) && $options['json'] !== null
            && array_key_exists('body', $options) && $options['body'] !== null
        ) {
            throw ErrorCatalog::create('INVALID_REQUEST', 'Provide either "body" or "json", not both', 400);
        }

        $hostname = PolicyResolver::hostnameFromUrl($url);
        $policy = $this->policyResolver->matchHost($hostname);
        $defaults = $this->policyResolver->defaults();

        // strategy = request.strategy ?? matchedPolicy.strategy ?? policyDefaults.strategy
        $strategy = self::option($options, ['strategy'], $policy !== null ? $policy->strategy : $defaults->strategy);
        if (!is_string($strategy)) {
            throw ErrorCatalog::create('INVALID_REQUEST', 'strategy option must be a string', 400);
        }
        Strategy::assertValid($strategy);

        // timeoutMs = request.timeoutMs ?? matchedPolicy.timeoutMs ?? policyDefaults.timeoutMs
        // ("timeout" is accepted as seconds, matching Guzzle conventions)
        if (array_key_exists('timeoutMs', $options) && $options['timeoutMs'] !== null) {
            if (!self::isIntLike($options['timeoutMs'])) {
                throw ErrorCatalog::create('INVALID_REQUEST', 'timeoutMs option must be an integer', 400);
            }
            $timeoutMs = (int) $options['timeoutMs'];
        } elseif (array_key_exists('timeout', $options) && $options['timeout'] !== null) {
            if (!is_int($options['timeout']) && !is_float($options['timeout'])) {
                throw ErrorCatalog::create('INVALID_REQUEST', 'timeout option must be a number of seconds', 400);
            }
            $timeoutMs = (int) round(((float) $options['timeout']) * 1000.0);
        } elseif ($policy !== null) {
            $timeoutMs = $policy->timeoutMs;
        } else {
            $timeoutMs = $defaults->timeoutMs;
        }
        if ($timeoutMs < 1) {
            throw ErrorCatalog::create('INVALID_REQUEST', 'timeoutMs must be a positive integer', 400);
        }

        // maxRetries = request.maxRetries ?? matchedPolicy.maxRetries ?? policyDefaults.maxRetries
        $maxRetriesRaw = self::option(
            $options,
            ['maxRetries', 'max_retries'],
            $policy !== null ? $policy->maxRetries : $defaults->maxRetries
        );
        if (!self::isIntLike($maxRetriesRaw)) {
            throw ErrorCatalog::create('INVALID_REQUEST', 'maxRetries option must be an integer', 400);
        }
        $maxRetries = max(0, (int) $maxRetriesRaw);
        $maxAttempts = min(1 + $maxRetries, $this->retryPolicy->maxAttempts());

        // affinity = matchedPolicy.affinity ?? policyDefaults.affinity
        $affinity = $policy !== null ? $policy->affinity : $defaults->affinity;
        $preferredRegions = $policy !== null ? $policy->preferredRegions : [];

        $region = self::option($options, ['region'], null);
        if ($region !== null && !is_string($region)) {
            throw ErrorCatalog::create('INVALID_REQUEST', 'region option must be a string or null', 400);
        }
        $sessionKey = self::option($options, ['sessionKey', 'session_key'], null);
        if ($sessionKey !== null && !is_string($sessionKey)) {
            throw ErrorCatalog::create('INVALID_REQUEST', 'sessionKey option must be a string or null', 400);
        }
        $idempotent = $options['idempotent'] ?? false;
        if (!is_bool($idempotent)) {
            throw ErrorCatalog::create('INVALID_REQUEST', 'idempotent option must be a boolean', 400);
        }

        $followRedirects = self::option($options, ['followRedirects', 'follow_redirects'], true);
        if (!is_bool($followRedirects)) {
            throw ErrorCatalog::create('INVALID_REQUEST', 'followRedirects option must be a boolean', 400);
        }
        $maxRedirectsRaw = self::option($options, ['maxRedirects', 'max_redirects'], self::DEFAULT_MAX_REDIRECTS);
        if (!self::isIntLike($maxRedirectsRaw)) {
            throw ErrorCatalog::create('INVALID_REQUEST', 'maxRedirects option must be an integer', 400);
        }
        $maxRedirects = max(0, min(ProxyRequest::MAX_REDIRECTS_LIMIT, (int) $maxRedirectsRaw));

        $maxResponseBytesRaw = self::option($options, ['maxResponseBytes', 'max_response_bytes'], self::DEFAULT_MAX_RESPONSE_BYTES);
        if (!self::isIntLike($maxResponseBytesRaw)) {
            throw ErrorCatalog::create('INVALID_REQUEST', 'maxResponseBytes option must be an integer', 400);
        }
        $maxResponseBytes = max(1, min(ProxyRequest::MAX_RESPONSE_BYTES_LIMIT, (int) $maxResponseBytesRaw));

        $headers = [];
        $rawHeaders = $options['headers'] ?? [];
        if (!is_array($rawHeaders)) {
            throw ErrorCatalog::create('INVALID_REQUEST', 'headers option must be an array', 400);
        }
        foreach ($rawHeaders as $name => $value) {
            $lower = strtolower(trim((string) $name));
            if ($lower === '') {
                continue;
            }
            if (is_array($value)) {
                $parts = [];
                foreach ($value as $item) {
                    $parts[] = (string) $item;
                }
                $headers[$lower] = implode(', ', $parts);
            } else {
                $headers[$lower] = (string) $value;
            }
        }

        $targetUrl = $url;
        if (isset($options['query']) && is_array($options['query']) && count($options['query']) > 0) {
            $queryString = http_build_query($options['query'], '', '&', PHP_QUERY_RFC3986);
            if ($queryString !== '') {
                $targetUrl .= (str_contains($targetUrl, '?') ? '&' : '?') . $queryString;
            }
        }

        $body = null;
        if (array_key_exists('json', $options) && $options['json'] !== null) {
            $encoded = json_encode($options['json'], JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
            if ($encoded === false) {
                throw ErrorCatalog::create('INVALID_REQUEST', 'Unable to JSON-encode request body: ' . json_last_error_msg(), 400);
            }
            $body = $encoded;
            if (!array_key_exists('content-type', $headers)) {
                $headers['content-type'] = 'application/json';
            }
        } elseif (array_key_exists('body', $options) && $options['body'] !== null) {
            $rawBody = $options['body'];
            if (is_resource($rawBody)) {
                $contents = stream_get_contents($rawBody);
                if ($contents === false) {
                    throw ErrorCatalog::create('INVALID_REQUEST', 'Unable to read request body stream', 400);
                }
                $body = $contents;
            } elseif (is_string($rawBody)) {
                $body = $rawBody;
            } else {
                throw ErrorCatalog::create('INVALID_REQUEST', 'body option must be a string or stream resource', 400);
            }
        }
        if ($body === '') {
            $body = null;
        }
        if ($body !== null && ($normalizedMethod === 'GET' || $normalizedMethod === 'HEAD')) {
            throw ErrorCatalog::create(
                'INVALID_REQUEST',
                sprintf('%s requests must not include a body', $normalizedMethod),
                400
            );
        }
        ksort($headers);

        $startMs = $this->nowMs();
        $this->stats->requests++;

        return [
            'method' => $normalizedMethod,
            'url' => $targetUrl,
            'hostname' => $hostname,
            'headers' => $headers,
            'body' => $body,
            'strategy' => $strategy,
            'timeoutMs' => $timeoutMs,
            'maxRetries' => $maxRetries,
            'maxAttempts' => $maxAttempts,
            'idempotent' => $idempotent,
            'region' => $region,
            'sessionKey' => $sessionKey,
            'affinity' => $affinity,
            'preferredRegions' => $preferredRegions,
            'policyVersion' => $this->policyResolver->version(),
            'followRedirects' => $followRedirects,
            'maxRedirects' => $maxRedirects,
            'maxResponseBytes' => $maxResponseBytes,
            'startMs' => $startMs,
            'deadline' => $startMs + $timeoutMs,
        ];
    }

    /**
     * Send one attempt and continue the retry pipeline based on its outcome.
     *
     * @param array<string, mixed> $ctx
     */
    private function attemptAsync(
        array $ctx,
        int $attempt,
        ?string $excludeNodeId,
        ?SpiderProxyError $lastError
    ): PromiseInterface {
        $now = $this->nowMs();
        $remainingMs = (int) $ctx['deadline'] - $now;
        if ($remainingMs <= 0) {
            return Create::rejectionFor($lastError !== null ? $lastError : $this->deadlineError());
        }

        try {
            $node = $this->selectNode($ctx, $excludeNodeId, $now);
        } catch (\Throwable $error) {
            return Create::rejectionFor($error);
        }

        $attemptTimeoutMs = (int) max(
            ProxyRequest::MIN_TIMEOUT_MS,
            min(ProxyRequest::MAX_TIMEOUT_MS, $remainingMs)
        );
        $wireRequest = new ProxyRequest(
            $ctx['method'],
            $ctx['url'],
            $ctx['headers'],
            $ctx['body'],
            $attemptTimeoutMs,
            $ctx['followRedirects'],
            $ctx['maxRedirects'],
            $ctx['maxResponseBytes']
        );

        try {
            $jsonBody = $wireRequest->toJson();
        } catch (\Throwable $error) {
            return Create::rejectionFor($error);
        }

        $timestampSeconds = intdiv($now, 1000);
        $nonce = $this->nextNonce();
        $signed = $this->signer->headersFor($jsonBody, $timestampSeconds, $nonce);
        $headers = $signed['headers'];
        $headers['Content-Type'] = 'application/json';
        $headers['Accept'] = 'application/json';

        $gatewayUrl = $node->endpointFor(self::PROXY_PATH);
        $timeoutSeconds = max(0.001, $remainingMs / 1000.0);
        $startedAt = $now;

        $this->stats->attempts++;
        if ($attempt > 1) {
            $this->stats->retries++;
        }
        $this->logger->debug('spider-proxy attempt', [
            'nodeId' => $node->id,
            'attempt' => $attempt,
            'method' => $ctx['method'],
        ]);

        try {
            $promise = $this->transport->sendAsync('POST', $gatewayUrl, $headers, $jsonBody, $timeoutSeconds);
        } catch (\Throwable $error) {
            $promise = Create::rejectionFor($error);
        }

        return $promise->then(
            function (mixed $response) use ($ctx, $attempt, $node, $startedAt): PromiseInterface|ProxyResponse {
                if (!$response instanceof TransportResponse) {
                    return Create::rejectionFor(new GatewayError(
                        'GATEWAY_INTERNAL_ERROR',
                        'Transport returned an invalid response'
                    ));
                }
                return $this->handleResponse($ctx, $attempt, $node, $response, $startedAt);
            },
            function (mixed $reason) use ($ctx, $attempt, $node): PromiseInterface {
                return $this->handleTransportError($ctx, $attempt, $node, $reason);
            }
        );
    }

    /**
     * @param array<string, mixed> $ctx
     */
    private function handleResponse(
        array $ctx,
        int $attempt,
        ProxyNode $node,
        TransportResponse $response,
        int $startedAt
    ): PromiseInterface|ProxyResponse {
        $now = $this->nowMs();
        $errorCodeHeader = $response->header('x-sp-error-code');

        if ($errorCodeHeader !== null && $errorCodeHeader !== '') {
            $error = $this->gatewayErrorFromResponse($response, $errorCodeHeader);
            $this->stats->gatewayErrors++;
            $this->logger->debug('spider-proxy gateway error', [
                'nodeId' => $node->id,
                'attempt' => $attempt,
                'code' => $error->errorCode(),
            ]);
            if (!in_array($error->errorCode(), self::HEALTH_NEUTRAL_GATEWAY_CODES, true)) {
                $this->registry->metricsFor($node->id)->recordFailure($now, $this->schedulerConfig);
            }
            $outcome = ['kind' => 'gateway_error', 'code' => $error->errorCode()];
            if ($this->retryPolicy->shouldRetry(
                $ctx['method'],
                $outcome,
                $attempt,
                $ctx['maxAttempts'],
                $ctx['idempotent'],
                $now >= $ctx['deadline']
            )) {
                return $this->scheduleRetry($ctx, $attempt, $node, $error, null, $startedAt);
            }
            return Create::rejectionFor($error);
        }

        // No X-SP-Error-Code: transparent target response.
        $this->stats->targetResponses++;
        $status = $response->statusCode;
        $metrics = $this->registry->metricsFor($node->id);
        $this->logger->debug('spider-proxy target response', [
            'nodeId' => $node->id,
            'attempt' => $attempt,
            'status' => $status,
        ]);

        if (in_array($status, $this->retryPolicy->retryableStatuses(), true)) {
            $metrics->recordFailure($now, $this->schedulerConfig);
            $outcome = ['kind' => 'target_status', 'status' => $status];
            if ($this->retryPolicy->shouldRetry(
                $ctx['method'],
                $outcome,
                $attempt,
                $ctx['maxAttempts'],
                $ctx['idempotent'],
                $now >= $ctx['deadline']
            )) {
                return $this->scheduleRetry($ctx, $attempt, $node, null, $response, $startedAt);
            }
            return $this->buildProxyResponse($node, $response, $startedAt, $attempt);
        }

        $metrics->recordSuccess((float) max(0, $now - $startedAt), $now, $this->schedulerConfig);
        return $this->buildProxyResponse($node, $response, $startedAt, $attempt);
    }

    /**
     * @param array<string, mixed> $ctx
     */
    private function handleTransportError(
        array $ctx,
        int $attempt,
        ProxyNode $node,
        mixed $reason
    ): PromiseInterface {
        $now = $this->nowMs();
        $isTimeout = $reason instanceof TransportException && $reason->isTimeout();
        $message = 'Gateway transport error';
        if ($reason instanceof \Throwable && $reason->getMessage() !== '') {
            $message = $reason->getMessage();
        }
        $code = $isTimeout ? 'GATEWAY_TIMEOUT' : 'GATEWAY_UNREACHABLE';
        $httpStatus = $isTimeout ? 504 : 502;
        $error = ErrorCatalog::create($code, $message, $httpStatus, null, true);

        $this->stats->gatewayErrors++;
        $this->logger->debug('spider-proxy transport error', [
            'nodeId' => $node->id,
            'attempt' => $attempt,
            'code' => $code,
        ]);
        $this->registry->metricsFor($node->id)->recordFailure($now, $this->schedulerConfig);

        $outcome = ['kind' => 'gateway_error', 'code' => $code];
        if ($this->retryPolicy->shouldRetry(
            $ctx['method'],
            $outcome,
            $attempt,
            $ctx['maxAttempts'],
            $ctx['idempotent'],
            $now >= $ctx['deadline']
        )) {
            $result = $this->scheduleRetry($ctx, $attempt, $node, $error, null, $now);
            if ($result instanceof PromiseInterface) {
                return $result;
            }
            return Create::rejectionFor($error);
        }
        return Create::rejectionFor($error);
    }

    /**
     * Backoff and continue with the next attempt, or stop when the deadline
     * would be exceeded. One total deadline is shared by all attempts.
     *
     * @param array<string, mixed> $ctx
     */
    private function scheduleRetry(
        array $ctx,
        int $attempt,
        ProxyNode $node,
        ?SpiderProxyError $error,
        ?TransportResponse $response,
        int $startedAt
    ): PromiseInterface|ProxyResponse {
        $now = $this->nowMs();
        $remaining = (int) $ctx['deadline'] - $now;
        $delay = $this->retryPolicy->computeBackoffMs($attempt, $this->rng);
        if ($remaining <= 0 || $delay >= $remaining) {
            return $this->stopRetry($node, $error, $response, $startedAt, $attempt);
        }
        if ($delay > 0) {
            ($this->sleeper)($delay);
        }
        if ($this->nowMs() >= $ctx['deadline']) {
            return $this->stopRetry($node, $error, $response, $startedAt, $attempt);
        }
        return $this->attemptAsync($ctx, $attempt + 1, $node->id, $error);
    }

    /**
     * Final outcome when retrying cannot continue: gateway errors surface as
     * exceptions; target responses are returned to the caller.
     */
    private function stopRetry(
        ProxyNode $node,
        ?SpiderProxyError $error,
        ?TransportResponse $response,
        int $startedAt,
        int $attempt
    ): PromiseInterface|ProxyResponse {
        if ($error !== null) {
            return Create::rejectionFor($error);
        }
        if ($response !== null) {
            return $this->buildProxyResponse($node, $response, $startedAt, $attempt);
        }
        return Create::rejectionFor($this->deadlineError());
    }

    private function gatewayErrorFromResponse(TransportResponse $response, string $headerCode): SpiderProxyError
    {
        $decoded = json_decode($response->body, true);
        $envelope = [];
        if (is_array($decoded) && isset($decoded['error']) && is_array($decoded['error'])) {
            $envelope = $decoded['error'];
        }

        $code = $headerCode;
        if (isset($envelope['code']) && is_string($envelope['code']) && $envelope['code'] !== '') {
            $code = $envelope['code'];
        }
        $message = $code;
        if (isset($envelope['message']) && is_string($envelope['message']) && $envelope['message'] !== '') {
            $message = $envelope['message'];
        }
        $requestId = $response->header('x-sp-request-id');
        if (isset($envelope['requestId']) && is_string($envelope['requestId']) && $envelope['requestId'] !== '') {
            $requestId = $envelope['requestId'];
        }
        $retryable = null;
        if (isset($envelope['retryable']) && is_bool($envelope['retryable'])) {
            $retryable = $envelope['retryable'];
        }
        $gatewayVersion = $response->header('x-sp-gateway-version');

        return ErrorCatalog::create($code, $message, $response->statusCode, $requestId, $retryable, $gatewayVersion);
    }

    private function buildProxyResponse(
        ProxyNode $node,
        TransportResponse $response,
        int $startedAt,
        int $attempt
    ): ProxyResponse {
        $elapsedMs = (float) max(0, $this->nowMs() - $startedAt);
        $requestId = $response->header('x-sp-request-id') ?? '';
        $gatewayVersion = $response->header('x-sp-gateway-version');
        return ProxyResponse::fromTransport(
            $response,
            $requestId,
            $gatewayVersion,
            $node->id,
            $elapsedMs,
            $attempt
        );
    }

    /**
     * @param array<string, mixed> $ctx
     */
    private function selectNode(array $ctx, ?string $excludeNodeId, int $now): ProxyNode
    {
        return $this->scheduler->select((string) $ctx['strategy'], [
            'region' => $ctx['region'],
            'preferredRegions' => $ctx['preferredRegions'],
            'exclude' => $excludeNodeId,
            'now' => $now,
            'affinity' => $ctx['affinity'],
            'sessionKey' => $ctx['sessionKey'],
            'hostname' => $ctx['hostname'],
            'policyVersion' => $ctx['policyVersion'],
        ]);
    }

    private function deadlineError(): GatewayError
    {
        return new GatewayError(
            'GATEWAY_TIMEOUT',
            'Request deadline exceeded before an attempt could be sent',
            504,
            null,
            true
        );
    }

    private function nowMs(): int
    {
        return (int) ($this->clock)();
    }

    private function nextNonce(): string
    {
        $nonce = ($this->nonceGenerator)();
        if (is_string($nonce) && $nonce !== '') {
            return $nonce;
        }
        return bin2hex(random_bytes(16));
    }

    /**
     * @param array<string, mixed> $options
     * @param string[] $keys
     */
    private static function option(array $options, array $keys, mixed $default): mixed
    {
        foreach ($keys as $key) {
            if (array_key_exists($key, $options) && $options[$key] !== null) {
                return $options[$key];
            }
        }
        return $default;
    }

    private static function isIntLike(mixed $value): bool
    {
        if (is_int($value)) {
            return true;
        }
        return is_float($value) && floor($value) === $value;
    }

    private static function resolveCallable(mixed $value, string $name): ?callable
    {
        if ($value === null) {
            return null;
        }
        if (!is_callable($value)) {
            throw new ConfigError(sprintf('%s option must be callable', $name));
        }
        return $value;
    }
}
