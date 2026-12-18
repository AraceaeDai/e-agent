# 参与 e-agent 开发

文档纠错、小范围修复可以直接提交 PR。涉及 SDK 接口、权限、会话格式或新扩展机制时，建议先搜索已有 Issue，再描述使用场景、预期行为和兼容性影响。安全问题请按[安全说明](SECURITY.md)私下反馈。

## 跑通第一次测试

安装 Go 1.25.0 或更高版本。首次下载依赖需要网络，回归测试无需模型密钥。从仓库根目录进入主模块。

```sh
cd go
go test -v -run '^TestRepair$' ./sdk
go test ./...
```

TestRepair 会复制一个故意写错的计算器，在临时目录中验证测试先失败、修复后通过。请保留原始样例。

## 找到修改位置

| 想做的事 | 从这里开始 |
| --- | --- |
| 理解一次对话如何执行 | [架构导读](docs/architecture.md)、[分日教程](docs/tutorial/go-14-days/README.md) |
| 修改终端交互 | [CLI](go/internal/cli)、[全屏界面](go/internal/tui) |
| 增加模型或工具 | [模型适配](go/providers/openai)、[工具实现](go/tools)、[SDK 组装](go/sdk/sdk.go) |
| 了解 Skill 的加载方式 | [Skill 实现](go/extensions/skill) |
| 使用 AI 辅助开发 | [仓库指引](AGENTS.md) |

修改已有行为前先看[当前规格](openspec/specs)。如果需要变更规格，说明动机和验收场景，同步更新相应文档。使用 OpenSpec 时遵循[项目配置](openspec/config.yaml)，历史变更可供参考。

## 提交前检查

修复缺陷时，尽量补一个能复现问题的测试。模型相关测试使用固定响应或本地服务。用 gofmt 格式化改动的 Go 文件。

在 `go/` 下执行以下命令。最后一项需要支持竞态检测的工具链，Linux CI 也会执行。

```sh
go vet ./...
go build ./...
go test ./...
go test -race ./...
```

修改 SDK 后，在 `examples/sdk/` 下执行 `go run .`。修改部署配置后，在仓库根目录执行 PowerShell 脚本 `./scripts/test-docker.ps1`，详见[容器说明](deploy/docker/README.md)。

从自己的分支提交 PR，说明改动原因、验证结果和未覆盖的情况。终端交互变化可附脱敏截图。纯文档改动请核对链接和示例命令。

## 发布版本

向 `main` 推送语义化版本 tag（例如 `v0.1.0`）会触发 [.github/workflows/release.yml](.github/workflows/release.yml)，自动完成静态检查与竞态测试，并调用 [scripts/build-release.sh](scripts/build-release.sh) 构建 Linux / macOS / Windows (`amd64`/`arm64`) 压缩包及 `checksums.txt`，发布到 GitHub Releases。

```sh
git tag v0.1.0
git push origin v0.1.0
```

由于 Go 主模块位于子目录 `go/`，若同时希望外部通过 `go get github.com/AraceaeDai/e-agent/go@v0.1.0` 或 `go install ...@v0.1.0` 引用相同版本，可在同一提交上补打并推送子模块 tag（例如 `git tag go/v0.1.0 && git push origin go/v0.1.0`）。
