# 将 Codex 或其他助手接入 JAgent

[文档](../README.zh-CN.md) · [English](external-agents.md) · [个人 Agent](agents.zh-CN.md)

[JAgent Skill](../../skills/jagent/SKILL.md) 告诉外部助手如何选择对话、提交目标和核对结果。内置的 Node.js 客户端通过 HTTP 直接连接 Harness，无需配置 MCP。你也可以在 **Chat** 中查看同一对话。

## 安装 Skill

1. 在网页或桌面端打开 **Settings → Advanced → External agents → Download JAgent Skill**。压缩包包含使用说明、HTTP 客户端和 API 参考，不含凭据或个人知识。
2. 将解压后的 `jagent` 文件夹放入**外部助手**的 Skills 目录，保留 `SKILL.md`、`scripts/` 和 `references/`。使用 [Codex](https://developers.openai.com/codex/skills/) 时，个人安装路径为 `~/.agents/skills/jagent/`，仅在单个仓库使用时放在该仓库的 `.agents/skills/jagent/`。
3. 在外部助手的运行环境中提供 Node.js 22.18 或更高版本，无需安装 npm 依赖。

也可以下载发布包 `jagent-skill-<version>.zip`，或直接复制仓库中的 [`skills/jagent/`](../../skills/jagent)。

## 配对外部助手

1. 把 Harness 地址告诉助手，例如“请用 JAgent Skill 配对 https://jagent.example.com ，名称为笔记本上的 Codex”。远程连接请使用 HTTPS。客户端通过 `JAGENT_SERVER_URL` 读取地址，省略 `/api/v1`，默认连接 `http://127.0.0.1:18181`。
2. 登录自己的账号，打开 **Settings → Advanced → External agents → Pair assistant**，输入助手提供的配对码。配对码五分钟内有效。核对名称、配对码、账号和权限。请拒绝任何非本人发起的请求。
3. 批准后通知助手完成配对。请保持登录，直到 **Awaiting assistant** 变为 **Access granted**。助手会在本地保存令牌并用 `whoami` 核对账号。等待期间也可以撤销授权。

Skill 在 `~/.jagent/external/` 下为每个 Harness 地址保存一个令牌。多个助手共用同一系统账号时，请分别设置独立的私有目录 `JAGENT_SKILL_HOME`。不要将凭据目录提交到版本库。

请为每个可信助手单独配对。助手可以读取你的 JAgent 对话和任务、列出模型、提交可能调用设备工具的目标。请勿分享密码、令牌或设备密钥。启动器使用的 `data/go-user.env` 应留在 Harness 主机上。

## 撤销授权

在 **Assistant access** 中点击助手名称旁的 **Revoke**，再点击 **Revoke access** 确认。尚未完成的配对会被取消，已完成配对的助手将无法发起新请求。已受理的工作仍可继续。如需重新连接，请再次配对。

授权没有固定有效期，退出登录后仍然有效。设置、修改或重置[账号密码](access.md)，或停用账号，都会撤销所有外部助手的授权。

## 验证连接与委托任务

先让助手执行一次只读检查。

> 使用 JAgent Skill 核对当前连接的账号并列出我的普通对话，显示标题和运行状态，不发送消息。

也可以在配对时使用的环境中，进入解压得到的 `jagent` 目录运行以下命令。

```sh
node scripts/jagent.mts whoami
node scripts/jagent.mts conversations
```

先核对 `whoami` 返回的账号。命令行只列出普通对话。若返回 `401`，表示令牌缺失、无效或已撤销，请核对服务器地址，必要时重新配对。已设置的 `JAGENT_USER_TOKEN` 优先于本地授权，配对前需取消设置。

接下来说明目标、执行设备和验收标准。需要在设备上操作时，请先[连接 Runner](../../QUICK_START.md#install-and-start)。

> 通过 JAgent 在我的 Desktop Runner 上用 Go 编写一个简单的待办事项命令行程序。测试重启后能否读到已保存的事项，跟踪任务并报告验证结果和依据。

JAgent 会处理任务委托。保留返回的 `sessionId` 和 `messageId`。一次决策显示 `DONE` 时，Project 或定时检查可能仍在运行。报告完成前请检查任务和对话历史。若不确定消息是否送达，先查询原消息 ID，重试时沿用该 ID。

更多命令、示例和历史记录分页方法见 [HTTP 与 SDK 参考](../../skills/jagent/references/api.md)。
