# 第 2 天 · 单轮模型调用

[返回分日规格](README.md) · [前一天](day-01.md)

## 当天目标

把普通输入交给可替换的模型，保留本地命令。

## 接口与行为

定义 Model.Complete(ctx, request) 和带角色的消息。离线使用脚本模型，在线适配 OpenAI 兼容 Chat Completions，地址、模型名和密钥从环境读取。

## 状态与异常处理

普通请求只发送当前用户消息。校验 HTTP 状态、响应结构和非空回答。取消、超时、配置缺失各给出可操作提示，禁止输出密钥和原始认证头。

## 验收场景

- [ ] D02-1　无配置执行 /help、/exit → 可用且没有网络请求。
- [ ] D02-2　本地 HTTP 测试服务返回固定回答 → 核对请求角色和模型名，只输出一次回答。
- [ ] D02-3　依次模拟超时、401、空候选和成功 → 每次都能继续，输出不含测试密钥。

## 提交记录

[`5fdae66addd7`](https://github.com/AraceaeDai/e-agent/commit/5fdae66addd70c036d1dc3af6714b299f7d9e140) · `Day 02 (model) 单轮模型调用`

在仓库根目录运行 `git show 5fdae66addd7` 查看当天改动。

## 实现记录

设置 `OPENAI_MODEL`、`OPENAI_API_KEY`，可选 `OPENAI_BASE_URL`（含 /v1）。离线测试替换 HTTP 传输层。

Windows 编译通过，可移植测试在 Go js/wasm 下通过（原生执行受系统策略限制）。自动化覆盖见 [当天测试](../../../go/providers/openai/day02_test.go)。未注明实测的交互和外部服务场景仍待手测。
