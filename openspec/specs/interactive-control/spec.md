# interactive-control Specification

## Purpose

让终端用户在任务执行期间查看增量输出、调整指令、安排后续任务或取消运行，同时保留工具审批和命令证据。

## Requirements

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
