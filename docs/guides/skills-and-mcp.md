# Give a Project the Skills and MCP tools a task needs

**English** | [简体中文](skills-and-mcp.zh-CN.md)

[Documentation](../README.md) · [Configuration and Skills](configuration.md)

An Agent can send a test failure to a Project with just its Runner tools. If the next request needs live web sources, it can grant `browser-research` to that chat. This also makes `playwright-cli` available. Other chats in the same Project keep their own selections.

## Configure an Agent

Open **Settings → Skills & MCP**.

- **Availability** shows built-in resources and those configured for this Agent. Switch one off to hide it from this Agent and prevent new grants or calls through existing grants. A Skill with a missing, disabled or cyclic dependency is unavailable too. The two browser Skills start enabled here and require a Project with **bash**. JAgent’s management handbooks stay with JAgent.
- JAgent can use the built-in [Visualization Skill](agents.md#interactive-charts) directly. A Project can also use it without **bash**. A Skill that declares `requires_bash: true` in its front matter, or depends on one that does, needs **bash** enabled in the Project.
- **Skill files** opens the file tree. Create `skills/<name>/SKILL.md` and its supporting files, import a ZIP or export the Agent’s own files. Built-in files are read-only. You can also ask the Agent to save a verified method using `skills save`.
- **MCP servers** lets you configure a private server, add a short `description`, test connectivity and restrict the tools it provides. An Agent can register a new endpoint on request with `mcp add`. Manage credentials and changes to existing servers in the Console. Never paste credentials into chat.

To share custom Skills with scripts and references, ask JAgent to “Export only your Skills to `~/Documents/shared-methods.zip`.” See [Share memory and Skills](knowledge.md#share-memory-and-skills) for import instructions and limits.

The Agent plans from configured names, descriptions and dependencies. It can use `mcp list` to see any cached descriptions of allowed eager tools. These temporary details stay out of the system prompt. Neither planning nor listing contacts MCP servers or loads Skill bodies. The Agent can inspect a file for maintenance with `skills read`. Only a Project can activate its linked tools.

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

The Project keeps its own instructions, enabled tools and optional MCP servers. A Project server takes precedence over a selected server of the same name. The Agent selects Skills for each chat. Only instructions are shared through the Agent and Project defaults in Settings.

## Computer Use

Computer Use is a last resort. JAgent prioritizes direct tools, commands, scripts and APIs, and uses Playwright for browser interactions. It should operate the desktop only for steps those methods cannot complete. For example, downloading a report from a web page can stay in the browser even if a later step needs a desktop app.

To try a desktop task, open a blank text editor on the primary display and ask JAgent to use the document already on screen.

> On my laptop, type “Hello JAgent” into the blank document, check that it appears and leave it unsaved.

Check **Settings → Skills & MCP → Availability** for the built-in `computer-use` Skill. As with browser automation, JAgent decides when it is needed and selects it when sending work to a Project on the target device. The Project uses **bash** to call Cua and **read** to inspect screenshots. For visual tasks, enable both tools and choose a model that can [see images](configuration.md#models-and-execution-environments).

Use an unlocked x64 or ARM64 desktop running macOS, Windows or Linux with glibc. On Linux, prefer X11. Wayland support varies by desktop and app. On macOS, allow Screen Recording for captures and Accessibility for input.

On first use, the Skill script downloads the pinned [Cua Driver SDK](https://github.com/trycua/cua/blob/main/libs/cua-driver/typescript/README.md) and its dependencies from `registry.npmjs.org`, checks their integrity and extracts them with `tar`. The Runner provides Node. No separate npm, Python or Cua installation is needed. Later runs reuse the local cache in `~/.jagent-runner/environments/computer-use` (under `JAGENT_RUNNER_HOME` when set).

The Project reads the embedded SDK’s official instructions with `get_guide` and looks up native tools and arguments with `describe`. The Skill reuses one Cua session across Bash calls in the run. The Project calls `close` when finished. The helper also exits when the Runner removes the temporary Skill directory or after five idle minutes.

**JAgent does not ask for local approval before capture.** Close private windows first. Screenshots stay in the temporary Skill directory for this run. Tool text and images opened with **read** go to the Harness, may reach the model provider and can remain in chat history. Use **Stop** in Chat to interrupt.

## Run a bundled script

Use **Skill files → Import zip**. The ZIP can start with `skills/<name>/SKILL.md`, `<name>/SKILL.md` or a root-level `SKILL.md`. At the root the importer uses the YAML `name` or the archive name. Keep supporting files next to or below the manifest.

Keep `SKILL.md` short. Include the relative paths, required tools and an example command. For a bundle containing `skills/reports/scripts/run.py` and `skills/reports/data/template.txt`, enable Bash on the Project and put this command in the manifest.

```sh
python3 "$JAGENT_SKILLS_DIR/reports/scripts/run.py"
```

The Harness stores the original files. Before executing local tools, the Runner downloads the selected folders and their dependencies, verifies the archive and preserves the directory layout in a private temporary directory. Resolve data paths from the script’s own location and write results in the Project workspace. The Runner removes the directory when the run ends. Staging never runs a script or installs dependencies. The command needs an interpreter on that device.

- A Skill file can contain up to 32 MiB of UTF-8 text. A ZIP import can contain up to 2,048 entries and 32 MiB of expanded data. The server request limit also applies. Exclude binaries, virtual environments and dependency caches.
- A Project can request a document with `skill`. Text documentation up to 16 KiB and within the Project output budget is returned inline. Larger documents, files in `scripts/` and code files return an output reference. Use `tool_output` with a query or byte offset to read a specific section. The default page is at most 4 KiB. The file remains complete.
- To move an older shared or Project bundle, import the original ZIP into the Agent. Old scopes are no longer used for Skill or shared MCP configuration.

## Link a Skill to MCP

Use an [MCP 2026-07-28](https://modelcontextprotocol.io/specification/2026-07-28/changelog) Streamable HTTP endpoint. The Harness sends self-contained `tools/list` and `tools/call` requests. Servers that require an initialization handshake or a session ID are unsupported. Each Harness replica caches the tool list for one minute and refreshes it on the next use after expiry.

In **MCP servers**, configure a server with **Load with skill**. Replace the example URL. Only the built-in `local` account can use Harness environment variables such as `${MERCHANT_MCP_TOKEN}` in headers. For other accounts, enter the token directly in the Console. Omit `headers` for a service without authentication.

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
