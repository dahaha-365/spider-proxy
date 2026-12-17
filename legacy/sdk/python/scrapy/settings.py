DOWNLOADER_MIDDLEWARES = {
    "crawlers.middlewares.SpiderProxyDownloaderMiddleware": 40,
}

SPIDER_PROXY_LIST = [
    "https://spider-proxy-example.cn-hangzhou.fcapp.run",
    "https://spider-proxy-example.cn-beijing.fcapp.run",
    "https://spider-proxy-example.cn-shanghai.fcapp.run",
    "https://spider-proxy-example.cn-zhangjiakou.fcapp.run",
    "https://spider-proxy-example.cn-shenzhen.fcapp.run"
]

USE_SPIDER_PROXY = True
