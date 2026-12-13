# runtime-control Specification

## Purpose

为单个 Agent 提供并发安全的输入、暂停挂起、无盘快照恢复和子 Agent 扇出接口，通过有序事件报告处理进度，并允许调用方取回未消费的输入。

## Requirements

### Requirement: 运行中可控制输入与安全暂停

系统 SHALL 支持并发补充指令、后续任务、步间暂停（`Pause`）和取消操作，同一实例只允许一个活动运行；暂停或审批挂起后可通过无盘快照（`Snapshot` / `RestoreSnapshot`）与 `Continue` 原地恢复。

#### Scenario: 补充指令优先

- **WHEN** 工具执行期间提交补充指令和后续任务
- **THEN** 所有已声明调用都有对应结果后，下一次模型请求按提交顺序包含补充指令
- **AND** 模型完成当前工作后才按顺序逐项接收后续任务

#### Scenario: 步间暂停与无盘快照恢复续跑

- **WHEN** 运行期间调用 `Pause` 或审批回调返回 `ErrApprovalYield`，将导出的字节快照恢复至新实例并调用 `Continue`
- **THEN** 原运行在当前边界以 `yielded` 状态安全结束，新实例从挂起位置继续完成剩余工具与后续模型轮次

#### Scenario: 取消或失败

- **WHEN** 运行结束且仍有未消费的输入
- **THEN** 调用方可以按队列顺序取回这些输入，系统不会默默丢弃或自动带入新会话

#### Scenario: 并发运行

- **WHEN** 同一实例已有活动运行
- **THEN** 第二个运行请求立即失败，原运行的历史和事件序号不受影响

### Requirement: 全工具策略评估、污染追踪与子 Agent 扇出

系统 SHALL 支持对全部工具传递 `CallID` 与污染态（`Tainted`）评估策略规则、回传结构化拒绝原因、禁止外部工具覆盖内置保留名，并支持受最大递归深度限制的只读子 Agent（`SpawnSubagent`）与并发批处理（`BatchMap`）扇出，将子任务用量与带 `ParentCallID` 的事件汇总至父运行。

#### Scenario: 读取不可信外部输出后升级外发工具审批

- **WHEN** 运行执行标记为 `Untrusted` 的工具后在 `EnforceAll` 策略下继续调用外发工具
- **THEN** 会话标记为 `Tainted`（开启包裹时自动添加 `<untrusted_data>` 边界），后续审批请求携带 `Tainted = true` 与对应 `CallID`

#### Scenario: 批量扇出隔离短上下文并汇总用量

- **WHEN** 调用 `BatchMap` 并发处理多项同构输入，或嵌套调用 `SpawnSubagent` 达到深度上限
- **THEN** 各子项在只读独立短上下文中并行完成且不膨胀父会话历史，子事件携带 `ParentCallID` 冒泡且累计用量合并入父运行，超出最大深度的派生请求返回 `ErrSubagentDepth`

### Requirement: 流式事件与统计

系统 SHALL 按运行顺序发送增量、输入接收、用量和终态通知。增量不得触发工具调用。

#### Scenario: 正常流式响应

- **WHEN** 模型产生多段文本或工具参数，并报告用量
- **THEN** 调用方依次收到增量事件，完整响应仅处理一次，结果及终态事件包含累计用量

#### Scenario: 流中断

- **WHEN** 未组装出完整响应便发生错误
- **THEN** 不执行部分工具调用，不保存部分模型回复，运行以失败或取消结束
