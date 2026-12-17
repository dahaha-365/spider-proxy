"""Scrapy extension that logs SpiderProxy stats and node health at close."""

from __future__ import annotations

import logging
from typing import Any

from scrapy import signals

_LOGGER = logging.getLogger("spider_proxy")


class SpiderProxyExtension:
    def __init__(self, proxy: Any = None, crawler: Any = None) -> None:
        self.proxy = proxy
        self._crawler = crawler

    @classmethod
    def from_crawler(cls, crawler: Any) -> SpiderProxyExtension:
        proxy = cls._find_proxy(crawler)
        extension = cls(proxy, crawler)
        crawler.signals.connect(extension.spider_closed, signal=signals.spider_closed)
        return extension

    @staticmethod
    def _find_proxy(crawler: Any) -> Any:
        try:
            middleware_manager = crawler.engine.downloader.middleware
            for middleware in getattr(middleware_manager, "middlewares", []):
                candidate = getattr(middleware, "proxy", None)
                if candidate is not None:
                    return candidate
        except Exception:  # noqa: BLE001 - engine may not exist during startup
            return None
        return None

    def _resolve_proxy(self) -> Any:
        if self.proxy is None and self._crawler is not None:
            self.proxy = self._find_proxy(self._crawler)
        return self.proxy

    def spider_closed(self, spider: Any = None, reason: str | None = None) -> None:
        del reason
        proxy = self._resolve_proxy()
        if proxy is None:
            return
        logger = getattr(spider, "logger", None) or _LOGGER
        try:
            stats = proxy.stats()
            health = proxy.health()
            stats_dict = stats.to_dict() if hasattr(stats, "to_dict") else {}
            health_list = [
                item.to_dict() if hasattr(item, "to_dict") else item for item in health
            ]
            logger.info(f"SpiderProxy closed: stats={stats_dict} health={health_list}")
        except Exception:
            _LOGGER.debug("SpiderProxy extension failed to collect stats", exc_info=True)
        close = getattr(proxy, "close", None)
        if callable(close):
            try:
                close()
            except Exception:
                _LOGGER.debug("SpiderProxy extension failed to close client", exc_info=True)
