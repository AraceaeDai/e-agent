# interactive-control Specification

## Purpose

让终端用户在任务执行期间查看增量输出、调整指令、安排后续任务或取消运行，同时保留工具审批和命令证据。

## Requirements

### Requirement: 会话导航

交互终端 SHALL 提供 `/tree`、`/fork`、`/clone`、`/name` 和 `/continue`。启动参数 `--continue` 或 `-c` SHALL 恢复当前项目最近保存的有效会话，且与 `--resume` 互斥。

#### Scenario: 探索替代方案

- **WHEN** 用户从旧会话选择历史提问，改写后继续，再切回原回答
- **THEN** 两条路径均可恢复，模型只接收选中路径，工具调用与结果保持配对，文件保持现状

#### Scenario: 创建独立会话

- **WHEN** 用户从某个提问分叉或复制当前路径
- **THEN** 系统生成新的会话编号，保留原记录，新会话不继承临时授权或累计费用

### Requirement: 导入和导出

终端 SHALL 支持将当前路径导出为 HTML，将完整对话树导出为 JSONL。导出 MUST NOT 覆盖已有文件。

#### Scenario: 从文件恢复对话

- **WHEN** 用户导入有效的 e-agent JSONL
- **THEN** 终端在当前工作区创建独立会话，保留分支，标记为不可信，不切换服务或执行历史工具

### Requirement: 终端本地操作

终端 SHALL 支持用 `/copy` 复制最后一次完整回复，用 `/reload` 刷新技能、命令模板和 MCP。重载 MUST 重新检查项目 MCP 的授权，跳过未经信任或内容已变更的配置。

#### Scenario: 执行本地命令

- **WHEN** 用户在空闲时输入 `!` 或 `!!` 前缀的命令
- **THEN** 终端通过命令工具审批执行，拒绝或取消审批不会执行命令。单叹号将结果加入上下文，双叹号不会将命令或输出写入会话或发送给模型


### Requirement: 终端运行控制
交互终端 SHALL 在运行中接受方向调整、后续输入和取消，区分工具审批与控制命令。管道脚本 SHALL 保持逐轮执行顺序。

#### Scenario: 取消并取回未处理输入
- **WHEN** 用户在运行中输入 `/steer` 和 `/follow`，并在消费前输入 `/cancel`
- **THEN** 终端取消本轮并显示未处理输入，不自动提交到下一轮

#### Scenario: 审批期间取消
- **WHEN** 终端等待审批时收到取消或输入结束
- **THEN** 终端不得批准该操作

### Requirement: 流式显示
终端 SHALL 允许显式开启流式响应，保留命令证据和错误信息。

#### Scenario: 最终文本已显示
- **WHEN** 终端已逐段显示完整回复
- **THEN** 结束时不重复打印同一回复
