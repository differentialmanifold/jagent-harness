# 文档导航

[项目介绍](../README.zh-CN.md) · [Quick start](../QUICK_START.md) · [English](README.md)

## 从这里开始

- **首次安装** — [启动 Harness 并发送第一个请求](../QUICK_START.md#install-and-start)。
- **已有服务** — [注册或登录账号](guides/access.md)后打开 **Chat**。还没有设备也可以聊天。
- **在 iPhone 上使用** — [构建 iOS 应用并连接到你的 Harness](../mobile/README.zh-CN.md)。
- **操作文件或运行命令** — 登录[桌面应用](../desktop/README.md)，或[配对另一台电脑](guides/access.md#remote-harness-and-frontend-local-runner)。[架构图](../README.zh-CN.md#整体架构)展示了客户端、账号与设备的关系。

## 使用功能

| 想做什么 | 阅读文档 | 界面入口 |
| --- | --- | --- |
| 交给 Agent 规划、执行并验证任务 | [个人 Agent](guides/agents.zh-CN.md) | Chat、Tasks、Projects |
| 在终端的代码和文件上开展工作 | [项目与会话](guides/projects.md) | Projects → Chat |
| 与其他账号的 JAgent 收发消息 | [联系人](guides/agents.zh-CN.md#联系人) | Contacts |
| 用浏览器检索并核实原文 | [浏览器检索](guides/browser-research.zh-CN.md) | Settings → Skills & MCP |
| 操作设备上的桌面应用 | [Computer Use](guides/skills-and-mcp.zh-CN.md#操作桌面应用) | Chat、Settings → Skills & MCP |
| 浏览共享 Markdown 文件、搜索关键词或查看注入记忆 | [账户 Wiki 与 Dream](guides/knowledge.md#retrieval-and-dreaming) | Knowledge → Wiki |
| 调查 JAgent 的问题并验证修复结果 | [Evolution（英文）](guides/evolution.md) | Evolution（仅限 `local` 账号） |
| 查看评审或撤销修改 | [学习历史](guides/knowledge.md#review-and-correct-knowledge) | Knowledge → Learning history |
| 创建定时任务或调整 Dream 执行时间 | [Cron 计划](guides/knowledge.md#scheduled-tasks) | Tasks → Schedules |
| 选择模型、编辑指令或启用工具 | [配置指南](guides/configuration.md) | Settings 或对应的 Configuration 页 |
| 让 JAgent 配置模型、管理 Console 资源 | [JAgent 管理能力（英文）](guides/configuration.md#ask-jagent-to-configure-jagentharness) | Chat |
| 管理 Skill 文件和 MCP 服务 | [Skills 与 MCP](guides/skills-and-mcp.zh-CN.md) | Settings → Skills & MCP |
| 通过飞书与 Agent 交流 | [飞书连接](guides/feishu.md) | Settings → Channels |
| 接入 Codex 或其他 AI 助手 | [外部 Agent 接入](guides/external-agents.zh-CN.md) | Settings → Advanced → External agents |

## 部署与扩展

| 想做什么 | 阅读文档 |
| --- | --- |
| 登录、管理账号和配对设备 | [接入指南](guides/access.md) |
| 单独启动服务或构建离线 CLI 安装包 | [启动脚本](../scripts/README.md) |
| 调整地址、令牌和启动默认值 | [Quick start 配置表](../QUICK_START.md#configuration-reference) |
| 在另一台机器运行工具、恢复中断的工作 | [Desktop Runner](../sdk/node/README.zh-CN.md) |
| 部署 Go Harness、配置数据库 | [服务端部署](../server/README.md) |
| 启动或打包桌面应用 | [桌面应用（英文）](../desktop/README.md) |
| 开发自定义 Runner，或将 Runner 嵌入 Node.js 应用 | [Node.js SDK](../sdk/node/README.zh-CN.md) |
| 部署网页或开发其他形式的前端 | [Console 部署](../console/README.md) |
| 实现其他语言的客户端或 Runner | [HTTP/JSON 协议](../protocol/README.md)、[OpenAPI](../protocol/openapi.json)、[JSON Schema](../protocol/schema.json) |
| 通过代码调用个人 Agent | [外部 Agent HTTP/SDK 参考](../skills/jagent/references/api.md) |

## 参与开发

部分指南目前仅提供英文版。[开发与文档维护](../CONTRIBUTING.md) 说明新增功能时如何更新文档。[检查发布影响](releasing.md#check-release-impact) 可了解 Harness、Console、桌面应用、npm Runner 和 TestFlight 是否需要更新。
