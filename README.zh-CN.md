# JAgentHarness

[English](README.md) | **简体中文** · [快速启动（英文）](QUICK_START.md) · [文档导航](docs/README.zh-CN.md)

JAgentHarness 为每位用户提供一个 **mainbot**。它是可以长期对话的个人 Agent，能记住之前的工作，在多次对话之间持续推进同一个目标。你可以在网页或飞书里直接告诉它想完成什么。需要读文件、改代码或运行命令时，mainbot 会创建或复用 Project，检查执行结果，再回到原对话向你汇报。

导出模型环境变量后，运行 `make run` 可构建并启动 Go Harness。要同时启动 Harness、Console 和 Runner，请安装 Node.js 22.18 或更高版本，然后运行 `node scripts/start.mts local`。[Go 服务端](server/README.md)

使用[桌面应用](desktop/README.md)时，运行 `node scripts/start.mts desktop` 可同时启动 Go Harness 和桌面应用。桌面应用复用网页控制台，内置本机 Coding Runner。如果 Harness 已在运行，请使用 `desktop-only`。

## 整体架构

![服务端 Harness 运行 mainbot 和 Project 会话。mainbot 负责规划与检查，Project 通过目标机器主动连接的 Runner 调用本地工具。](assets/architecture.zh-CN.svg)

| 组成 | 职责 |
| --- | --- |
| **mainbot** | 拆解任务、记录依赖、委托工作，并根据 Project 返回的结果调整下一步。它可以从账户共享的 Wiki 中检索相关笔记。 |
| **Project** | 为具体工作提供工作目录、工具和会话。mainbot 可以分别开会话做调研、实现和验证。打开 **mainbot → Projects** 就能查看命令和结果。你也可以自己创建 Project，直接在项目里工作。 |
| **Runner** | 部署在文件或设备所在的机器上。Coding Runner 在那里读写文件、执行 Shell 命令，并主动连接 Harness 回传结果。模型调用、会话历史和虚拟文件存储由服务端负责。 |

只要 Harness 和 Runner 持续运行，项目结果或定时检查就能唤醒 mainbot，让它继续跟进。任务需要另一台机器时，它还可以委托其他 Agent。例如，绑定 Linux Runner 的 mainbot 可以请绑定 Mac Runner 的 Agent 执行 Xcode 构建，拿到结果后继续推进原任务。每个 Agent 都通过自己的 Project 开展工作。

## 第一次和 mainbot 对话

1. 在源码仓库中，将 `.env.example` 复制为 `.env.local`，填入模型名称和服务地址。[运行环境和模型配置](QUICK_START.md#install-and-start)
2. 运行 `node scripts/start.mts local`。在控制台选择 **Sign in with pairing**，在另一个终端执行 `./server/bin/jagent-server users approve CODE`，将 `CODE` 换成界面上的配对码。确认账号后可以设置用户名和密码，然后进入 **Agents → mainbot → Chat**。
3. 发一个能当场核对结果的请求：

   > 帮我在新工作目录准备一份发布清单。把“运行测试”和“写发布说明”写入 CHECKLIST.md，勾选“运行测试”，再读回文件，告诉我文件路径和剩下的一项。

在 **Chat** 里看文件路径和待办项，在 mainbot 的 **Projects** 里看实际读写过程。然后在原对话里说：“把发布说明也勾上，再检查一次文件。”mainbot 可以回到同一工作目录继续。想看它如何跟进更长的任务，可以接着做[个人 Agent 示例](docs/guides/agents.zh-CN.md)。

Linux 无桌面部署可以使用服务账户安装命令，在已登录的控制台中添加设备。默认使用 SQLite，同一服务端安装包也可以连接 PostgreSQL。[Linux 安装](QUICK_START.md#linux-servers-and-existing-services) · [数据库配置](QUICK_START.md#choose-a-database)

## 共享记忆与定时任务

- **记录项目事实。** 让 mainbot 记住发布清单的位置。在 **Agents → Knowledge → Wiki** 打开对应的 Markdown 文件，设置路径（例如 `projects/atlas/release.md`）并添加关键词。用户、Agent 和后台评审写入的内容立即可查。Agent 和 Project 会话通过 BM25 检索与当前问题相关的片段。[Wiki 检索与评审](docs/guides/knowledge.md)
- **查看通用经验。** 默认每天按服务器时间 03:00，mainbot 会启动独立的 Dream 会话，优先检查新增文件，再结合相关条目去重、补充和纠错。在 Wiki 中展开 **Injected memory**，可以查看供所有会话使用的通用原则，最多 1,200 个字符。[检索与 Dream](docs/guides/knowledge.md#retrieval-and-dreaming)
- **安排定时检查。** 可以让 Agent 在每个工作日检查发布清单，也可以在 **Agents → Schedules** 创建计划。填写 `30 9 * * MON-FRI` 表示按服务器时间每周一至周五 09:30 执行。包括 Dream 在内的所有计划都可以编辑或暂停。[定时任务](docs/guides/knowledge.md#scheduled-tasks)

## 还能怎样使用 mainbot

- **询问或配置 JAgentHarness。** Coding Runner 会从运行中的 Harness 同步对应版本的源码。即使在隔离网络，mainbot 也能通过 Runner 本机的 Project 查阅服务端和前端代码、解释运行原理，也可以让它添加模型、安装 Skill 等。[配置指南](docs/guides/configuration.md#ask-mainbot-to-configure-jagentharness)
- **按任务分配工具。** 在每个 Agent 的 **Configuration → Skills & MCP** 中控制可用资源。Agent 派发工作时只选择相关的 Skill 和 MCP 工具，常规编码无需加载浏览器。[配置与示例](docs/guides/skills-and-mcp.zh-CN.md)
- **在另一台电脑上执行工具。** 运行 `jagent runner --server <url>`，在 **System Settings → My Devices** 输入配对码，再在终端确认账号。桌面应用和命令行共用同一种 Runner。[设备配对](docs/guides/access.md)
- **换一种交互入口。** 连接飞书即可收发消息和进展，也可以让其他 AI 助手通过接口使用 Agent。[飞书接入](docs/guides/feishu.md) · [外部 Agent 接入](docs/guides/external-agents.md)

<details>
<summary>直接在 Project 聊天时，Runner 如何执行工具</summary>

```mermaid
sequenceDiagram
    participant UI as 前端 Console
    participant S as 服务端 Harness
    participant R as 客户端 Runner / SDK

    R->>S: 注册本地工具描述，开始长轮询
    UI->>S: POST /api/v1/chat，提交会话和消息
    S-->>UI: 保持 SSE 连接，推送进度
    S-->>R: 在长轮询响应中返回对话任务

    R->>S: POST /api/v1/device/chat，推进已领取的任务
    Note over S: 调用模型，执行服务端工具
    S-->>R: 返回客户端工具调用，本次请求结束

    Note over R: 执行本地工具
    R->>S: POST /api/v1/device/chat，提交 role=tool 结果
    Note over S: 追加历史，继续 Agent 循环
    S-->>R: 返回下一批工具调用或最终回答

    R->>S: 上报任务完成
    S-->>UI: 推送完成结果，结束 SSE
```

</details>

[Go 服务端](server/README.md) · [Node.js Runner](sdk/node/README.zh-CN.md) · [HTTP 协议](protocol/README.md) · [开发指南](CONTRIBUTING.md) · [MIT 许可证](LICENSE)
