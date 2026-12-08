## Why

长任务期间，调用方需要看到模型输出，补充约束并安排下一项工作。现有同步调用只返回最终文本，无法区分排队、实际接收与取消。

## What Changes

- 增加可选模型流、请求用量和运行总量。
- 支持运行中提交补充指令和后续任务，取消后可取回未处理输入。
- 终端接入相同的控制接口。

## Capabilities

### New Capabilities

- `runtime-control` 运行控制、输入队列和流式事件。
- `interactive-control` 终端交互控制。

### Modified Capabilities

无。

## Impact

影响 Go SDK 的运行生命周期、公开事件和 CLI。保留非流式模型路径。队列只在进程内保存。
