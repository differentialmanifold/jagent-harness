# Give a Project the Skills and MCP tools a task needs

**English** | [简体中文](skills-and-mcp.zh-CN.md)

[Documentation](../README.md) · [Configuration and Skills](configuration.md)

An Agent can send a test failure to a Project with just its Runner tools. If the next request needs live web sources, it can grant `browser-research` to that chat. This also makes `playwright-cli` available. Other chats in the same Project keep their own selections.

## Configure an Agent

Open **Agents → select an Agent → Configuration → Skills & MCP**.

- **Availability** shows system, shared and private resources. Switch one off to hide it from this Agent and prevent new grants or calls through existing grants. A Skill with a missing, disabled or cyclic dependency is unavailable too. The two browser Skills start enabled here and require a Project with **bash**. mainbot’s management handbooks stay with mainbot.
- **Skill files** lets you create or edit a private `skills/<name>/SKILL.md`. You can also ask the Agent to save a verified method using `skills save`. Use **System Settings → Agent defaults** to share a Skill bundle or server across Agents.
- **MCP servers** lets you configure a private server, add a short `description`, test connectivity and restrict the tools it provides. An Agent can register a new endpoint on request with `mcp add`. Manage credentials and changes to existing servers in the Console. Never paste credentials into chat.

The Agent plans from names, descriptions, dependencies and any cached tool metadata. Planning does not contact MCP servers or load Skill bodies. The Agent can inspect a file for maintenance with `skills read`. Only a Project can activate its linked tools.

## Select resources on dispatch

The Agent includes optional fields in its `projects` tool call. For example, it might send this request after opening a Project session.

```json
{
  "action": "send",
  "sessionId": "<project-session-id>",
  "text": "Look up the delivery status of order 123.",
  "skills": ["order-status"]
}
```

| Field | What the Project receives |
| --- | --- |
| `skills` | Named Skills, any required Skills and their supporting files. Linked tools wait for their own Skill to load. |
| `mcpTools` | Specific eager tools such as `["inventory/get_stock"]`. |
| `mcpServers` | All permitted tools from each named eager server. Prefer individual tools where possible. |

Each send replaces that chat’s selection. Repeat needed names on follow-ups. Omitting all three fields clears the Agent’s grants. Changing the selection resets prior Skill activations. Configuration changes apply to future requests and calls. They cannot erase earlier conversation history or stop an operation already running.

Explicit Project settings take precedence. Projects created directly by a user also inherit **Project defaults**. Agent-owned Projects use the Agent’s selections and local Project settings. Shared Project instructions still apply to both.

## Link a Skill to MCP

In **MCP servers**, configure a server with **Load with skill**. Replace the example URL and set `MERCHANT_MCP_TOKEN` in the Harness environment, or omit `headers` for a service without authentication.

```json
{
  "mcpServers": {
    "merchant": {
      "description": "Look up order and delivery status.",
      "transport": "streamable-http",
      "url": "https://merchant.example.com/mcp",
      "exposure": "on_skill",
      "enabledTools": ["get_order"],
      "headers": { "Authorization": "Bearer ${MERCHANT_MCP_TOKEN}" }
    }
  }
}
```

Create `skills/order-status/SKILL.md` in **Skill files**.

```markdown
---
name: order-status
description: Check the delivery status of a customer order.
tool_dependencies:
  - server: merchant
    tools: [get_order]
---

Use the supplied order ID to look up the order. Report the carrier and latest delivery event.
```

When the Project reads this manifest with `skill`, the Harness checks **every** declared tool. If all succeed, the next model request includes `merchant__get_order`. Reading a reference file does not activate tools. Use exact remote tool names. To include another Skill, add a top-level field such as `skill_dependencies: [order-lookup]`.

- **A Skill is missing.** Check Availability, the Project’s enabled tools and the dependency names. An invalid send is rejected before work is queued.
- **A tool appears too early.** An `eager` server (the default) allows direct grants. Choose `on_skill` to require a Skill. Omit `enabledTools` to allow all tools, set it to `[]` to allow none, or set `enabled: false` to disable the server.
- **A tool is missing.** Check the URL, authentication and allowlist. Fix any failing dependency, then have the Project read the manifest again. Changing the manifest invalidates its activation. Inspect **Project → Configuration → Runtime Context** for the current chat’s tools. The MCP configuration page lists the server’s inventory.
