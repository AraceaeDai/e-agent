# docker-deployment Specification

## Purpose

让用户在安装 Docker 的机器上从仓库源码构建并运行终端。工作区、会话和密钥可跨容器复用，切换模型服务时隔离专用配置。

## Requirements

### Requirement: 从源码部署
部署 SHALL 使用仓库源码和锁定的模块依赖构建，支持交互终端与管道输入。

#### Scenario: 新环境启动
- **WHEN** 用户从仓库执行 Compose 构建并启动
- **THEN** 无需旧镜像、本机 Go 或源码覆盖即可运行

### Requirement: 配置持久化与隔离
部署 MUST 支持隐藏录入密钥、限制文件权限并复用已有工作区和配置卷。

#### Scenario: 重建容器
- **WHEN** 用户复用相同的卷和工作目录
- **THEN** 会话、工作文件和已保存的密钥仍然可用

#### Scenario: 更换服务
- **WHEN** 用户将地址改为其他服务
- **THEN** 不得自动加载 DeepSeek 专用密钥或附加专用请求字段

### Requirement: 模型请求
适配器 SHALL 对 DeepSeek 官方根地址和 v1 地址使用非思考模式。

#### Scenario: 模型请求方式变化
- **WHEN** 在普通和流式调用间切换
- **THEN** 两种调用都关闭思考模式，流式调用保留用量选项
