# 第 9 天 · 按需加载 Skills

[返回分日规格](README.md) · [前一天](day-08.md)

## 当天目标

让用户查阅技能目录，并为任务选择具体说明。

## 接口与行为

扫描项目约定目录 .agents/skills/<name>/SKILL.md，从元数据读取名称和描述。/skills 展示目录，普通请求只带目录。/skill <name> 为下一次任务加载正文。

## 状态与异常处理

记录实际使用的名称、路径、摘要和正文快照。拒绝越界、重名歧义和无效格式，指出来源。加载只读取文本，不执行附带脚本。

## 验收场景

- [ ] D09-1　准备 review 技能 → 列表显示描述，普通请求找不到正文中的独有句子。
- [ ] D09-2　显式加载后提交任务 → 正文出现一次，下一独立任务不再主动注入。
- [ ] D09-3　改写文件后恢复旧档 → 仍可核对旧版本。未知名称不改变待用技能，脚本计数为零。

## 提交记录

[`7924edc0b225`](https://github.com/AraceaeDai/e-agent/commit/7924edc0b22566ac74ef32be85727e1a401f093d) · `Day 09 (skills) 按需加载 Skills`

在仓库根目录运行 `git show 7924edc0b225` 查看当天改动。

## 实现记录

在 `.agents/skills/review/SKILL.md` 使用单行 name、description 元数据，名称与目录一致。输入 `/skill review` 后提交任务。

Windows 编译通过，可移植测试在 Go js/wasm 下通过（原生执行受系统策略限制）。自动化覆盖见 [当天测试](../../../go/sdk/runtime/day09_test.go)。未注明实测的交互和外部服务场景仍待手测。
