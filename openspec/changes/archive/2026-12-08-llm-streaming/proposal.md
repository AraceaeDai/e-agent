## Why

当前模型调用要等完整响应后才返回，调用方看不到生成过程，也无法区分实际用量和本地估算值。工具参数可能分散在多个片段中，断流时需要明确哪些内容可以展示，哪些调用可以执行。

## What Changes

- 在统一模型包增加同步增量回调、最终消息和可选用量，保留非流式函数。
- OpenAI 兼容适配器解析 Chat Completions SSE，按索引拼接工具调用，拒绝未完成的响应。

## Capabilities

### New Capabilities

- `llm-streaming`：定义模型增量、完成条件、用量和密钥处理。

### Modified Capabilities

无。

## Impact

影响 Go 模型协议和 OpenAI 兼容适配器。无需外部依赖。调用方自行决定如何展示增量。
