# JAgentHarness

[English](README.md) | **简体中文** · [快速启动（英文）](QUICK_START.md) · [文档导航](docs/README.zh-CN.md)

在网页控制台、JAgent 桌面应用、[iOS 应用](mobile/README.zh-CN.md)或[飞书](docs/guides/feishu.md)里，把目标告诉你的个人 Agent **JAgent**。它能记住之前的工作，在存放文件的电脑上打开 Project，检查执行结果，再回到原对话向你汇报。

## 在本机试一试

1. 在源码仓库里[准备运行环境并配置模型](QUICK_START.md#install-and-start)。
2. 运行 `node scripts/start.mts local` 打开网页控制台，或运行 `node scripts/start.mts desktop` 使用[桌面应用](desktop/README.md)。
3. 选择 **Create account** 注册账号。桌面应用会自动接入本机。要使用网页启动器自动接入的设备，请[登录内置的 `local` 账号](QUICK_START.md#developer-sign-in)。其他网页账号可[配对自己的电脑](docs/guides/access.md#remote-harness-and-frontend-local-runner)。
4. 打开 **Chat**，发送以下请求。

   > 在新工作目录里创建 CHECKLIST.md，写入“运行测试”和“写发布说明”。勾选第一项，再读回文件，告诉我文件路径和剩下的待办项。

在 **Projects** 查看实际的文件操作。然后在原对话里说：“把发布说明也勾上，再检查一次文件。”

[连接已有的 Harness](QUICK_START.md#use-a-remote-harness) · [运行 Go 服务端](server/README.md) · [配对另一台电脑](docs/guides/access.md#remote-harness-and-frontend-local-runner)

## 整体架构

**登录后即可聊天，设备负责执行本地工具。** 客户端负责登录账号和交流，Runner 提供工具。注册到账号下的每个持久化 Runner 实例就是一台**设备**。

```mermaid
flowchart TB
    subgraph Clients["客户端"]
        Desktop["桌面应用"]
        Web["网页控制台"]
        IOS["iOS 应用"]
        Android["Android 应用 · 规划中"]
    end
    subgraph Harness
        User["用户账号"]
        Bot["JAgent"]
        Registry["设备列表"]
        User --> Bot
        Bot -->|委托工作| Team["其他 Agent"]
        Bot --> Internal["恢复 · 评审 · Dream"]
        Bot <-->|互为联系人| Peer["其他账号的 JAgent"]
        User --> Registry
        User -. 仅限 local .-> Evolution["Evolution · 问题跟踪"]
    end
    subgraph Devices["设备"]
        Mac["MacBook<br/>Desktop Runner"]
        Linux["Linux 服务器<br/>Desktop Runner"]
        Robot["家用机器人<br/>Robot Runner<br/>（规划中）"]
    end
    Desktop --> User
    Web --> User
    IOS --> User
    Android -.-> User
    Registry --- Mac
    Registry --- Linux
    Registry -.- Robot
    Desktop -. 内置 .-> Mac
```

**一个日常对话入口。** 登录后直接与 JAgent 对话。它可以在你的账号内创建或复用其他 Agent、调整自身设置并检查执行结果。双方互相添加为[联系人](docs/guides/agents.zh-CN.md#联系人)后，还能跨账号收发文字消息。

**改进 JAgent。** 内置的 [Evolution Agent](docs/guides/evolution.md) 默认调查各账号的失败任务和已报告的问题。只有 `local` 账号可以管理它、开启主动评审和研究，以及查看和讨论问题。

**客户端与 Runner。** 登录网页控制台或 iOS 应用即可聊天，电脑或手机不会因此注册为执行设备。登录桌面应用后，它会打开 Console 并自动启动内置的 Desktop Runner。Linux 服务器上的命令行也运行同一种 Runner，无需图形界面。

**命令在哪台机器上执行？** 你可以在 iPhone 上请 JAgent 测试 Linux 服务器上的仓库。Harness 负责运行 JAgent、管理会话。JAgent 在 Linux 设备上打开 Project，由该设备上的 Runner 执行测试并把结果返回 Harness。你可以在手机上查看 JAgent 的回复。

要在负载均衡器后部署多个 Harness 实例，请参阅[水平扩展](server/README.md#horizontal-scaling)。

## 继续探索

| 想做什么 | 从哪里开始 |
| --- | --- |
| 跨会话跟进任务 | [Agent、Tasks 与 Projects](docs/guides/agents.zh-CN.md) |
| 直接操作代码仓库 | [Project 工作目录与工具](docs/guides/projects.md) |
| 记录偏好或安排定时检查 | [Wiki、Dream 与定时任务](docs/guides/knowledge.md) |
| 让 JAgent 复用脚本或调用服务 | [Skills 与 MCP](docs/guides/skills-and-mcp.zh-CN.md) |
| 请 JAgent 解释或配置当前系统 | [配置指南](docs/guides/configuration.md#ask-jagent-to-configure-jagentharness) |
| 从其他 AI 助手委托任务 | [外部 Agent 接入](docs/guides/external-agents.zh-CN.md) |

<details>
<summary>直接在 Project 聊天时，Runner 如何执行工具</summary>

```mermaid
sequenceDiagram
    participant UI as 前端 Console
    participant S as 服务端 Harness
    participant R as Desktop Runner

    R->>S: 注册本地工具描述，开始长轮询
    UI->>S: GET /api/v1/sessions/{id}/events
    S-->>UI: 推送会话历史并保持 SSE 连接
    UI->>S: POST /api/v1/chat，使用 Prefer: respond-async
    S-->>UI: 返回运行回执（HTTP 202）
    S-->>R: 在长轮询响应中返回对话任务

    R->>S: POST /api/v1/device/chat，推进已领取的任务
    Note over S: 调用模型，执行服务端工具
    S-->>R: 返回客户端工具调用，本次请求结束

    Note over R: 执行本地工具
    R->>S: POST /api/v1/device/chat，提交 role=tool 结果
    Note over S: 追加历史，继续 Agent 循环
    S-->>R: 返回下一批工具调用或最终回答

    R->>S: 上报任务完成
    S-->>UI: 通过会话事件流推送结束事件
```

</details>

[Go 服务端](server/README.md) · [Node.js Runner](sdk/node/README.zh-CN.md) · [HTTP 协议](protocol/README.md) · [开发指南](CONTRIBUTING.md) · [MIT 许可证](LICENSE)
