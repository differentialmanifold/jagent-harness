# Documentation

[Project overview](../README.md) · [Quick start](../QUICK_START.md) · [简体中文](README.zh-CN.md)

## Start here

- **New installation** — [Start the Harness and send your first request](../QUICK_START.md#install-and-start).
- **Existing installation** — [Create an account or sign in](guides/access.md) and open **Chat**. You can chat before connecting a device.
- **On iPhone** — [Build the iOS app and connect to your Harness](../mobile/README.md) · [中文](../mobile/README.zh-CN.md).
- **Local files or commands** — Sign in to [Desktop](../desktop/README.md) or [pair a computer](guides/access.md#remote-harness-and-frontend-local-runner). The [architecture diagram](../README.md#architecture) shows how clients and devices share an account.

## Use JAgentHarness

| I want to… | Read | Where in the Console |
| --- | --- | --- |
| Delegate work and follow a plan through verification | [Personal Agents](guides/agents.md) · [中文](guides/agents.zh-CN.md) | Chat, Tasks, Projects |
| Exchange messages with another account’s JAgent | [Contact permissions](guides/agents.md#contacts) | Contacts |
| Chat about code or files on a terminal | [Projects and conversations](guides/projects.md) | Projects → Chat |
| Search the web with a browser and verify original sources | [Browser research](guides/browser-research.md) · [中文](guides/browser-research.zh-CN.md) | Settings → Skills & MCP |
| Operate an app on a device’s desktop | [Computer Use](guides/skills-and-mcp.md#computer-use) · [中文](guides/skills-and-mcp.zh-CN.md#操作桌面应用) | Chat, Settings → Skills & MCP |
| Browse shared Markdown files, search by keyword or inspect injected memory | [Account wiki and Dream](guides/knowledge.md#retrieval-and-dreaming) | Knowledge → Wiki |
| Investigate JAgent issues and verify fixes | [Evolution](guides/evolution.md) | Evolution (`local` only) |
| Inspect reviews or undo a change | [Learning history](guides/knowledge.md#review-and-correct-knowledge) | Knowledge → Learning history |
| Schedule recurring work or change when Dream runs | [Cron schedules](guides/knowledge.md#scheduled-tasks) | Tasks → Schedules |
| Choose a model, edit instructions or enable tools | [Configuration](guides/configuration.md) | Settings or the relevant Configuration tab |
| Ask JAgent to configure models or manage Console resources | [JAgent management](guides/configuration.md#ask-jagent-to-configure-jagentharness) | Chat |
| Manage Skill files and MCP servers | [Skills and MCP](guides/skills-and-mcp.md) · [中文](guides/skills-and-mcp.zh-CN.md) | Settings → Skills & MCP |
| Talk to an Agent from Feishu | [Feishu connection](guides/feishu.md) | Settings → Channels |
| Connect Codex or another assistant | [External Agent access](guides/external-agents.md) · [中文](guides/external-agents.zh-CN.md) | Settings → Advanced → External agents |

## Deploy or extend

| Goal | Reference |
| --- | --- |
| Sign in, manage accounts and pair devices | [Personal access](guides/access.md) |
| Start individual services or build an offline CLI package | [Launchers](../scripts/README.md) |
| Change addresses, tokens or local startup defaults | [Quick start configuration](../QUICK_START.md#configuration-reference) |
| Run tools on another machine or recover results | [Desktop Runner](../sdk/node/README.md) · [中文](../sdk/node/README.zh-CN.md) |
| Deploy the Go Harness and choose storage | [Go server host](../server/README.md) |
| Start or package the desktop app | [Desktop](../desktop/README.md) |
| Build a custom Runner or embed one in your application | [Node.js SDK](../sdk/node/README.md) |
| Host the web UI or build another frontend | [Console deployment](../console/README.md) |
| Implement a client or Runner in another language | [HTTP/JSON protocol](../protocol/README.md), [OpenAPI](../protocol/openapi.json), [JSON Schema](../protocol/schema.json) |
| Call Personal Agents from code | [External Agent HTTP/SDK reference](../skills/jagent/references/api.md) |

## Contribute

[Development and documentation conventions](../CONTRIBUTING.md) explain where new functionality and its docs belong. [Check release impact](releasing.md#check-release-impact) for the Harness, Console, Desktop, npm Runner and TestFlight.
