# Go Coding Agent

使用 Go 1.25.0 或更高版本。在本目录运行 `go test ./...` 做离线回归。运行 `go test -v -run '^TestRepair$' ./sdk` 单独验证代码修复流程。测试将 `testdata/calculator` 复制到临时目录，用固定模型驱动修复，并验证实际测试先失败、后通过。请保留原样例中的减号。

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

如需从本地源码构建运行，在 PowerShell 中执行以下命令。下面以 OpenAI 兼容接口为例，需要提供 `OPENAI_API_KEY`。也可以在构建后使用下文的 ChatGPT 登录方式。

```powershell
$env:OPENAI_MODEL = "<模型名>"
go build -o "$env:TEMP/eagent.exe" ./cmd/eagent
# 切换到要操作的可信项目目录后启动
& "$env:TEMP/eagent.exe"
```

无模型配置也可以使用本地命令。输入 `/help` 查看列表，`/sessions` 查找记录，`/resume <id>` 恢复，`/new` 新建。用 `/plan` 与 `/build` 切换只读规划与读写构建模式，用 `/model <name>` 在会话中切换模型。用 `/skills` 和 `/skill <name>` 选择说明（模型也可按需调用 `read_skill` 读取完整技能），`/compact` 压缩发送给模型的历史。项目可在 `.agents/commands/<name>.md` 定义自定义斜杠命令模板（支持 frontmatter `description` 与 `$ARGUMENTS` 参数展开）。退出用 `/exit`。

## 模型与登录

### ChatGPT 订阅

安装 [Codex CLI](https://developers.openai.com/codex/cli/)，确认 `codex --version` 可用。本地用 0.179.0 验证过隔离工具协议。旧版本如果没有 `isolatedDynamicTools` 或 `thread/inject_items`，请先更新。仓库的 Docker 镜像没有预装 Codex。

```sh
eagent login chatgpt
eagent login status
eagent --provider chatgpt --stream
```

- 登录默认打开浏览器。无浏览器环境可用 `eagent login chatgpt --device-auth`。只在官方页面输入本机显示的设备码。使用当前 Codex CLI 的 ChatGPT 登录时可跳过登录步骤。
- 全屏和逐行交互模式都可以用 `/login` 或 `/login --device-auth` 登录并切换到 `chatgpt/auto`。也可直接用 `/model chatgpt/auto` 复用已有登录。顶层 `login` 命令只登录。要默认使用订阅，在启动环境设置 `EAGENT_PROVIDER=chatgpt`。
- `auto` 使用 Codex 默认模型。指定模型可用 `--model chatgpt/gpt-6.3-astra` 或 `/model chatgpt/gpt-6.3-astra`，可用模型和额度取决于账号与工作区。仅登录了 API Key、登录过期或额度耗尽时，订阅请求会失败，不会切换到 API 计费。
- [Codex 负责登录、保存和刷新凭证](https://developers.openai.com/codex/auth/)。`eagent logout chatgpt` 会调用 `codex logout`，同时影响共享该登录的 Codex 客户端。使用前确认当前账户和 `CODEX_HOME`。不要将凭证放进项目或会话。
- 每个模型步骤会启动一个本地 [Codex app-server](https://developers.openai.com/codex/app-server/) 临时线程，将当前上下文和工具定义传给它。只有服务确认隔离后才继续。每步接收一个工具请求，由 e-agent 执行审批和调用，再将结果送入下一步。多工具任务可能需要更多轮次，工具请求返回时尚未上报的用量不会计入统计。

### 原生 API 与兼容接口

| `--provider` | 接口 | 凭证变量 | 默认模型变量 | 服务地址变量 |
| --- | --- | --- | --- | --- |
| `chatgpt` | Codex 订阅 | Codex 登录 | `CHATGPT_MODEL`（默认 `auto`） | 由 Codex 管理 |
| `openai`（默认） | Chat Completions | `OPENAI_API_KEY` | `OPENAI_MODEL` | `OPENAI_BASE_URL` |
| `responses` | OpenAI Responses | `OPENAI_RESPONSES_API_KEY` 或 `OPENAI_API_KEY` | `OPENAI_RESPONSES_MODEL` | `OPENAI_RESPONSES_BASE_URL` 或 `OPENAI_BASE_URL` |
| `anthropic` | Anthropic Messages | `ANTHROPIC_API_KEY` | `ANTHROPIC_MODEL` | `ANTHROPIC_BASE_URL` |
| `gemini` | Gemini streamGenerateContent | `GEMINI_API_KEY` 或 `GOOGLE_API_KEY` | `GEMINI_MODEL` | `GEMINI_BASE_URL` |

OpenAI 和 Anthropic 地址应包含 `/v1`，Gemini 包含 `/v1beta`。设置专用 Responses 密钥后，默认地址为 `https://api.openai.com/v1`，不继承原兼容接口的地址。新增的三个 API 适配器使用 SSE，`--stream` 控制增量展示。推理强度选项适用于支持相应参数的 OpenAI 模型和 Codex。

```sh
eagent --provider responses --model gpt-5.4
eagent --model anthropic/claude-sonnet-5-6 --stream
eagent --model gemini/gemini-3.5-flash -p "解释项目结构"
```

可用 `EAGENT_PROVIDER` 指定默认服务，也可直接在 `--model` 或 `/model` 中写 `服务/模型`。会话内无前缀的模型名沿用当前服务，`/model openai/deepseek-chat` 切回原兼容接口。切换时保留会话，新服务将收到当前上下文，包括历史工具结果。若不希望传递旧内容，请先执行 `/new`。

### 查看和刷新模型列表

输入 `/model` 打开选择器，逐行模式会打印列表。e-agent 并行查询已配置密钥的 Chat Completions、Responses、Anthropic 和 Gemini 服务，并通过本地 Codex 查询订阅模型。查询只读取模型信息，不发送会话内容。如果同一个 OpenAI 地址和密钥用于两个接口，只查询一次。服务返回的模型可能只支持部分接口或工具。

列表在当前进程中缓存 5 分钟。输入 `/model --refresh` 或在模型选择器内按 `Ctrl+R` 可立即刷新。某个 API 查询失败时，优先保留该服务上次成功的列表，没有缓存时显示预设项。失败后 30 秒内再次打开会沿用结果，手动刷新不受限制。随时可以用 `/model 服务/模型名` 直接切换到列表外的模型。

### 会话内调整推理强度

程序通过 Codex 的 `model/list` 读取订阅模型支持的档位，并用不发送消息的临时线程查询 `chatgpt/auto` 实际使用的模型和推理强度。其他接口的推理档位由本地适配器提供。

| 操作 | 效果 |
| --- | --- |
| `/thinking` 或 `/reasoning` | 打开推理强度选择器，逐行模式打印当前值和可选档位 |
| `Ctrl+R` | 空闲时循环切换当前模型支持的档位，保留输入草稿 |
| 选择器内按 Enter 或输入 `/thinking high` | 从下一次模型请求起应用，随会话保存 |
| 选择器内按 `Ctrl+S` 或输入 `/thinking high --save` | 同时设为此服务下该模型的默认值 |
| `/thinking auto --save` | 清除该模型的个人默认值，恢复接口默认设置 |

默认值保存在用户配置目录的 `eagent/thinking.json`。恢复会话时优先采用显式命令行参数，再读取会话保存的模型和档位。新会话与切换模型时按模型偏好、`EAGENT_REASONING`、接口默认值的顺序选择。若已有档位不适用，使用目标模型的默认值。手动选择不支持的档位会提示错误并保持原设置。并非所有模型都能调节推理强度。

### 模型费用统计

输入 `/cost` 查看本会话的预估美元费用、各模型请求次数、输入、缓存命中、输出和推理 token。默认底栏常驻显示累计费用，从 `$0.000` 开始，低于 `$0.001` 的非零金额显示为 `<$0.001`。关闭 Token 明细后仍显示费用。服务未报告用量且尚无估算时显示 `费用 —`。逐行模式和单次运行在 token 行显示每次请求的估算。切换模型后分别累计，`/resume` 恢复已保存的金额，`/new` 清零。旧会话缺少计价记录的部分不补算。

统计只包含服务已上报的用量，包括摘要、AI 审批和子任务。普通输入按输入总数扣除缓存命中后计价，缓存命中按缓存价计费，推理已包含在输出中。ChatGPT 订阅能匹配公开模型价格时按 API 单价折算，金额标注“订阅折算”，仅供比较，无需额外支付这笔 API 费用。缺少单价或仅返回总 token 数时，`/cost` 标记未计价。合计带有“部分”时，表示还有请求未计价。

内置[部分模型的文本单价](internal/models/pricing.go)，参考 [OpenAI](https://developers.openai.com/api/docs/models/gpt-5.4)、[Anthropic](https://platform.claude.com/docs/en/about-claude/pricing)、[Google](https://cloud.google.com/model-garden/pricing) 和 [DeepSeek](https://api-docs.deepseek.com/quick_start/pricing/) 的公开价格。DeepSeek 按请求完成时的 UTC 工作日峰谷时段估算，未处理节假日。长上下文阶梯、缓存写入附加费、图片差价、免费额度及折扣可能影响实际账单。

使用代理、自定义模型或其他价格时，在启动前设置 `EAGENT_PRICING`。键使用 `/cost` 显示的完整服务和模型名。以下示例的单价单位为美元每百万 token，省略 `cached` 时沿用 `input`。

```powershell
$env:EAGENT_PRICING = '{"openai/demo":{"input":1,"cached":0.25,"output":2}}'
```

`--json` 的 `usage_reported` 事件包含 `Usage.model` 和 `Usage.cost`，`run_finished` 的 `Usage.cost` 是本轮合计。费用字段包括 `estimated_usd`、`priced_requests`、其中按订阅折算的 `subscription_requests` 和 `unpriced_requests`，零值省略。

### 命令行参数

| 参数 | 说明 |
| --- | --- |
| `--provider <name>` | 选择模型服务，支持 `chatgpt`、`openai`、`responses`、`anthropic`、`gemini` |
| `--model <name>` | 覆盖模型名称；未设置 `EAGENT_WINDOW` 时按模型名自动匹配默认上下文窗口 |
| `--dir <path>` | 指定项目工作区根目录 |
| `--resume <id>` | 按会话编号恢复已有会话 |
| `-c`、`--continue` | 继续当前项目最近保存的有效会话，与 `--resume` 互斥 |
| `-p`, `--prompt <text>` | 单次非交互执行一条指令后退出 |
| `-i`, `--image <path>` | 附加一张本地图片并单次运行。可重复使用，也可省略 `-p` |
| `--json` | 配合 `-p`、`--prompt` 或 `--image` 按行输出脱敏后的 NDJSON 事件流（隐去已配置的模型 API 密钥） |
| `--plan` | 以规划模式启动，拒绝 `write_file`、`edit_file` 和 `multi_edit`。手动审批模式下按只读命令规则放行 |
| `--allow-readonly` | 手动审批模式下按规则放行部分命令（包括会执行项目代码的 `go test`）。AI 审批开启时仍逐次审批 |
| `--reasoning <mode>` | 指定推理强度，如 `low`、`medium`、`high`、`xhigh` 或 `max`，支持的档位以 `/thinking` 为准 |
| `--stream` | 启用流式响应（等效于 `EAGENT_STREAM=1`） |
| `--inline` | 启用内联滚动视口并输出至终端原生 scrollback（等效于 `EAGENT_INLINE=1`） |
| `--plain` | 强制使用逐行控制台模式（等效于 `EAGENT_PLAIN=1`） |
| `--version` | 打印版本号并退出 |

## 图片输入

选择支持视觉输入的模型。在全屏、内联或逐行模式中输入 `检查 @截图.png 的布局`，路径含空格时写成 `@"界面 截图.png"`。图片引用前用空格或换行分隔。`@` 只读取项目内的图片，其他文件引用仍作为文字发送。

Windows 全屏和内联模式还可以用 `Ctrl+V` 粘贴截图。如果终端拦截了这个快捷键，改用 `Alt+V`。输入框会插入 `[图片#1]`，等图片就绪后按 Enter 发送。删除标记即可移除图片。

单次运行可以传入项目相对路径或绝对路径。下面的命令按顺序附加两张图。

```sh
eagent -p "对比两张截图的布局" --image before.png --image "after 2.png"
```

每条消息最多附加 4 张图片，每张不超过 4 MiB。支持 PNG、JPEG、GIF 和 WebP，具体格式还取决于模型。图片会发送给配置的模型服务，并以 Base64 存入本地明文会话。恢复会话或切换模型时，上下文里的图片会再次发送。处理敏感截图前请先检查内容和模型服务。

SDK 可调用 `a.RunWithParts(ctx, "检查布局", sdk.ContentPart{Type: "image", MediaType: "image/png", Data: base64.StdEncoding.EncodeToString(data)})`。运行中可用 `SteerWithParts` 和 `FollowUpWithParts` 补充图片。

## 交互终端

在交互终端中启动时默认全屏显示；传入 `--inline` 或设置 `EAGENT_INLINE=1`（或在会话内输入 `/inline`）可切换至内联滚动模式，保留终端原生滚轮和文本复制，并通过 `Ctrl+T` 随时切换全屏完整记录。输入或输出重定向时使用逐行模式。设置 `EAGENT_PLAIN=1` 或 `--plain` 可手动切回逐行模式。

| 操作 | 按键 |
| --- | --- |
| 发送、换行 | Enter、Alt+Enter（粘贴多行或制表符自动保护，不误触发送或排队） |
| 搜索命令 | 输入 `/`（含内置命令与 `.agents/commands/*.md` 模板），方向键选择，Enter 确认 |
| 引用项目文件 | 输入 `@` 触发工作区文件模糊补全，↑↓ 选择，Tab 或 Enter 插入路径，Esc 关闭列表 |
| 切换 Plan / Build | 空闲时按 Shift+Tab，或执行 `/plan`、`/build` |
| 项目信任 | `/trust` 查看状态，`/trust on` 信任当前项目并开启 AI 逐次审批，`/trust off` 撤销 |
| 切换模型 | 执行 `/model` 打开可筛选的模型选择器（或输入 `/model <name>` 直接切换），同步更新客户端与默认上下文窗口 |
| 选择技能 | 执行 `/skills` 打开可筛选的技能选择器，或使用 `/skill <name>` |
| 切换会话 | `/sessions`，可按会话编号或摘要筛选 |
| 界面与底栏设置 | `/ui` 或 `/open-tui`（4 个分页：常规/外观/底栏/运行统计，默认 Unicode 图标，支持 `auto`/`nerd`/`ascii`、底栏嵌入边框、光标样式、工具视图与遥测项切换，持久化到配置目录 `eagent/open-tui.json`） |
| 切换视口与完整记录 | `/inline`、`/fullscreen`，内联模式下按 `Ctrl+T` 打开或退出全屏完整记录 |
| 查看思考与工具详情 | Ctrl+O 展开或折叠（默认使用紧凑工具视图并附 Diff 预览与耗时、流式思考预览及连续只读探索工具折叠，可在 `/ui` 切回经典视图或调整预览行数） |
| 回看消息 | 全屏或 `Ctrl+T` 记录视图使用鼠标滚轮或 PgUp、PgDn（回看时显示回到最新提示，按 Esc 返回）；内联模式使用终端原生滚轮 |
| 运行中补充指令、排队 | Enter、Tab（排队内容实时显示在输入框上方） |
| 工具审批 | 默认拒绝。`y` 允许一次，`a` 本会话按作用域允许（仅手动模式），`n`/Esc 拒绝，←→ 选择后 Enter 确认（审批弹窗支持 Diff 着色且屏蔽粘贴误确认） |
| 中断任务 | Ctrl+C。空闲时按 Ctrl+C 退出 |

交互终端采用参考 `pi-open-tui` 的布局：顶部展示品牌双栏 Header（含像素块 Logo、模型、目录与快捷命令提示，可在 `/ui` 关闭）；输入框带圆角边框并在运行期间嵌入动态阶段与已用耗时；下方提供响应式双行 Starship 底栏（第一行按可用宽度智能裁剪当前目录、可选主机名与会话 ID、Git 分支与状态计数、项目运行环境、计时与实时 TPS 估算以及上下文进度条；第二行展示模型、模式、推理级别与 Token 输入/缓存命中率/输出/思考计数）。每次运行完成后，底部会输出一条可配置的单轮遥测汇总（TPS、TTFT、总耗时、Token 细分与卡顿）。未信任项目不会执行本地 Python 解释器或读取 `.venv/pyvenv.cfg`。命令记录属于会话，可能来自上一轮。

## 会话分支与导出

输入 `/name 登录方案` 命名当前会话，`/name` 查看名称。可在 `/sessions` 按名称搜索。重新启动时用 `eagent -c`，在交互终端中用 `/continue` 继续当前项目最近保存的会话。如果项目没有有效记录，程序会提示。

| 命令 | 行为 |
| --- | --- |
| `/tree` | 查看会话树，星号标出当前路径，箭头后的编号指向父节点。选中提问会回到该问题之前，选中回答或工具批次会从该节点之后继续。原分支保留，可随时切回 |
| `/fork` | 选择历史提问，从提问之前创建独立会话 |
| `/clone` | 将当前路径复制到独立会话，保留原会话 |
| `/export` 或 `/export report.html` | 导出当前路径的可读 HTML，图片显示为占位符 |
| `/export history.jsonl` | 导出所有分支，包含工具参数、输出、推理记录和内嵌图片等明文数据，分享前请检查 |
| `/import history.jsonl` | 读取 e-agent 导出的 JSONL（最大 256 MiB），创建新会话，沿用当前工作区和模型。导入内容标为不可信，不会执行历史工具 |

全屏和内联终端可筛选节点，选择提问会将内容和已保存的图片放回输入框。逐行模式先列出节点，再输入 `/tree 3` 或 `/fork 3`，然后手动输入新问题。两种模式都可以直接指定编号，`/tree 0` 返回根节点。

切换分支只改变对话历史，**不会回滚工作区文件或撤销命令**。同一会话中的各分支共用累计费用，切换时清除旧路径的压缩摘要和临时授权。新建独立会话后费用从零开始。导入和导出路径均限制在项目内，导出不会覆盖已有文件。

## 终端快捷命令

- 在交互提示符中输入 `!git status`，命令完成后显示输出和退出码，并将结果作为不可信数据加入后续对话。输入 `!!git status` 仅在本地显示，命令和输出不进入会话。两者均使用现有命令审批流程，可用 Ctrl+C 取消，不主动请求模型。Windows 使用 Windows PowerShell，其他系统使用 `/bin/sh`。请勿在 `-p` 中使用这些快捷命令。
- `/copy` 将最后一条完整助手回复复制到系统剪贴板。没有可用剪贴板时会显示错误。
- `/reload` 重新读取技能和命令模板，清除临时授权并重新连接 MCP。全屏和内联终端还会刷新界面配置及文件补全列表。项目说明在下一轮读取。修改项目 MCP 配置后，先检查启动命令，再用 `/trust on` 授权变更。

## 长任务与上下文压缩

运行时在每次对话请求前估算系统提示、工具定义和消息占用的 Token，默认预留 2048 个 Token 用于回复。CLI 按模型选择窗口，也可用 `EAGENT_WINDOW` 覆盖。SDK 可设置 `Agent.Window`、`Reserve` 和 `PruneRatio`。

- 默认估算用量达到窗口的 80% 时，按时间顺序折叠较早的长工具输出，保留最近四条。设置 `PruneRatio = 0` 可关闭提前折叠。
- 请求超出预算时，优先保留最新工具结果，按缺口折叠旧输出。仍放不下时，运行时请求模型概括旧轮次。单轮任务也能在两批工具调用之间压缩，保留当前用户指令和最近一批调用与结果。原始历史仍在会话中。
- `/compact` 可手动压缩。摘要按目标、约束、决策、修改、测试、失败和待办组织，兼容只返回纯文本的摘要模型。摘要请求也受窗口限制，超长记录可能只保留首尾。额外的模型调用计入用量。

在 Agent 空闲时调用 `a.TrackedFiles()` 可查看本会话中文件工具成功读取或修改过的路径及最近一次返回的版本。摘要在预算内优先列出已修改的文件。命令或外部程序引起的变化不会自动反映到清单中，遇到版本冲突请重新读取文件。

## 流式响应和运行控制

默认的 Chat Completions 接口使用普通请求。若服务支持 Chat Completions SSE 和 `stream_options.include_usage`，启动时传入 `--stream` 或设置 `$env:EAGENT_STREAM = "1"`。终端按换行稳态提交增量 Markdown 文本与推理思考内容，有用量时显示服务报告的 token 数（含 `cached` 与 `reasoning` 细分计数）。断流时本次未完成的回复不会进入历史，也不会执行其中的工具。

在交互终端运行任务时，可以输入以下命令。

| 命令 | 行为 |
| --- | --- |
| `/steer 先检查测试` | 当前批次工具结束后补充指令 |
| `/follow 再总结改动` | 当前任务回答后继续处理 |
| `/cancel` 或 Ctrl+C | 请求取消，结束后列出尚未处理的输入 |

逐行模式等待审批时，输入 `y` 允许一次，输入 `/cancel` 可取消本轮。手动审批模式下，输入 `a` 在本会话按作用域允许。管道脚本仍按顺序读取任务和审批。取消不会撤销已完成的外部操作。

## 权限与数据

工作目录是文件工具的根目录。运行时会自动读取项目根目录下的 `AGENTS.md` 与本地私有的 `AGENTS.local.md`（若存在）。搜索和读取结果可能发送给模型。仅在不含敏感数据的可信项目目录使用。

### 项目信任与 AI 审批

默认手动审批。先核对项目路径和 `.mcp.json` 中的启动命令，再输入 `/trust on`。信任记录按解析符号链接后的根目录保存在用户配置目录的 `eagent/trust` 下，重启后有效，子目录单独启动时不继承。CLI 在启动或执行 `/reload` 时加载已信任项目的 `.mcp.json`。用户设置的 `EAGENT_MCP` 仍会加载，同名服务以环境配置为准。`/trust off` 停止项目服务并恢复手动审批。切换信任会清除本会话的临时授权。

项目新增或更改 `.mcp.json` 后，CLI 会跳过该配置。核对后再次输入 `/trust on` 并执行 `/reload` 即可加载。此检查只比对配置文件内容，不检查启动命令引用的脚本。

开启后，终端显示 `[AI 审批]`。需要审批时，程序先检查本地规则。部分查询命令（如 `git status`、`git diff --stat`）和带版本校验的常见源码、文档编辑可交给当前模型。审批请求单独发送最近的用户指令、工具参数和预览，不提供工具，额外用量计入本轮。只有明确的低风险结论能批准一次。

外部工具、执行脚本或测试、推送、未带版本的写入、项目命令模板触发的操作和受不可信输出影响的请求都保留人工确认。模型超时、报错或拿不准也转人工。此时用 `y` 允许一次，`n` 拒绝，不提供会话放行。`-p` 无人确认时拒绝该操作。AI 可能误判，项目代码仍以当前进程权限运行。

### 命令输出与多块编辑

- 本地 `run_command` 每个输出流预览最多 16000 字节。超过时结果会带 `output_id`。模型可用 `read_output` 指定 `output_id`、`stream`（默认 `stdout`，也可用 `stderr`）、字节偏移 `offset` 和每页字节数 `limit`（1 到 16000），跟随 `next_offset` 直到 `eof`。同一工具表只在内存保留最近 4 次长输出，每个流最多 4 MiB，超限标记为 `stdout_capped` 或 `stderr_capped`。只能在原会话回读，重启后失效。已读片段可能进入会话记录。
- `multi_edit` 接收 `path`、`read_file` 返回的 `version` 和 1 到 100 组包含 `old`、`new` 的 `edits`。所有块都在同一份原文中精确匹配一次，不能重叠。合并预览、审批一次，写入前再次校验版本。任一块失败、预览超限、版本冲突或审批被拒绝，整个批次都不写入。

每次编辑、命令和外部工具调用前核对内容再批准。`run_command` 支持限制在工作区内的相对子目录 `workdir` 与超时秒数 `timeout_sec`；本会话允许（`a`）会对 `run_command` 按子命令（如 `go test`）或精确 shell 参数细分授权范围，不会对所有命令无差别放行。命令和 MCP 服务拥有本机进程权限，可以访问工作目录以外的资源。不要把确认机制当作沙箱。

会话以明文 JSON 保存在用户配置目录下的 eagent 子目录。不要并发修改同一会话或文件。终端分别显示模型回答与实测命令结果，请核对运行的是目标测试。

可选环境变量包括 `EAGENT_WINDOW`、`EAGENT_REASONING`、`EAGENT_STREAM`、`EAGENT_INLINE`、`EAGENT_MCP` 和 `EAGENT_PLUGIN`。

## 在 Docker 中运行原生测试

参阅[容器部署与配置](../deploy/docker/README.md)。在仓库根目录运行 `./scripts/test-docker.ps1`。首次构建需要联网获取镜像与依赖。静态检查、竞态测试和部署验收在断网环境执行。

检查输出中是否有 `--- PASS: TestRepair`。该用例使用固定模型，实际启动 Go 子进程，验证示例项目修复前失败、修复后通过，并检查会话恢复。
