# PHP SDK

Package: `packages/sdk-php` (Composer package `dahaha/spider-proxy`), **PHP 8.2+**
(minimum upstream-supported branch; 8.2 security EOL 2026-12-31 — raise the floor
to 8.3 on 2027-01-01), Guzzle 7, PSR-18 / PSR-7 / PSR-3. CI tests PHP 8.2 and 8.3.

## Install / test

```bash
composer install --working-dir=packages/sdk-php
composer --working-dir=packages/sdk-php test
```

YAML configuration parsing uses `symfony/yaml`.

## Quick start

```php
<?php
use SpiderProxy\Client;

$proxy = Client::fromFile(__DIR__ . '/spider-proxy.yaml');

$response = $proxy->get('https://example.com/api', ['timeoutMs' => 20000]);
echo $response->getStatusCode();
echo (string) $response->getBody();

$post = $proxy->post('https://example.com/api', [
    'json' => ['keyword' => 'test'],
]);

$nodes = $proxy->nodes();
$health = $proxy->health();
$stats = $proxy->stats();
$proxy->close();
```

## API

- `SpiderProxy\Client` implements `SpiderProxy\Contract\SpiderProxyInterface`:
  `get(string $url, array $options = []): ResponseInterface`,
  `post(string $url, array $options = []): ResponseInterface`,
  `request(string $method, string $url, array $options = []): ResponseInterface`,
  `nodes(): array`, `health(): array`, `stats(): array`, `close(): void`.
- `AsyncClient` provides Guzzle promise-based asynchronous requests.
- Options: `headers`, `body`, `json`, `query`, `region`, `strategy`,
  `session_key`, `timeout`/`timeoutMs`, `max_retries`, `idempotent`,
  `follow_redirects`, `max_redirects`, `max_response_bytes`.
- Responses are PSR-7 `ResponseInterface` objects preserving multiple
  `Set-Cookie` headers, with proxy metadata accessors.
- Exceptions: `SpiderProxy\Exception\SpiderProxyError` and subclasses named
  after `errors.json` (`AuthenticationError`, `InvalidRequestError`,
  `SecurityError`, `PayloadTooLargeError`, `UpstreamError`,
  `RateLimitedError`, `GatewayError`), plus `NoHealthyNodesError` and
  `ConfigError`.
- Custom logger (`Psr\Log\LoggerInterface`), custom transport, nodes, policies,
  metrics, RNG/clock injection for tests; retries can be disabled with
  `max_retries => 0`; never bypasses the proxy.
