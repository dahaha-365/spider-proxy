# Spider Proxy PHP SDK

PHP 8.2+ SDK for Protocol V1 of the Spider Proxy multi-region serverless HTTP proxy.

All scheduling, health tracking, domain policies, session affinity, retries and
HMAC signing happen locally in the SDK. The gateway stays stateless. The SDK
never bypasses the proxy: when no node is eligible it raises
`SpiderProxy\Exception\NoHealthyNodesError`.

## Installation

```bash
composer require dahaha/spider-proxy
```

`symfony/yaml` is required in addition to the base plan because PHP has no
built-in YAML parser; it is used for `nodes.yaml`, `policies.yaml` and the main
configuration file.

## Quick start

```php
use SpiderProxy\SpiderProxy;

$client = SpiderProxy::fromFile(__DIR__ . '/spider-proxy.yaml', [
    'secret' => getenv('SPIDER_PROXY_SECRET'),
]);

$response = $client->get('https://example.com/page', [
    'headers' => ['accept' => 'text/html'],
    'session_key' => 'crawler-1',
]);

echo $response->getStatusCode();
echo $response->getBody();

// Proxy metadata (response is a ProxyResponse, a PSR-7 ResponseInterface)
$response->requestId();
$response->gatewayVersion();
$response->nodeId();
$response->elapsedMs();
$response->headerLines('set-cookie');

$client->health();
$client->stats();
$client->close();
```

Programmatic configuration:

```php
$client = SpiderProxy::create([
    'version' => 1,
    'auth' => ['keyId' => 'personal-01'],
    'secret' => 'local-test-secret',
    'client' => ['timeoutMs' => 25000, 'maxRetries' => 2, 'strategy' => 'auto'],
    'nodes' => [
        ['id' => 'node-a', 'region' => 'us-east-1', 'endpoint' => 'https://a.example.test'],
        ['id' => 'node-b', 'region' => 'us-west-2', 'endpoint' => 'https://b.example.test'],
    ],
]);
```

## Request options

| Option | Alias | Description |
| --- | --- | --- |
| `headers` | | Target request headers (names lowercased before signing/sending) |
| `body` | | Raw body string or stream resource (base64-encoded on the wire) |
| `json` | | JSON-encodable body; sets `content-type: application/json` if absent |
| `query` | | Associative array appended to the target URL |
| `strategy` | | Overrides matched policy / policyDefaults strategy |
| `timeoutMs` | `timeout` (seconds) | Total deadline for the whole logical request (all attempts + backoff) |
| `maxRetries` | `max_retries` | Retry budget; total attempts = min(1 + maxRetries, retry.maxAttempts) |
| `idempotent` | | Declares the request replay-safe for non-idempotent methods |
| `region` | | Restrict selection to nodes in this region |
| `sessionKey` | `session_key` | Session affinity key |
| `followRedirects` | `follow_redirects` | Target redirect following (default `true`) |
| `maxRedirects` | `max_redirects` | Clamped to 0..5 (default 5) |
| `maxResponseBytes` | `max_response_bytes` | Clamped to 1..4194304 (default 4194304) |

Effective settings follow `docs/configuration.md`:
`request override ?? matched policy ?? policyDefaults ?? client config`.

## Errors

Gateway error envelopes (`X-SP-Error-Code`) map to
`SpiderProxy\Exception\*` classes matching `errors.json`:

- `AuthenticationError` (AUTH_FAILED, AUTH_TIMESTAMP_EXPIRED)
- `InvalidRequestError` (INVALID_REQUEST, INVALID_URL, UNSUPPORTED_METHOD, LEGACY_DISABLED)
- `SecurityError` (SSRF_BLOCKED, TARGET_REDIRECT_BLOCKED)
- `PayloadTooLargeError` (REQUEST_TOO_LARGE, RESPONSE_TOO_LARGE)
- `UpstreamError` (TARGET_DNS_FAILED, TARGET_CONNECT_FAILED, TARGET_TLS_FAILED, TARGET_TIMEOUT, TARGET_RESPONSE_ERROR)
- `RateLimitedError` (RATE_LIMITED)
- `GatewayError` (GATEWAY_INTERNAL_ERROR, SDK-observed gateway transport failures)
- `NoHealthyNodesError`, `ConfigError` (local SDK errors)

Every exception exposes `errorCode()`, `httpStatus()`, `requestId()`,
`retryable()`, `canRetry()`, `canSwitchNode()` and `gatewayVersion()`.

A response without `X-SP-Error-Code` is a transparent target response and is
returned as a `SpiderProxy\Models\ProxyResponse` (a PSR-7
`GuzzleHttp\Psr7\Response`).

## Async

```php
use SpiderProxy\AsyncClient;
use GuzzleHttp\Promise\Utils;

$async = AsyncClient::create([...]);
$responses = Utils::all([
    $async->getAsync('https://example.com/a'),
    $async->getAsync('https://example.com/b'),
])->wait();
```

## Testing

```bash
composer --working-dir=packages/sdk-php test
```

The PHPUnit suites run:

- `packages/sdk-php/tests` (unit + fake-transport client tests)
- `tests/contract/*/test-php.php` (shared protocol vectors, fixtures)

Runtime options for tests: `transport` (`TransportInterface`), `logger`
(`Psr\Log\LoggerInterface`), `rng` (callable returning float in [0, 1)),
`clock` (callable returning epoch milliseconds), `sleeper` (callable(int ms)),
`nonceGenerator` (callable returning nonce string) and `nodeMetrics` (seed
health snapshots).

## Notes

- Retry backoff sleeps via the injected sleeper; for async concurrency the
  default `usleep` sleeper blocks the PHP process while backing off.
- `ProxyResponse` keeps the gateway-added `X-SP-Request-Id` and
  `X-SP-Gateway-Version` headers in its header list and also exposes them
  through accessors.
