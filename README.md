# e-agent

[![Go 1.25.0+](https://img.shields.io/badge/Go-1.25.0%2B-00ADD8)](go/go.mod) [![MIT](https://img.shields.io/badge/license-MIT-green)](LICENSE)

e-agent 是用 Go 编写的终端编程助手。它可以读取项目、修改文件、执行命令，并在你批准后调用需要授权的工具。你也可以通过 Go SDK 把对话循环接入自己的程序。

- **终端交互**。支持全屏和逐行模式、流式输出、任务中断和运行中补充指令。
- **会话管理**。支持多轮对话、会话恢复和上下文压缩。
- **项目扩展**。支持工作区根目录的 `AGENTS.md`、Skills、MCP 和插件。

## 不用密钥体验一次代码修复

安装 Go 1.25.0 或更高版本，从仓库根目录执行以下命令。首次下载依赖需要联网。

```sh
cd go
go test -count=1 -v -run '^TestRepair$' ./sdk
```

这个测试用固定模型驱动 Agent，在临时目录中修复一个计算器。它会实际运行 Go 测试，验证修复前失败、修复后通过。最后应看到 `PASS: TestRepair`。

## 启动终端助手

只在可信目录运行。文件内容可能发送给模型，命令和 MCP 服务拥有当前进程的权限。使用前请阅读[安全说明](SECURITY.md)。

### 一键安装

安装脚本会从 GitHub Releases 下载对应系统与架构（Linux / macOS / Windows，`amd64` / `arm64`）的二进制压缩包，并强制校验 `checksums.txt` 中的 SHA256 摘要。

- **macOS / Linux**：

```sh
curl -fsSL https://raw.githubusercontent.com/AraceaeDai/e-agent/main/scripts/install.sh | sh
```

- **Windows (PowerShell)**：

```powershell
powershell -c "irm https://raw.githubusercontent.com/AraceaeDai/e-agent/main/scripts/install.ps1 | iex"
```

- **使用 Go 工具链安装（需 Go 1.25.0+）**：

```sh
go install github.com/AraceaeDai/e-agent/go/cmd/eagent@latest
```

安装完成后可运行 `eagent --version` 验证版本；如需指定版本，可在执行前设置 `EAGENT_VERSION=v0.1.0`（PowerShell 中设置 `$env:EAGENT_VERSION = "v0.1.0"`）；如需卸载，可传入 `--uninstall`（[install.sh](scripts/install.sh)）或 `-Uninstall`（[install.ps1](scripts/install.ps1)），卸载不会删除会话与配置目录。

**使用 ChatGPT 订阅**。先安装 [Codex CLI](https://developers.openai.com/codex/cli/)，确保终端能运行 `codex`。如果已经在 Codex CLI 用 ChatGPT 登录，可直接执行第二条命令。

```sh
eagent login chatgpt
eagent --provider chatgpt --stream
```

也可以在交互终端输入 `/login`。凭证由 Codex 管理，适用账号的 Codex 使用额度。订阅模式不会自动改用 API Key。详见[切换模型与登录](go/README.md#模型与登录)。

**使用 API Key**。默认在环境中设置 `OPENAI_API_KEY` 和 `OPENAI_MODEL`（兼容 Chat Completions 的其他服务可设置 `OPENAI_BASE_URL`），然后在目标项目目录运行 `eagent`。输入 `/help` 查看命令，`/sessions` 查看会话，`/exit` 退出；这些本地命令无需模型密钥。

### 从源码运行

从仓库根目录执行以下命令从源码编译并运行：

```sh
cd go
go build -o ../eagent ./cmd/eagent
cd ..
./eagent
```

Windows PowerShell 用户可按[本地构建说明](go/README.md)生成 `eagent.exe`。启动目录就是工作区。开发 e-agent 本身时，从仓库根目录启动即可加载[项目指引](AGENTS.md)。

### Docker 运行

从仓库根目录执行以下命令。首次启动时在终端录入 DeepSeek 密钥。

```sh
docker compose -f deploy/docker/compose.yaml build
docker compose -f deploy/docker/compose.yaml run --rm agent setup
```

以后启动时省略 `setup`。默认工作区是独立的 Docker 卷，首次创建时为空。要编辑宿主机项目，请按[容器部署说明](deploy/docker/README.md)挂载目录。

## 开发文档

| 目标 | 入口 |
| --- | --- |
| 了解模型配置、快捷键和权限 | [运行说明](go/README.md) |
| 在 Go 程序中调用 Agent | [独立 SDK 示例](examples/sdk/main.go)，在 `examples/sdk/` 运行 `go run .` |
| 理解包依赖和调用链 | [架构导读](docs/architecture.md)、[平台设计](docs/superpowers/specs/2026-12-07-agent-platform-design.md) |
| 比较代理的联网、浏览器、读图和办公能力 | [20 道综合测评题与评分规则](docs/agent-evaluation.md) |
| 查询当前功能约定 | [OpenSpec 规格](openspec/specs) |

## 参与贡献

欢迎提交问题、改进文档或贡献代码。开发环境和测试步骤见[贡献指南](CONTRIBUTING.md)。涉及漏洞时请按[安全说明](SECURITY.md)私下反馈。

本项目采用 [MIT 许可证](LICENSE)。
