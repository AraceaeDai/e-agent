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

### 本地运行

先在环境中设置 `OPENAI_API_KEY` 和 `OPENAI_MODEL`。如需使用兼容 Chat Completions 的其他服务，设置 `OPENAI_BASE_URL`。从仓库根目录执行以下命令。

```sh
cd go
go build -o ../eagent ./cmd/eagent
cd ..
./eagent
```

Windows PowerShell 用户可按[本地构建说明](go/README.md)生成 `eagent.exe`。启动目录就是工作区。开发 e-agent 本身时，从仓库根目录启动即可加载[项目指引](AGENTS.md)。

输入 `/help` 查看命令，`/sessions` 查看会话，`/exit` 退出。这些本地命令无需模型密钥。

### Docker 运行

从仓库根目录执行以下命令。首次启动时在终端录入 DeepSeek 密钥。

```sh
docker compose -f deploy/docker/compose.yaml build
docker compose -f deploy/docker/compose.yaml run --rm agent setup
```

以后启动时省略 `setup`。默认工作区是独立的 Docker 卷，首次创建时为空。要编辑宿主机项目，请按[容器部署说明](deploy/docker/README.md)挂载目录。

## 开发与学习

| 目标 | 入口 |
| --- | --- |
| 了解模型配置、快捷键和权限 | [运行说明](go/README.md) |
| 在 Go 程序中调用 Agent | [独立 SDK 示例](examples/sdk/main.go)，在 `examples/sdk/` 运行 `go run .` |
| 跟读源码并运行验收用例 | [14 天 Go 教程](docs/tutorial/coding-agent-14-days.md)、[分日规格](docs/tutorial/go-14-days/README.md) |
| 理解包依赖和调用链 | [架构导读](docs/architecture.md)、[平台设计](docs/superpowers/specs/2026-12-07-agent-platform-design.md) |
| 查询当前功能约定 | [OpenSpec 规格](openspec/specs) |

## 参与贡献

欢迎提交问题、改进教程或贡献代码。开发环境和测试步骤见[贡献指南](CONTRIBUTING.md)。涉及漏洞时请按[安全说明](SECURITY.md)私下反馈。

本项目采用 [MIT 许可证](LICENSE)。
