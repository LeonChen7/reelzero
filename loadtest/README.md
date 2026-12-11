# 压测脚本

用 [k6](https://k6.io) 从另一台机器压测网关。

```bash
# 刷推荐流 + 点赞，每秒 50 次迭代，持续 2 分钟
k6 run -e BASE=http://<网关地址>:8888 -e RATE=50 loadtest/feed.js

# 只压登录，看 CPU 打满之后的降载
k6 run -e BASE=http://<网关地址>:8888 -e RATE=20 loadtest/login.js
```

- 压测前把压测机的 IP 临时加进 `app/gateway/api/etc/tiktok-api.yaml` 的 `RateLimit.TrustedProxies`，
  脚本给每个虚拟用户发不同的 `X-Real-IP`；不加的话所有请求都算一个 IP，被限流器挡掉。压完改回去。
- 第一次运行会注册 `lt_0001`、`lt_0002`……这些用户（密码 `loadtest123`）。
- 断言看的是业务码（`base.status_code` / `code`），不只是 HTTP 状态码；`feed_degraded` 统计缺了作者信息的页面。
