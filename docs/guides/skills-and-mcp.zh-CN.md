# 按任务为 Project 选择 Skill 和 MCP 工具

[English](skills-and-mcp.md) | **简体中文**

[文档导航](../README.zh-CN.md) · [配置与 Skills](configuration.md)

修复测试时，Agent 可以只使用 Project 已有的 Runner 工具。下一次需要上网核实资料时，Agent 可以为这个会话选择 `browser-research`，系统会同时提供它依赖的 `playwright-cli`。同一 Project 的其他会话各自保留自己的选择。

## 配置 Agent

进入 **Agents → 选择 Agent → Configuration → Skills & MCP**。

- **Availability** 列出系统、共享和私有资源。关闭开关后，该 Agent 的目录会隐藏对应资源，后续派发和已有授权下的新调用都会受限。依赖缺失、被关闭或存在循环时，上层 Skill 也不可用。两个浏览器 Skill 默认可选，需要在 Project 中启用 **bash**。mainbot 的管理手册仅供其自身查阅。
- **Skill files** 可创建或编辑私有的 `skills/<name>/SKILL.md`。也可以让 Agent 通过 `skills save` 保存已验证的方法。在 **System Settings → Agent defaults** 中可为多个 Agent 共享 Skill 包和 MCP 服务。
- **MCP servers** 可添加私有服务、填写简短的 `description`、测试连接并限制可用工具。用户也可以要求 Agent 通过 `mcp add` 注册新地址。凭据和已有服务的变更请在控制台管理，避免把密钥发到聊天中。

Agent 根据名称、说明、依赖和已缓存的工具信息做选择。规划时无需连接 MCP 服务或加载 Skill 正文。Agent 可用 `skills read` 查阅和维护文件，只有 Project 能激活关联工具。

## 派发任务

Agent 打开 Project 会话后，可以在调用 `projects` 时按需填写资源字段。

```json
{
  "action": "send",
  "sessionId": "<project-session-id>",
  "text": "查询订单 123 的配送进度。",
  "skills": ["order-status"]
}
```

| 字段 | Project 获得的资源 |
| --- | --- |
| `skills` | 指定的 Skill、依赖的其他 Skill 和配套文件。关联工具在对应 Skill 加载后生效。 |
| `mcpTools` | 指定的 eager 工具，例如 `["inventory/get_stock"]`。 |
| `mcpServers` | 指定的 eager 服务下所有获准的工具。能单独选择时优先使用 `mcpTools`。 |

每次发送都会替换该会话的选择。后续任务仍需要的资源应再次列出，省略全部三个字段会清空 Agent 的授权。选择变化后需要重新加载 Skill。配置变更会影响后续请求和调用，无法抹除历史记录或中止已经开始的操作。

显式的 Project 配置优先。用户直接创建的 Project 还会继承 **Project defaults**。Agent 所属的 Project 使用本次派发选择和项目自身配置。共享的 Project 指令对两类项目都生效。

## 关联 Skill 和 MCP

在 **MCP servers** 中将服务设为 **Load with skill**。替换示例 URL，在 Harness 环境中配置 `MERCHANT_MCP_TOKEN`。无需认证时可以省略 `headers`。

```json
{
  "mcpServers": {
    "merchant": {
      "description": "查询订单及配送进度。",
      "transport": "streamable-http",
      "url": "https://merchant.example.com/mcp",
      "exposure": "on_skill",
      "enabledTools": ["get_order"],
      "headers": { "Authorization": "Bearer ${MERCHANT_MCP_TOKEN}" }
    }
  }
}
```

在 **Skill files** 创建 `skills/order-status/SKILL.md`。

```markdown
---
name: order-status
description: 查询客户订单的配送进度。
tool_dependencies:
  - server: merchant
    tools: [get_order]
---

用用户提供的订单号查询订单，说明承运商和最近的配送记录。
```

Project 使用 `skill` 读取主文件时，Harness 会核对所有声明的工具。全部通过后，下一次模型请求中会出现 `merchant__get_order`。只读参考文件不会激活工具。工具名必须与远端完全一致。依赖其他 Skill 时可在文件头添加顶层字段 `skill_dependencies: [order-lookup]`。

- **找不到 Skill**。检查 Availability、Project 启用的工具和依赖名称。选择无效时，任务不会进入队列。
- **工具提前出现**。默认的 `eager` 允许直接授权。如需限定由 Skill 激活，请使用 `on_skill`。省略 `enabledTools` 表示允许全部工具，设为 `[]` 表示全部禁用。设为 `enabled: false` 可禁用整个服务。
- **缺少工具**。检查 URL、凭据和允许列表。修复失败的依赖后，让 Project 重新读取主文件。修改主文件也会使原来的激活记录失效。在 **Project → Configuration → Runtime Context** 查看该会话实际可用的工具。MCP 配置页展示服务的工具清单。
