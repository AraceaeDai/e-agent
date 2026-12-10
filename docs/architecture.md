# e-agent 的 Go 架构

e-agent 在一个进程内运行。终端负责接收输入，`Agent.Run` 驱动模型和工具交替工作，`Session` 保存跨轮次的历史。读源码时，建议先看 [Run](../go/sdk/runtime/run.go) 和 [通用循环](../go/sdk/core/loop.go)和[编码适配器](../go/sdk/runtime/core_adapter.go)，再分别跟进模型请求和工具执行。

[主模块](../go/go.mod)采用单模块、多包结构（模块路径 `github.com/AraceaeDai/e-agent/go`，要求 Go 1.25.0 或更高版本）。外部应用导入 [github.com/AraceaeDai/e-agent/go/sdk](../go/sdk/sdk.go)。命令入口通过 internal/cli 调用同一个 SDK。交互终端使用 [internal/tui](../go/internal/tui/app.go)，重定向使用逐行模式。全屏界面通过[事件桥接](../go/internal/tui/bridge.go)接收增量和审批请求，运行期间只有工作协程访问会话。下图展示运行时调用关系。

```mermaid
flowchart TD
    CLI["终端 Run / repl"] -->|"普通输入"| A["Agent.Run → core.Loop.Run"]
    CLI -->|"会话命令"| S["Session 与 JSON 快照"]
    A --> P["prompt / complete<br/>项目说明、Skills、历史与预算"]
    P --> M["Model 函数<br/>Online 或 Stream"]
    M -->|"回复或工具请求"| A
    A -->|"依次处理工具请求"| E["execute 与插件钩子"]
    E --> R["Registry.Exec<br/>校验、按需审批、执行"]
    R --> W["工作区工具"]
    R --> X["MCP 工具和插件工具"]
    E -->|"工具结果进入下一轮"| A
    A -->|"保存历史和执行进度"| S
    A -->|"最终回复与命令记录"| CLI
```

## 包依赖

- cmd/eagent → internal/cli → sdk。SDK 不依赖 CLI。
- sdk 组装默认模型和工作区。sdk/runtime 只接收模型函数和工具表，不导入 OpenAI 客户端或本地命令实现。
- [模型协议](../go/sdk/model/model.go)、[工具表](../go/sdk/tool/registry.go)、[审批](../go/sdk/policy/approval.go)、[事件](../go/sdk/event/event.go)和[会话](../go/sdk/session/session.go)分别定义在公开包中。
- [文件工具](../go/tools/file/file.go)和[命令工具](../go/tools/shell/shell.go)通过 [Workspace](../go/sdk/workspace/workspace.go) 调用执行环境。默认实现是 workspace/local。使用 sdk.NewWith 可以替换模型和工作区。项目说明、Skills 和会话快照仍从本地读取。
- extensions 下的 mcp、skill 和 plugin 分别负责外部工具、技能目录和插件钩子。

## 分层职责

| 层次 | 负责什么 | 源码入口 |
| --- | --- | --- |
| 终端接入 | 读取配置、组装 Agent、处理本地命令、确认操作、响应中断 | [main.go](../go/cmd/eagent/main.go)、[cli.go](../go/internal/cli/cli.go)、[commands.go](../go/internal/cli/commands.go)、[display.go](../go/internal/output/display.go) |
| 编码运行时 | 组装提示词、管理会话、处理队列、发出事件和保存检查点 | [run.go](../go/sdk/runtime/run.go)、[适配器](../go/sdk/runtime/core_adapter.go)、[运行控制](../go/sdk/runtime/control.go) |
| 通用循环 | 控制轮数，检查调用 ID，按顺序执行工具，记录结果并决定何时返回 | [core.Loop](../go/sdk/core/loop.go) |
| 上下文与工具调度 | 决定发给模型的内容、可用工具和每次调用的执行条件 | [prompt.go](../go/internal/prompt/prompt.go)、[skills.go](../go/extensions/skill/catalog.go)、[budget.go](../go/sdk/runtime/context.go)、[compact.go](../go/internal/history/history.go)、[tools.go](../go/sdk/tool/registry.go)、[plugin.go](../go/extensions/plugin/plugin.go) |
| 外部交互 | 请求模型服务，读写项目文件，启动命令，连接 MCP 服务 | [model.go](../go/providers/openai/client.go)、[workspace.go](../go/workspace/local/local.go)、[mcp.go](../go/extensions/mcp/client.go) |

[session.go](../go/sdk/session/session.go) 贯穿各层。终端可以新建或恢复会话，任务循环追加消息，上下文压缩更新摘要，工具执行前后写入进度。

## 一次请求如何完成

以“修复加法函数并运行测试”为例。下面是一条可能的路径，具体工具由模型选择。

1. **组装请求。** `loop` 读取项目的 `AGENTS.md`、技能目录和本次选中的技能。`complete` 每轮加入可见历史和工具定义。窗口不足时，`compact` 尝试概括较早的完整对话，原始历史仍保留在会话中。
2. **读取代码。** 模型返回 `read_file` 调用。执行器把文件内容和版本写回工具消息。下一轮模型才能根据实际内容提出修改。
3. **执行修改。** `execute` 先调用插件的 `Before`，再交给 `Registry.Exec` 校验参数。对于 `edit_file`，工作区检查文件版本和匹配位置，终端展示预览并请求批准。执行结果返回后，插件可通过 `After` 观察结果。
4. **核对测试。** 如果模型调用 `run_command`，程序记录可解析的退出码。成功编辑会清空此前的命令记录。模型结束回答时，[终端展示模块](../go/internal/output/display.go)附上最近的命令证据或未验证提示。退出码只说明那条命令的结果。
5. **结束本次调用。** 模型不再请求工具时返回回答。取消、错误或达到轮数上限也会结束循环。下次输入可以继续使用同一份会话历史。

审批由调用方通过 `Approve` 提供。工作目录不能隔离外部命令或 MCP 进程，运行前应确认项目和服务可信。

## 状态归属与中断恢复

| 范围 | 主要状态 | 生命周期 |
| --- | --- | --- |
| Agent 实例 | 模型函数、工具表、插件、审批回调、输出、工作目录、预算配置 | 由启动代码组装，可连续处理多次输入 |
| Session | 历史、摘要、技能、未完成调用标记、最近命令结果 | 内嵌在 Agent 中。配置存档目录后可跨进程恢复 |
| 一次 Run | 运行 ID、事件序号、取消上下文、当前轮次、待发送消息、已见调用 ID 集合 | 本次函数调用结束后释放 |

每次调用都有独立的运行 ID，运行事件目前仅在进程内分发。同一实例只允许一个活动运行。运行中可并发调用 Steer、FollowUp 和 Cancel。会话、配置和工具表由运行协程独占。直接通过 `NewAt` 嵌入时，注意区分项目目录 `Root` 和存档目录 `Dir`。后者为空时，`save` 跳过磁盘写入。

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

外部项目可通过 `go get github.com/AraceaeDai/e-agent/go/sdk` 引入 SDK（需要 Go 1.25.0 或更高版本）。[独立示例](../examples/sdk/main.go)通过本地 `replace` 依赖导入 `github.com/AraceaeDai/e-agent/go/sdk`，示例使用别名 `agent`，使用固定模型，无需 API 密钥。在仓库根目录执行 `cd examples/sdk` 和 `go run .`。

```go
a := agent.NewAt(projectDir)
a.Dir = sessionDir
a.OnEvent = func(e agent.Event) {
    log.Println(e.RunID, e.Sequence, e.Kind)
}
result, err := a.Run(ctx, "检查项目的测试入口")
```

- [Run](../go/sdk/runtime/run.go) 返回模型原文和执行状态。状态包括 `completed`、`failed`、`cancelled` 和 `limit_reached`。先检查错误。保存失败时仍可能有模型回复。终端负责格式化输出。
- `completed` 表示模型结束了本轮对话。检查测试结果时还要看实际执行的命令。`LastCommand`、`LastExit` 和 `Edited` 属于会话，可能来自上一轮。退出码未知时 `LastExit` 为 nil。
- [OnEvent](../go/sdk/event/event.go) 同步接收事件。每次运行从序号 1 开始。回调应尽快返回，避免重入或修改 Agent。工具结果可能含项目内容，写入外部日志前需自行脱敏。
- 风险工具通过 `Approve` 同步确认。未提供回调时拒绝执行。调用方可以取消 context 或调用 Cancel。自定义阻塞回调需要自行响应取消。
- 跨进程恢复时，用相同项目目录创建 Agent，设置存档目录，再调用 `Resume(sessionID)`。检查返回的补全消息，尤其是结果未知的操作。

## 非编码任务与运行控制

只需要模型和业务工具时，直接导入 `github.com/AraceaeDai/e-agent/go/sdk/core`。给 `core.Loop` 提供轮数上限、模型函数和工具执行函数，调用 `Run(ctx, history, input)` 取得新历史。循环只依赖模型协议和标准库。业务方负责工具授权、上下文构造和持久化。需要项目说明、文件工具、审批和会话恢复时使用 `sdk.NewAt`。

- 设置 `a.Stream = openai.Stream` 后优先使用流式模型。按索引拼接工具参数。只有成功返回的完整消息可以执行。`ModelDelta` 仅用于显示。
- `UsageReported` 是单次请求的服务端用量。`Result.Usage` 和结束事件累计本次运行已报告的用量，包括自动摘要。服务未报告时无法推断真实消耗。
- `Steer` 在当前批次工具全部配对后加入指令。`FollowUp` 在当前任务回答后逐条执行，共享本次轮数上限。观察 `InputAccepted` 可确认输入已进入历史。
- 并发调用 `Run` 返回 `ErrBusy`。结束后用 `DrainPending()` 取回未消费的两类输入，再决定如何处理。未清空时新运行返回 `ErrPending`。待处理队列只保存在内存中。

## 平台接入边界

SDK 和终端已分包，主模块使用公开路径 `github.com/AraceaeDai/e-agent/go`。独立示例通过本地 replace 指向仓库内的 `go/` 目录以验证未发布改动。平台适配器、事件持久化、异步审批和外部引擎管理仍在规划中。Docker 当前用于运行测试，尚未实现容器工作区。

参阅[分日规格](tutorial/go-14-days/README.md)和[通用 Agent 平台与 Go SDK 设计](superpowers/specs/2026-12-07-agent-platform-design.md)。
