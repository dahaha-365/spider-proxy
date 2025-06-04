'use strict'

export const handler = async (event, context) => {
    const eventObj = JSON.parse(event);
    console.log(`receive event: ${JSON.stringify(eventObj)}`);

    // 获取目标 URL
    const targetUrl = eventObj.headers?.Proxytourl;

    if (!targetUrl) {
        return {
            statusCode: 400,
            body: JSON.stringify({ error: 'Missing Proxytourl header' }),
        };
    }

    // 清理不需要的 headers
    delete eventObj.headers?.Proxytourl;
    delete eventObj.headers?.Host;
    delete eventObj.headers?.Referer;
    delete eventObj.headers?.Origin;
    delete eventObj.headers?.['X-Forwarded-For'];
    delete eventObj.headers?.['X-Real-IP'];
    delete eventObj.headers?.Via;
    delete eventObj.headers?.['X-Amzn-Trace-Id']; // AWS 特有
    delete eventObj.headers?.['CF-Connecting-IP']; // Cloudflare
    delete eventObj.headers?.['X-Appengine-Country']; // GCP App Engine
    delete eventObj.headers?.['X-AppEngine-Country']; // GCP App Engine

    // 构建代理请求配置
    const proxyRequestConfig = {
        method: eventObj.httpMethod || 'GET',
        headers: eventObj.headers || {},
        body: eventObj.body ? (eventObj.isBase64Encoded ? Buffer.from(eventObj.body, 'base64').toString('utf-8') : eventObj.body) : undefined
    };

    try {
        const response = await fetch(targetUrl, proxyRequestConfig);

        // 读取响应内容
        const data = await response.text();

        // 返回目标服务器的响应
        return {
            statusCode: response.status,
            headers: Object.fromEntries(response.headers),
            body: data,
        };
    } catch (error) {
        console.error('Error during proxy request:', error.message);
        return {
            statusCode: 500,
            body: JSON.stringify({ error: 'Internal Server Error', message: error.message }),
        };
    }
};