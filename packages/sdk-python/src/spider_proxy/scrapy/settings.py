"""Default Scrapy settings for the Spider Proxy downloader middleware."""

from __future__ import annotations

DOWNLOADER_MIDDLEWARES = {
    "spider_proxy.scrapy.middleware.SpiderProxyMiddleware": 543,
}

SPIDER_PROXY_ENABLED = True
SPIDER_PROXY_STRICT = True
SPIDER_PROXY_CONFIG = "./spider-proxy.yaml"

# Settings may also include SPIDER_PROXY_NODES (list of node dicts or endpoint
# URLs) and SPIDER_PROXY_SECRET to override the configuration file for local
# testing. Never commit real secrets.

DEFAULT_SETTINGS = {
    "DOWNLOADER_MIDDLEWARES": DOWNLOADER_MIDDLEWARES,
    "SPIDER_PROXY_ENABLED": SPIDER_PROXY_ENABLED,
    "SPIDER_PROXY_STRICT": SPIDER_PROXY_STRICT,
    "SPIDER_PROXY_CONFIG": SPIDER_PROXY_CONFIG,
}
