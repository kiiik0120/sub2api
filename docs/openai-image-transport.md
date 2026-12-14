# OpenAI 图片传输策略

适用于 OpenAI API Key 账户的通用图片生成和图片编辑接口。腾讯 TokenHub 专用适配器和 OAuth 图片请求沿用原路径。无需数据库迁移。

## 默认值和回退

当 Base URL 的主机名精确为 `api.moldex.ai` 时，自动模式为生成和编辑各自建立 HTTP/1.1 连接池，并与文本连接池分离。保留 Keep-Alive，允许顺序请求复用空闲连接。其他主机默认保留原协议和连接池。

在账户的“上游连接与图片传输”中，把图片连接池设为“共享”、图片协议设为“继承账户”、账户协议设为“自动”，即可恢复原连接策略。两个选项都需调整。已在执行的请求继续使用原连接。

| 账户 extra 键 | 可选值及含义 |
|---|---|
| `openai_http_protocol` | 缺省沿用全局策略，可选 `http1` 或 `http2`。只作用于标记为 OpenAI HTTP 的通用转发，不改变 WebSocket。 |
| `openai_image_pool` | 缺省自动，`isolated` 分离生成与编辑并按账户及代理隔离，`shared` 沿用相同协议的公共池。 |
| `openai_image_protocol` | 缺省自动，可选 `inherit`、`http1`、`http2`。HTTP/2 仍受上游协商和代理兼容回退影响。 |
| `openai_image_response_format` | 缺省不改。仅对未指定返回格式的非流式请求补入 `url` 或 `b64_json`。启用前确认上游及调用方支持。若同时开启 URL 转 Base64 回填，网关仍可能下载图片。 |
| `openai_image_max_concurrency` | 每个网关实例内同账户生成和编辑共享的额外并发上限，正整数。缺省无限制，满额时直接返回 429，不发送到上游。原有账户限流仍有效。 |
| `openai_image_timing` | 缺省记录非流式图片阶段耗时，`off` 关闭。 |

## 验收

按账户查看 `openai.images.transport` 日志。检查 `protocol`、`pool`、`connection_reused` 和 `write_failed`。获取连接时间包括建连，上传完成以 HTTP 客户端写完请求为准，等待首字节包含上游排队和生成。下载时间从收到响应头算起。未发生或无法测量的阶段会省略或记录为 -1。写入成功不保证调用方最终收到图片。

使用相同图片、模型、尺寸和并发数对比变更前后结果，分别统计下载时间、总耗时、524 和断连数量。连接隔离无法消除供应商排队、出口带宽不足或客户端超时。先检查阶段数据再决定是否调整并发和返回格式。

## 维护边界

自研策略、计时、表单组件和相应测试独立存放在 openai_image_transport、openai_image_timing、OpenAITransportSettings 和 openAITransport 文件中。同步上游时复核通用图片转发、插件传输入口、账户调度缓存、HTTP 客户端池键、账户表单及本地化接入点。保留上游代理校验、超时、HTTP/2 兼容回退和响应体关闭逻辑。
