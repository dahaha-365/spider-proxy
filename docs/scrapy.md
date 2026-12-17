# Scrapy Integration

The Python SDK ships a downloader middleware and extension under
`spider_proxy.scrapy`.

## Settings

```python
DOWNLOADER_MIDDLEWARES = {
    "spider_proxy.scrapy.middleware.SpiderProxyMiddleware": 543,
}

SPIDER_PROXY_ENABLED = True
SPIDER_PROXY_STRICT = True
SPIDER_PROXY_CONFIG = "./spider-proxy.yaml"
```

Equivalent constants are provided in `spider_proxy.scrapy.settings`.

## Compatibility with old middleware

- `request.meta["use_spider_proxy"]` remains supported: an explicit `True`
  enables proxying for that request; an explicit `False` disables it. When absent,
  the global `SPIDER_PROXY_ENABLED` setting decides.
- Requests are sent through Protocol V1 via `SpiderProxy`; the original URL is
  restored on the returned response and proxy metadata is attached in meta.
- Differences from the old middleware:
  - No random proxy URL selection inside the spider; node selection, health and
    retries are handled by the SDK scheduler.
  - No silent fallback to a direct request when the proxy fails. Failures are
    raised/errbacked (strict mode) so crawlers never bypass the proxy.
  - No need to add proxy domains to `spider.allowed_domains`, because requests
    are not redirected to a proxy URL in the spider's request flow.

## Extension

`spider_proxy.scrapy.extension.SpiderProxyExtension` logs scheduler/health stats
when the spider closes.
