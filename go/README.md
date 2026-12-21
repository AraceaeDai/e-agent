# Go Coding Agent

使用 Go 1.25.0 或更高版本。在本目录运行 `go test ./...` 做离线回归。运行 `go test -v -run '^TestRepair$' ./sdk` 查看修复练习。测试将 testdata/calculator 复制到临时目录，用固定模型驱动修复，并验证实际测试先失败、后通过。请保留原样例中的减号。

## Go 包入口

新应用可通过 `go get github.com/AraceaeDai/e-agent/go/sdk` 安装并导入 `github.com/AraceaeDai/e-agent/go/sdk`。用 `sdk.NewAt` 组装默认模型和本地工具，或用 `sdk.NewWith` 注入模型和工作区。命令行通过 `internal/cli` 调用 SDK。

参阅[独立调用示例](../examples/sdk/main.go)和[包依赖与调用链](../docs/architecture.md)。

## 启动

可以直接通过仓库脚本一键安装预编译二进制（支持 macOS / Linux / Windows，自动校验 SHA256），或使用 Go 工具链安装：

```sh
# macOS / Linux
curl -fsSL https://raw.githubusercontent.com/AraceaeDai/e-agent/main/scripts/install.sh | sh

# 或使用 Go 1.25.0+
go install github.com/AraceaeDai/e-agent/go/cmd/eagent@latest
```

```powershell
# Windows PowerShell
powershell -c "irm https://raw.githubusercontent.com/AraceaeDai/e-agent/main/scripts/install.ps1 | iex"
```

如需从本地源码构建运行，在 PowerShell 中执行以下命令。提前通过本地环境提供 OPENAI_API_KEY。OPENAI_BASE_URL 可选，默认使用 OpenAI 的 /v1 地址。模型须支持 Chat Completions 工具调用。

```powershell
$env:OPENAI_MODEL = "<模型名>"
go build -o "$env:TEMP/eagent.exe" ./cmd/eagent
# 切换到要操作的可信项目目录后启动
& "$env:TEMP/eagent.exe"
```

无模型配置也可以使用本地命令。输入 `/help` 查看列表，`/sessions` 查找记录，`/resume <id>` 恢复，`/new` 新建。用 `/plan` 与 `/build` 切换只读规划与读写构建模式，用 `/model <name>` 在会话中切换模型。用 `/skills` 和 `/skill <name>` 选择说明（模型也可按需调用 `read_skill` 读取完整技能），`/compact` 压缩发送给模型的历史。项目可在 `.agents/commands/<name>.md` 定义自定义斜杠命令模板（支持 frontmatter `description` 与 `$ARGUMENTS` 参数展开）。退出用 `/exit`。

### 命令行参数

| 参数 | 说明 |
| --- | --- |
| `--model <name>` | 覆盖模型名称；未设置 `EAGENT_WINDOW` 时按模型名自动匹配默认上下文窗口 |
| `--dir <path>` | 指定项目工作区根目录 |
| `--resume <id>` | 按会话编号恢复已有会话 |
| `-p`, `--prompt <text>` | 单次非交互执行一条指令后退出 |
| `--json` | 配合 `-p`/`--prompt` 按行输出脱敏后的 NDJSON 事件流（自动隐去 `OPENAI_API_KEY`） |
| `--plan` | 以只读规划模式启动，拒绝 `write_file`/`edit_file` 并自动放行严格安全的只读命令 |
| `--allow-readonly` | 在构建模式下自动放行严格安全的只读命令（如 `go test`、`git status`、`ls`、`rg`） |
| `--reasoning <mode>` | 覆盖推理思考模式（`enabled`、`disabled`、`low`、`medium`、`high`） |
| `--stream` | 启用流式响应（等效于 `EAGENT_STREAM=1`） |
| `--inline` | 启用内联滚动视口并输出至终端原生 scrollback（等效于 `EAGENT_INLINE=1`） |
| `--plain` | 强制使用逐行控制台模式（等效于 `EAGENT_PLAIN=1`） |
| `--version` | 打印版本号并退出 |

## 交互终端

在交互终端中启动时默认全屏显示；传入 `--inline` 或设置 `EAGENT_INLINE=1`（或在会话内输入 `/inline`）可切换至内联滚动模式，保留终端原生滚轮和文本复制，并通过 `Ctrl+T` 随时切换全屏完整记录。输入或输出重定向时使用逐行模式。设置 `EAGENT_PLAIN=1` 或 `--plain` 可手动切回逐行模式。

| 操作 | 按键 |
| --- | --- |
| 发送、换行 | Enter、Alt+Enter（粘贴多行或制表符自动保护，不误触发送或排队） |
| 搜索命令 | 输入 `/`（含内置命令与 `.agents/commands/*.md` 模板），方向键选择，Enter 确认 |
| 引用项目文件 | 输入 `@` 触发工作区文件模糊补全，↑↓ 选择，Tab 或 Enter 插入路径，Esc 关闭列表 |
| 切换 Plan / Build | 空闲时按 Shift+Tab，或执行 `/plan`、`/build` |
| 切换模型 | 执行 `/model` 打开可筛选的模型选择器（或输入 `/model <name>` 直接切换），同步更新客户端与默认上下文窗口 |
| 选择技能 | 执行 `/skills` 打开可筛选的技能选择器，或使用 `/skill <name>` |
| 切换会话 | `/sessions`，可按会话编号或摘要筛选 |
| 切换视口与完整记录 | `/inline`、`/fullscreen`，内联模式下按 `Ctrl+T` 打开或退出全屏完整记录 |
| 查看思考与工具详情 | Ctrl+O 展开或折叠（默认折叠思考摘要、彩色 Diff 统计及连续只读探索工具） |
| 回看消息 | 全屏或 `Ctrl+T` 记录视图使用鼠标滚轮或 PgUp、PgDn；内联模式使用终端原生滚轮 |
| 运行中补充指令、排队 | Enter、Tab（排队内容实时显示在输入框上方） |
| 工具审批 | 默认拒绝。`y` 允许一次，`a` 本会话按作用域允许，`n`/Esc 拒绝，←→ 选择后 Enter 确认（审批弹窗支持 Diff 着色且屏蔽粘贴误确认） |
| 中断任务 | Ctrl+C。空闲时按 Ctrl+C 退出 |

运行期间状态区会显示动态旋转进度、当前阶段（思考/回复/工具名/审批）与已用耗时；底部显示模型名（只读规划模式下附带 `[Plan 只读]` 标记）、服务端报告的本轮 token 用量（含非零的提示词缓存 `缓存` 与推理 `思考` token 统计）以及最近一次请求的上下文占用估算。工具结果和推理过程可以展开查看。命令记录属于会话，可能来自上一轮。

## 长任务与上下文压缩

运行时在每次对话请求前估算系统提示、工具定义和消息占用的 Token，默认预留 2048 个 Token 用于回复。CLI 按模型选择窗口，也可用 `EAGENT_WINDOW` 覆盖。SDK 可设置 `Agent.Window`、`Reserve` 和 `PruneRatio`。

- 默认估算用量达到窗口的 80% 时，按时间顺序折叠较早的长工具输出，保留最近四条。设置 `PruneRatio = 0` 可关闭提前折叠。
- 请求超出预算时，优先保留最新工具结果，按缺口折叠旧输出。仍放不下时，运行时请求模型概括旧轮次。单轮任务也能在两批工具调用之间压缩，保留当前用户指令和最近一批调用与结果。原始历史仍在会话中。
- `/compact` 可手动压缩。摘要按目标、约束、决策、修改、测试、失败和待办组织，兼容只返回纯文本的摘要模型。摘要请求也受窗口限制，超长记录可能只保留首尾。额外的模型调用计入用量。

在 Agent 空闲时调用 `a.TrackedFiles()` 可查看本会话中文件工具成功读取或修改过的路径及最近一次返回的版本。摘要在预算内优先列出已修改的文件。命令或外部程序引起的变化不会自动反映到清单中，遇到版本冲突请重新读取文件。

## 流式响应和运行控制

默认使用普通请求。若服务支持 Chat Completions SSE 和 `stream_options.include_usage`，启动时传入 `--stream` 或设置 `$env:EAGENT_STREAM = "1"`。终端按换行稳态提交增量 Markdown 文本与推理思考内容，有用量时显示服务报告的 token 数（含 `cached` 与 `reasoning` 细分计数）。断流时本次未完成的回复不会进入历史，也不会执行其中的工具。

在交互终端运行任务时，可以输入以下命令。

| 命令 | 行为 |
| --- | --- |
| `/steer 先检查测试` | 当前批次工具结束后补充指令 |
| `/follow 再总结改动` | 当前任务回答后继续处理 |
| `/cancel` 或 Ctrl+C | 请求取消，结束后列出尚未处理的输入 |

逐行模式等待审批时，输入 `y` 允许一次、输入 `a` 在本会话按作用域允许，输入 `/cancel` 可取消本轮。管道脚本仍按顺序读取任务和审批。取消不会撤销已完成的外部操作。

## 权限与数据

工作目录是文件工具的根目录。运行时会自动读取项目根目录下的 `AGENTS.md` 与本地私有的 `AGENTS.local.md`（若存在），并自动连接项目根目录 `.mcp.json`（可与 `EAGENT_MCP` 合并覆盖）中声明的 MCP 服务。搜索和读取结果可能发送给模型。仅在不含敏感数据的可信练习目录使用。

每次编辑、命令和外部工具调用前核对内容再批准。`run_command` 支持限制在工作区内的相对子目录 `workdir` 与超时秒数 `timeout_sec`；本会话允许（`a`）会对 `run_command` 按子命令（如 `go test`）或精确 shell 参数细分授权范围，不会对所有命令无差别放行。命令和 MCP 服务拥有本机进程权限，可以访问工作目录以外的资源。不要把确认机制当作沙箱。

会话以明文 JSON 保存在用户配置目录下的 eagent 子目录。不要并发修改同一会话或文件。终端分别显示模型回答与实测命令结果，请核对运行的是目标测试。

可选环境变量包括 `EAGENT_WINDOW`、`EAGENT_REASONING`、`EAGENT_STREAM`、`EAGENT_INLINE`、`EAGENT_MCP` 和 `EAGENT_PLUGIN`。配置示例与逐日验收见[分日规格](../docs/tutorial/go-14-days/README.md)。

## 在 Docker 中运行原生测试

参阅[容器部署与配置](../deploy/docker/README.md)。在仓库根目录运行 `./scripts/test-docker.ps1`。首次构建需要联网获取镜像与依赖。静态检查、竞态测试和部署验收在断网环境执行。

检查输出中是否有 `--- PASS: TestRepair`。该用例使用固定模型，实际启动 Go 子进程，验证示例项目修复前失败、修复后通过，并检查会话恢复。
