# e-agent 的 Go 架构

e-agent 在一个进程内运行。终端负责接收输入，`Agent.Run` 驱动模型和工具交替工作，`Session` 保存跨轮次的历史。读源码时，建议先看 [Run](../go/run.go) 和 [loop](../go/agent.go)，再分别跟进模型请求和工具执行。

[Go 模块](../go/go.mod)有一个命令入口 `cmd/eagent`。其余业务代码都在 `package agent` 中。下图按运行时职责分层，箭头表示调用或数据流，包之间没有这些强制边界。

```mermaid
flowchart TD
    CLI["终端 Run / repl"] -->|"普通输入"| A["Agent.Run"]
    CLI -->|"会话命令"| S["Session 与 JSON 快照"]
    A --> P["prompt / complete<br/>项目说明、Skills、历史与预算"]
    P --> M["Model 函数<br/>默认使用 Online"]
    M -->|"回复或工具请求"| A
    A -->|"依次处理工具请求"| E["execute 与插件钩子"]
    E --> R["Registry.Exec<br/>校验、按需审批、执行"]
    R --> W["工作区工具"]
    R --> X["MCP 工具和插件工具"]
    E -->|"工具结果进入下一轮"| A
    A -->|"保存历史和执行进度"| S
    A -->|"最终回复与命令记录"| CLI
```

## 四层职责

| 层次 | 负责什么 | 源码入口 |
| --- | --- | --- |
| 终端接入 | 读取配置、组装 Agent、处理本地命令、确认操作、响应中断 | [main.go](../go/cmd/eagent/main.go)、[cli.go](../go/cli.go)、[commands.go](../go/commands.go)、[display.go](../go/display.go) |
| 任务循环 | 控制轮数，检查调用 ID，按顺序执行工具，记录结果并决定何时返回 | [run.go](../go/run.go)、[agent.go](../go/agent.go)、[report.go](../go/report.go) |
| 上下文与工具调度 | 决定发给模型的内容、可用工具和每次调用的执行条件 | [prompt.go](../go/prompt.go)、[skills.go](../go/skills.go)、[budget.go](../go/budget.go)、[compact.go](../go/compact.go)、[tools.go](../go/tools.go)、[plugin.go](../go/plugin.go) |
| 外部交互 | 请求模型服务，读写项目文件，启动命令，连接 MCP 服务 | [model.go](../go/model.go)、[workspace.go](../go/workspace.go)、[mcp.go](../go/mcp.go) |

[session.go](../go/session.go) 贯穿各层。终端可以新建或恢复会话，任务循环追加消息，上下文压缩更新摘要，工具执行前后写入进度。

## 一次请求如何完成

以“修复加法函数并运行测试”为例。下面是一条可能的路径，具体工具由模型选择。

1. **组装请求。** `loop` 读取项目的 `AGENTS.md`、技能目录和本次选中的技能。`complete` 每轮加入可见历史和工具定义。窗口不足时，`compact` 尝试概括较早的完整对话，原始历史仍保留在会话中。
2. **读取代码。** 模型返回 `read_file` 调用。执行器把文件内容和版本写回工具消息。下一轮模型才能根据实际内容提出修改。
3. **执行修改。** `execute` 先调用插件的 `Before`，再交给 `Registry.Exec` 校验参数。对于 `edit_file`，工作区检查文件版本和匹配位置，终端展示预览并请求批准。执行结果返回后，插件可通过 `After` 观察结果。
4. **核对测试。** 如果模型调用 `run_command`，程序记录可解析的退出码。成功编辑会清空此前的命令记录。模型结束回答时，[终端展示模块](../go/display.go)附上最近的命令证据或未验证提示。退出码只说明那条命令的结果。
5. **结束本次调用。** 模型不再请求工具时返回回答。取消、错误或达到轮数上限也会结束循环。下次输入可以继续使用同一份会话历史。

审批由调用方通过 `Approve` 提供。工作目录不能隔离外部命令或 MCP 进程，运行前应确认项目和服务可信。

## 状态归属与中断恢复

| 范围 | 主要状态 | 生命周期 |
| --- | --- | --- |
| Agent 实例 | 模型函数、工具表、插件、审批回调、输出、工作目录、预算配置 | 由启动代码组装，可连续处理多次输入 |
| Session | 历史、摘要、技能、未完成调用标记、最近命令结果 | 内嵌在 Agent 中。配置存档目录后可跨进程恢复 |
| 一次 Run | 运行 ID、事件序号、取消上下文、当前轮次、待发送消息、已见调用 ID 集合 | 本次函数调用结束后释放 |

每次调用都有独立的运行 ID，运行事件目前仅在进程内分发。同一个 Agent 会修改共享会话，调用方应串行使用。直接通过 `NewAt` 嵌入时，注意区分项目目录 `Root` 和存档目录 `Dir`。后者为空时，`save` 跳过磁盘写入。

工具执行前，程序保存调用 ID 到 `Started`。拿到结果后，程序追加工具消息、清空标记并再次保存。进程可能在外部操作已经生效、结果尚未保存时退出。`Resume` 会补齐缺失的工具消息，标为结果未知或尚未开始，不自动重放。遇到结果未知时，先检查文件或命令产生的实际变化。

## 扩展时从哪里改

| 需求 | 已有入口 |
| --- | --- |
| 换模型或做离线测试 | 替换 `Agent.Model` 函数，沿用 `Request` 和 `Message` |
| 增加本地工具 | 用 `Registry.Add` 注册定义、风险标记和执行函数 |
| 接入外部工具服务 | 通过 MCP 发现工具并注册到同一个 Registry |
| 提供任务说明 | 使用 Skill。选中的正文随下一次请求进入提示词 |
| 扩展命令、工具或调用钩子 | 用 `Agent.Enable` 注册 Plugin |

## 作为 SDK 调用

[独立示例](../examples/sdk/main.go)通过本地模块依赖导入 eagent，使用固定模型，无需 API 密钥。在仓库根目录执行 `cd examples/sdk` 和 `go run .`。

```go
a := agent.NewAt(projectDir)
a.Dir = sessionDir
a.OnEvent = func(e agent.Event) {
    log.Println(e.RunID, e.Sequence, e.Kind)
}
result, err := a.Run(ctx, "检查项目的测试入口")
```

- [Run](../go/run.go) 返回模型原文和执行状态。状态包括 `completed`、`failed`、`cancelled` 和 `limit_reached`。先检查错误。保存失败时仍可能有模型回复。旧调用方可以继续使用 `Ask` 获取格式化文本。
- `completed` 表示模型结束了本轮对话。检查测试结果时还要看实际执行的命令。`LastCommand`、`LastExit` 和 `Edited` 属于会话，可能来自上一轮。退出码未知时 `LastExit` 为 nil。
- [OnEvent](../go/event.go) 同步接收事件，优先于旧的 Out 输出。每次运行从序号 1 开始。回调应尽快返回，避免重入或修改 Agent。工具结果可能含项目内容，写入外部日志前需自行脱敏。
- 风险工具通过 `Approve` 同步确认。未提供回调时拒绝执行。取消由调用方传入的 context 控制。
- 跨进程恢复时，用相同项目目录创建 Agent，设置存档目录，再调用 `Resume(sessionID)`。检查返回的补全消息，尤其是结果未知的操作。

## 平台接入边界

当前 SDK 和终端仍在同一 Go 包内。示例通过本地 replace 引用，尚未独立发布。下一步可把 CLI 移入单独的包，再用自研适配器将运行结果和事件映射到平台契约。平台负责持久化事件、异步审批和外部引擎管理。

参阅[分日规格](tutorial/go-14-days/README.md)和[通用 Agent 平台与 Go SDK 设计](superpowers/specs/2026-12-07-agent-platform-design.md)。
