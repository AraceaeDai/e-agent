# llm-streaming Specification

## Purpose

统一模型增量、完整消息和用量的表示。调用方可以即时展示输出，并在完整响应通过校验后执行工具。服务端报告的用量与本地预算估算分别记录。

## Requirements

### Requirement: 模型增量与最终消息

模型层 SHALL 同时提供非流式和流式调用。流式回调只用于展示，成功返回的完整消息可供执行。

#### Scenario: 收到文本与交错工具调用

- **WHEN** 服务按 SSE 发送文本和多个工具的参数片段，随后给出有效结束原因和 [DONE]
- **THEN** 调用方可在结束前收到增量，最终消息按索引输出完整工具调用

#### Scenario: 断流或取消

- **WHEN** 响应提前结束、工具参数不完整、服务拒绝完成或调用方取消
- **THEN** 返回错误和空消息，取消时保留上下文错误，已发出的片段不能触发工具执行

### Requirement: 保留服务报告的用量

两种调用方式 SHALL 区分缺失用量与已报告用量，并从后续模型请求中移除历史用量。

#### Scenario: 服务返回用量

- **WHEN** 响应提供输入、输出和总令牌数
- **THEN** 消息包含对应计数，本地序列化后仍可读取，后续请求不携带这些计数

#### Scenario: 服务未提供用量

- **WHEN** 合法回复未附带用量
- **THEN** 用量为空，不伪造估算值

### Requirement: 保护当前模型密钥

适配器 SHALL 对文本中的当前 API 密钥脱敏，并拒绝含该密钥的工具字段。

#### Scenario: 密钥跨片段返回

- **WHEN** 同一文本或工具字段的多个片段拼成当前密钥
- **THEN** 回调和最终结果不暴露该字段中的密钥，工具字段命中时返回错误

### Requirement: 选择模型服务

CLI、逐行终端和全屏终端 SHALL 支持选择 Chat Completions、Responses、Anthropic Messages、Gemini 与 ChatGPT 订阅。默认保留原有兼容接口。切换时 SHALL 同时更新普通与已启用的流式调用，保留历史和显式窗口设置。

#### Scenario: 跨服务切换

- **WHEN** 用户输入 `/model anthropic/example`，随后输入 `/model next`
- **THEN** 两次都使用 Anthropic 服务和相应凭证，第二次使用模型 `next`

### Requirement: 动态获取模型列表

逐行终端和全屏终端执行 `/model` 时 SHALL 查询已配置凭证的模型服务和本地 Codex，按服务显示模型并在进程内缓存结果。列表请求 MUST NOT 包含会话内容或其他服务的凭证。用户 SHALL 能直接输入列表外的模型名。

#### Scenario: 刷新模型列表

- **WHEN** 用户执行 `/model --refresh` 或在模型选择器内按 Ctrl+R
- **THEN** 终端跳过缓存重新查询，保留当前模型和筛选词，关闭选择器后到达的结果不会重新打开选择器

#### Scenario: 某个 API 无法列出模型

- **WHEN** 某个 API 请求超时、返回空列表或查询失败
- **THEN** 终端保留其他服务的查询结果，提示失败的服务并显示其上次成功的列表，没有缓存时使用预设项

### Requirement: ChatGPT 订阅登录与工具隔离

订阅模式 MUST 通过本地 Codex 管理浏览器或设备码登录，MUST 检查账户类型和临时线程隔离状态。e-agent 不存储 OAuth 令牌，订阅失败时 MUST NOT 自动切换到 API Key。

#### Scenario: 没有订阅登录

- **WHEN** 用户选择订阅模式，但 Codex 未登录或只登录了 API Key
- **THEN** 返回登录提示，不启动模型线程

#### Scenario: 工具调用交回本地审批

- **WHEN** Codex 确认隔离并请求一个本次声明的工具
- **THEN** 由 e-agent 原有策略与审批流程处理，下一步可看到工具结果或拒绝信息

#### Scenario: 客户端不支持隔离

- **WHEN** Codex 未确认独立的临时线程或动态工具隔离
- **THEN** 停止请求，不发送历史和用户输入，不执行工具
