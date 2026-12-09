## Why

现有容器依赖本地编译的程序和临时请求适配。新机器无法仅凭仓库重建相同行为，重建时还需要保留既有工作区、会话与密钥。

## What Changes

提供源码构建、交互启动、密钥录入与离线验收。把 DeepSeek 请求差异放在模型适配层。

## Capabilities

### New Capabilities

- `docker-deployment` 容器构建、启动和配置隔离。

### Modified Capabilities

无。

## Impact

涉及模型请求、部署脚本和文档。现有 SDK 接口不变。
