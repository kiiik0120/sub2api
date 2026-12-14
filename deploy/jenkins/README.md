# Sub2API 主分支镜像

Jenkins 任务 `sub2api-main-image` 通过 Pipeline script from SCM 读取本仓库的 `Jenkinsfile`。Git 配置只检出 `*/main`，保留 `refs/remotes/origin/main`。首次保存后点「立即构建」。成功检出后每五分钟轮询一次，有新提交时构建最新 main，也可以手动重建。

使用具备 Docker Buildx、Git、Bash、GNU sed、Python 3 和上海时区数据的 Linux amd64 节点。节点需能获取 Dockerfile 所列基础镜像和 npm、Go、Alpine 依赖。内置 BuildKit 负责解析 Dockerfile。构建依赖下载沿用节点 Docker 的 HTTPS 出口，运行镜像不设置代理。升级 Dockerfile 时检查语法版本、基础镜像和版本参数。

发布阶段使用 Jenkins 用户名密码凭据 `harbor-robot-creds`，需要目标仓库的拉取和推送权限。每次构建独立登录，结束时清理临时配置。不要将密码、验证码或访问令牌放入 Git 或任务参数。

产物位于 `harbor.local.moglas.cn/library/sub-2-rl`。标签为提交前九位和北京时间，构建完成后可在 Jenkins 下载 `image.txt`，其中包含标签、可直接拉取的摘要引用、完整提交号和版本。只有容器离线版本检查通过后才推送，远端摘要核对通过后才归档。任务不写 latest，不调用 Coolify，不更新运行中的服务。
