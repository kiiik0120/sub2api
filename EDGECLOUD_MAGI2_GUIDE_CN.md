# EdgeCloud MAGI-2 视频接入

本地新增 `edgecloud` 独立平台，只接入 EdgeCloud 网关上的 MAGI-2 异步视频协议。账号可以停用或单独排查；模型用量沿用 Sub2API 现有视频价格和结算入口。接入没有修改 Kox 计费系统。

## 账号和分组

创建 **EdgeCloud** API Key 账号：

- Base URL：`https://api.edgecloudapp.com/v2/llm`
- API Key：EdgeCloud 新版 API Token
- 默认模型：`magi-2`
- 可在账号模型映射中把公开模型名映射到 `magi-2`

将账号加入 EdgeCloud 分组，或在 Composite 分组加入该账号。允许 `magi-2` 的分组模型白名单，并为该分组配置 MAGI-2 的视频价格。模型目录、请求和任务查询均由 EdgeCloud 平台专用入口处理。

## 请求

视频生成使用 `POST /v1/videos/generations`（亦接受 `POST /v1/videos`），或者豆包兼容路由 `POST /v1/contents/generations/tasks`。网关保留 MAGI 原生 `content` 内容项与任务结果字段：

```json
{
  "model": "magi-2",
  "duration": 30,
  "ratio": "9:16",
  "content": [
    {"type": "text", "text": "生成一段产品短片"},
    {"type": "image_url", "role": "reference_image", "image_url": {"url": "https://example.com/reference.png"}}
  ],
  "generate_audio": true,
  "enhance_prompt": true,
  "watermark": false
}
```

时长必须是 4–30 的整数秒；比例只接受 `21:9`、`16:9`、`4:3`、`1:1`、`3:4`、`9:16`。分辨率固定为 1080p（省略时由网关补上）。最多一个 15,000 Unicode 字符文本项和 21 个内容项。普通参考图、视频和音频必须填写对应 `reference_*` role；首尾帧模式仅接受一张首帧及可选一张尾帧。图像/音频支持 PDF 中列出的 `data:;base64,` 格式和 `asset://` 资源；视频支持 HTTPS 或 `asset://`。

创建响应保留原生任务结构，但 `id` 加上 `edgecloud:` 供应商前缀。调用方原样使用返回的完整 ID：通过 `GET /v1/videos/{id}` 轮询；也接受 `GET /v1/contents/generations/tasks/{id}`。成功时通过 `GET /v1/videos/{id}/content` 下载，或使用任务路由下的 `/content` 后缀。兼容 `/api/v3/contents/generations/tasks/...`。状态返回给调用方时，`content.video_url` 会指向网关下载入口。

异步查询与下载固定回创建时选择的账号，任务绑定调用用户、API Key 和分组；换用户或 Key 不得查询原任务。同一成功任务最多结算一次。

任务归属与待结算快照复用现有 Redis 缓存（24 小时）。缓存丢失或过期时不能仅凭供应商 ID 恢复访问。结算由调用方查询成功状态或下载时触发，当前没有无人轮询的后台主动结算。

## 售价、Kox 与已知限制

在分组逐模型定价中为 `magi-2` 配置 **视频模式**，填写 1080p 默认每秒价格，单位 USD/输出秒。成功状态必须包含实际整数 `duration`（4–30）与可用视频 URL，之后由现有 Sub2API 用量流程按实际输出时长及有效倍率计费。失败、取消、过期和仍在运行的任务不产生视频费用。不从时长虚构 token 用量。

PDF 未提供 EdgeCloud 供应商成本或计价单位；本地逐模型价格是管理员面向客户的售价，需要单独核算成本。

Kox 相关代码、映射、迁移、事务/outbox、webhook 和配置均未改动。新平台只把完成用量交给既有 Sub2API `RecordUsage` 入口；如 Kox Key 已映射，该共享入口自然沿既有流程同步。

PDF 示例说视频下载需带 Bearer Key，但同时说明返回地址是签名链接。实现默认只向 EdgeCloud API 自身主机发送账号凭据；外部 HTTPS CDN 不带凭据下载。管理员若确认某个 CDN 必须用 Bearer 鉴权，可在账号 credentials 受控配置 `edgecloud_download_auth_hosts: ["cdn.example.com"]`，地址仍须 HTTPS/443；禁止开放重定向，并要求公共主机校验。

PDF 的“当前端点 `/videos`”与后续创建/查询示例不一致，示例使用 `/doubao/contents/generations/tasks`；实现以示例路径为准，Base URL 固定为文档推荐的 `/v2/llm`。

## 验证记录

2026-12-10 在本地 Docker 的 standard 模式下，经 Sub2API 创建、查询并下载了一次真实 MAGI-2 任务。请求 4 秒、16:9、关闭音轨；上游状态成功并报告 `duration=4`、`resolution=1080p`。下载的 MP4 为 H.264、1920×1080，容器时长实测 4.24 秒；本地按照接口报告的整数 4 秒结算。

测试价卡为 $1.5/输出秒，倍率为 1。用量记录金额和测试 Key 配额用量均增加 $6，测试用户余额由 $10 变为 $4；查询后再下载未增加第二条视频用量。这是本地测试售价，不代表供应商成本，代码不硬编码该价格。供应商实际扣费没有核对；本机未配置 Kox Key 映射，Kox 联调未执行。

自动化测试另覆盖 30 秒完整结算、模型别名、多模态字段、路由隔离、任务归属、停用账号和重复查询。真实账号凭据、本地价卡、下载样片与 preview 部署文件不进入 Git。
