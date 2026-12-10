# EdgeCloud MAGI-2 改动边界

本次新增独立 `edgecloud` 平台与 MAGI-2 视频任务接入。开发基线为 `1206749b1`，原项目来源按 `origin` 的 `Wei-Shaw/sub2api` 历史及既有边界清单核对；目标仓库为 `kiiik0120/sub2api`。平台登记和已有前端/网关框架文件认定为原项目源码；新供应商代码和说明为本地扩展。新 handler 的生命周期参考本地 HeyGen 扩展，共享的上游调度、用量 helper 保持其原有来源。

## 原项目源码修改

| 文件 | 接入范围 | 必要性与后续维护 |
| --- | --- | --- |
| `backend/internal/domain/platforms.go` | 独立平台登记 | 共用平台清单派生分组、调度与账号功能；升级时检查平台清单定义 |
| `backend/internal/domain/platforms_test.go` | 清单预期 | 守护新平台派生结果 |
| `backend/internal/service/composite_platform.go` | 识别模型 `magi-2` | 让 Composite 请求能选中 EdgeCloud 账号；升级检查模型识别顺序 |
| `backend/internal/service/platform_list_test.go` | 清单基准预期 | 验证 EdgeCloud 被中央清单派生到相应列表 |
| `backend/internal/service/channel_service_test.go` | 定价平台派生预期 | 验证 Composite 与平台定价匹配 |
| `backend/internal/service/composite_platform_test.go` | Composite 平台派生预期 | 验证 Composite 账号可接入 |
| `backend/internal/service/video_billing_resolution.go` | 对 `magi-2` 允许 4–30 秒并拒绝非法完成时长 | 既有视频结算器有多个 15 秒默认上限；专用模型条件保护其余模型的原有行为。升级需检查持续时间归一化调用点 |
| `backend/internal/server/routes/gateway.go` | 安装独立路由作用域、EdgeCloud 模型分派 | 公共路由匹配依赖平台分组与 Composite 上下文；检查路由顺序和模型目录共享别名 |
| `frontend/src/constants/platformCatalog.builtin.json` | 登记 EdgeCloud 显示名及 Composite 优先级 | 供平台目录页面使用 |
| `frontend/src/composables/useModelWhitelist.ts` | EdgeCloud 默认模型白名单 | 创建账号时预置 `magi-2` |
| `frontend/src/components/account/CreateAccountModal.vue` | 新平台选项、API Key、默认 Base URL、默认模型 | 上游改表单时核对所有平台条件分支 |
| `frontend/src/components/account/EditAccountModal.vue` | 编辑账号默认 EdgeCloud Base URL | 保证凭据编辑界面展示正确协议根地址 |
| `frontend/src/constants/__tests__/platforms.spec.ts` | 前端平台目录预期 | 验证平台展示及优先级 |
| `frontend/src/components/account/__tests__/CreateAccountModal.spec.ts` | EdgeCloud 账号创建预期 | 验证默认 Base URL、模型映射和禁用无关上游账单探测 |

## 自研新增

| 文件 | 职责 |
| --- | --- |
| `backend/internal/domain/edgecloud.go` | EdgeCloud 平台常量，与原平台枚举文件隔离 |
| `backend/internal/service/edgecloud_video.go` | MAGI 请求验证、专用 Base URL、协议转发、任务状态、媒体下载授权和现有视频价卡校验 |
| `backend/internal/handler/edgecloud_video.go` | 账号调度、Composite 任务归属、完成状态去重、共享 Sub2API `RecordUsage` 调用 |
| `backend/internal/server/routes/edgecloud.go` | 独立路由隔离和原生端点注册 |
| `backend/internal/service/edgecloud_video_test.go` | 多模态契约、恶意输入、状态/时长、下载凭据和共享视频结算测试 |
| `backend/internal/handler/edgecloud_video_test.go` | EdgeCloud 与 Composite 创建/轮询/下载/去重/归属端到端单测 |
| `backend/internal/server/routes/edgecloud_test.go` | EdgeCloud 专属路由、Gemini/其他协议隔离与 Composite 模型路由单测 |
| `EDGECLOUD_MAGI2_GUIDE_CN.md` | 账号配置、调用、售价边界和 PDF 歧义说明 |
| `EDGECLOUD_CHANGE_BOUNDARIES.md` | 本文件：来源和升级检查清单 |

## Kox 边界

**Kox 改动：无。** 未修改 Kox 模块、SQL/Ent 结构、Kox Key 或事务接入、outbox/webhook、Kox 路由、部署环境或迁移脚本。平台费用由新 handler 提交给既有的 Sub2API 结算服务；其既有 Kox 映射和同步代码不触碰。

## 验证范围

- Go：EdgeCloud service、handler、路由和平台/Composite/计价相关单测。
- Frontend：平台目录与账号创建相关单测、TypeScript 类型检查。
- 2026-12-10 本地 Docker 真实验证：4 秒请求生成并下载 1080p 视频，按测试价 $1.5/秒结算 $6；用量记录、Key 配额、用户余额一致，查询后下载未重复计费。供应商成本与 Kox webhook 未联调。
- 全量 service 回归发现两个非 EdgeCloud 失败：`TestCommandCodeGatewayPassesThroughCatalogProtocols` 单独重跑通过；未修改的 `TestOllamaProbeCallback_StaleLongDoesNotOverrideNewShort` 单独重跑仍失败。本次不修复这些独立功能。
- 本地临时文档、测试凭据、视频和 preview Docker 配置不提交；本机忽略规则只进入 `.git/info/exclude`。
