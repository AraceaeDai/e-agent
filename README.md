# e-agent

用 Go 从零实现一个终端 Coding Agent。14 个提交从输入循环开始，逐步加入模型、文件工具、会话恢复、Skills、MCP、上下文压缩和插件。

- [阅读 14 天教程](docs/tutorial/coding-agent-14-days.md)
- [查看每天的规格与验收场景](docs/tutorial/go-14-days/README.md)
- [运行和配置 Go 版](go/README.md)

使用 Go 1.25 或更高版本，在可信的练习目录中使用。命令和外部服务具有当前用户的本机权限。

```sh
cd go
go test ./...
go run ./cmd/eagent
```

输入 `/help` 查看本地命令。连接模型需要配置 `OPENAI_MODEL` 和 `OPENAI_API_KEY`。