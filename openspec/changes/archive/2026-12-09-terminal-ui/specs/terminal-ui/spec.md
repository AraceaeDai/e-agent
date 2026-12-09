## ADDED Requirements

### Requirement: 自适应对话
终端 SHALL 在交互模式固定输入和状态区，支持回看消息、选择命令和展开工具结果。

#### Scenario: 调整窗口
- **WHEN** 用户缩小窗口或接收长中文回复
- **THEN** 内容按可用宽度换行，最终回复仅显示一次

#### Scenario: 管道调用
- **WHEN** 输入或输出被重定向
- **THEN** 保留逐行模式，不切换全屏

### Requirement: 审批与中断
终端 MUST 单独显示审批详情，只有明确选择允许并确认后才批准。

#### Scenario: 默认拒绝
- **WHEN** 用户直接回车或取消运行
- **THEN** 待审批操作不得执行
