# 在 Docker 中运行 e-agent

需要 Linux 容器、Docker Compose 和 Buildx。首次构建会下载基础镜像和 Go 模块。宿主机无需安装 Go。

## 镜像目标

`deploy/docker/Dockerfile` 提供两个非 root 运行时目标（均使用用户 `eagent`，`UID 10001` / `GID 10001`）：

- `runtime`（默认）：基于 `golang:1.25.4`，内置 Go 工具链，适合需要执行 `go test` / `go build` 等编程代理任务的场景。
- `runtime-slim`：基于 `debian:bookworm-slim` 与 `ca-certificates`，不含 Go 工具链，镜像体积更小，适合仅需要运行 `eagent` 的轻量环境。

通过环境变量 `EAGENT_DOCKER_TARGET` 切换 Compose 构建目标：

```bash
EAGENT_DOCKER_TARGET=runtime-slim docker compose -f deploy/docker/compose.yaml build
```

## 启动

在仓库根目录执行以下命令。

```powershell
docker compose -f deploy/docker/compose.yaml build
docker compose -f deploy/docker/compose.yaml run --rm agent setup
```

首次使用时粘贴 DeepSeek API Key，输入不会回显。保存后直接进入终端。以后启动只需执行下面这条命令。

```powershell
docker compose -f deploy/docker/compose.yaml run --rm agent
```

输入 `/exit` 退出。每次运行创建独立容器，退出后删除容器并保留命名卷。更新源码后重新构建即可。

## 工作区和已有容器

| 卷 | 容器路径 | 内容 |
| --- | --- | --- |
| `e-agent-work` | `/workspace` | 工作文件 |
| `e-agent-config` | `/home/eagent/.config/eagent` | 会话、DeepSeek 密钥 |

首次安装的工作卷为空，新建的命名卷会自动继承镜像内 `eagent`（`10001:10001`）的目录权限。已有同名卷时会直接复用，Compose 可能提示卷由外部创建。

如果复用旧版以 `root` 运行时创建的 `e-agent-work` / `e-agent-config` 卷，请先修正卷内文件属主（`10001:10001`）或改用新的卷名：

```bash
docker run --rm --user 0:0 \
  -v e-agent-work:/workspace \
  -v e-agent-config:/config \
  debian:bookworm-slim chown -R 10001:10001 /workspace /config
```

之前使用 `docker exec -it e-agent eagent` 的用户可以跳过 setup，进入后用 `/sessions` 恢复。旧容器不会自动更新。避免同时编辑同一项目或会话，不要执行会删除数据卷的 `down -v`。

要直接操作当前目录，可用下面的命令覆盖工作卷挂载。文件修改会写回宿主机。切换项目时请分别设置配置卷名，因为容器内路径相同。在 Linux 宿主机挂载本地目录时，确保目录对 UID `10001` 可写，或在构建时通过 `--build-arg UID=$(id -u) --build-arg GID=$(id -g)` 匹配宿主机用户。

```powershell
docker compose -f deploy/docker/compose.yaml run --rm -v "${PWD}:/workspace" agent
```

## 配置

可将同目录的 `.env.example` 复制为 `.env`，从仓库根目录运行时用 `docker compose --env-file deploy/docker/.env -f deploy/docker/compose.yaml run --rm agent` 显式加载。当前 Shell 中同名变量优先。

- 默认使用 `deepseek-v4-flash` 和流式响应。官方根地址和 `/v1` 地址的请求会关闭思考模式，因为当前会话不保存工具调用所需的推理字段。
- 运行时显式传入的 `OPENAI_API_KEY` 优先。否则仅在 DeepSeek 官方地址读取 `deepseek/key`。再次执行 setup 可替换保存的密钥。
- 其他兼容服务需设置 `OPENAI_BASE_URL` 和 `OPENAI_MODEL`，并从宿主机显式传入密钥。服务不支持流式用量时将 `EAGENT_STREAM` 设为 `0`。

```powershell
docker compose -f deploy/docker/compose.yaml run --rm -e OPENAI_API_KEY agent
```

密钥以明文保存在配置卷，文件权限为 `0600`。容器以非 root 用户 `eagent`（UID `10001`）运行，但容器内执行的工具以及拥有 Docker 权限的宿主机用户仍可访问配置卷中的密钥。仅挂载可信项目，不要将密钥写入镜像或提交到仓库。

## 验收

- Windows（PowerShell）：在仓库根目录运行 `./scripts/test-docker.ps1`
- Linux / macOS（Bash）：在仓库根目录运行 `bash scripts/test-docker.sh`

脚本使用 `test` 构建阶段在断网环境下执行静态检查和竞态测试，随后分别构建并验证 `runtime` 与 `runtime-slim` 镜像：检查非 root 身份、Go 工具链存在性，并用临时卷启动断网容器验证密钥权限、工作文件、会话恢复和服务切换。测试不需要真实密钥。
