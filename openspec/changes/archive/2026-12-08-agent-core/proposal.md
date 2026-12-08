## Why

现有循环依赖项目指令、会话文件、插件和编辑证据。非编码应用即使只需要模型与工具往返，也要引入这些依赖。

## What Changes

- 提供可独立导入的 `eagent/sdk/core`，统一处理轮数、工具调用配对、取消和轮间输入。
- 编码运行时通过回调提供上下文、存档、审批、事件和补充输入。现有 `Agent.Run` 保留。

## Capabilities

### New Capabilities

- `agent-core`：与编码场景无关的多轮执行。

### Modified Capabilities

无。

## Impact

影响 Go SDK 运行循环及其测试。不改变会话文件格式，不引入第三方依赖。
