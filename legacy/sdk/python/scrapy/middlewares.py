# Define here the models for your spider middleware
#
# See documentation in:
# https://docs.scrapy.org/en/latest/topics/spider-middleware.html
import logging
import random
from urllib.parse import urlparse

import scrapy
from mootdx.server import callback
from scrapy import signals, Request

# useful for handling different item types with a single interface
from itemadapter import ItemAdapter


class SpiderProxyDownloaderMiddleware:
    def __init__(self, proxy_list):
        self.proxy_list = proxy_list

    @classmethod
    def from_crawler(cls, crawler):
        # 从 settings.py 获取代理列表
        proxy_list = crawler.settings.getlist('SPIDER_PROXY_LIST')
        if not proxy_list:
            raise ValueError("SPIDER_PROXY_LIST 不能为空")
        return cls(proxy_list)

    def process_request(self, request, spider):
        try:
            # 检查是否启用代理
            if request.meta.get('use_spider_proxy', False):
                # 随机选择一个代理服务器
                proxy_url = random.choice(self.proxy_list)
                # 提取代理域名
                parsed = urlparse(proxy_url)
                proxy_domain = parsed.netloc  # 如: proxy.example.com

                # 动态加入 allowed_domains（避免 Offsite 过滤）
                if not hasattr(spider, '_added_proxy_domains'):
                    spider._added_proxy_domains = set()

                if proxy_domain and proxy_domain not in spider._added_proxy_domains:
                    spider.logger.debug(f"添加代理域名: {proxy_domain}")
                    spider.allowed_domains.append(proxy_domain)
                    spider._added_proxy_domains.add(proxy_domain)

                # 构建新的 headers，将原始 URL 放入 Proxytourl 字段（可选）
                new_headers = request.headers.to_unicode_dict() or {}
                new_headers['Proxytourl'] = request.url
                new_headers['Accept-Encoding'] = 'identity'

                spider.logger.info(f"通过代理: {proxy_url}，访问地址: {request.url}")
                # spider.logger.info(f"callback: {request.callback}")

                # 返回新请求，URL 替换为代理地址，headers 添加 Proxytourl
                return request.replace(
                    url=proxy_url,
                    headers=new_headers,
                    meta={
                        **request.meta,
                        '_origin_url': request.url,
                        'use_spider_proxy': False
                    },
                    callback=request.callback,
                    errback=request.errback,
                    cb_kwargs=request.cb_kwargs,
                    dont_filter=True,
                    priority=request.priority,
                    encoding=request.encoding,
                    method=request.method,
                    body=request.body,
                    cookies=request.cookies,
                    flags=request.flags,
                )

            # 不需要代理就返回 None，Scrapy 继续处理原始请求
            return None
        except Exception as e:
            logging.warning(f"使用代理出错: {e}，尝试不使用代理重试")

            # 出错时也把 use_proxy 设为 False 并继续原始请求
            return request.replace(
                meta={**request.meta, 'use_spider_proxy': False}
            )

    def process_response(self, request, response, spider):
        original_url = request.meta.get('_origin_url') or request.url
        logging.info(f"代理服务器返回: {response.status}，访问地址: {original_url}")
        return response.replace(url=original_url, request=request)
