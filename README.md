# JAgentHarness

**English** | [简体中文](README.zh-CN.md) · [Quick start](QUICK_START.md) · [Documentation](docs/README.md)

JAgentHarness gives each user **mainbot**, a personal Agent that remembers previous work and can see a goal through across conversations. Tell it what you want in the web Console or through Feishu. When a task needs files or commands, mainbot creates or reuses a Project, reviews the result and reports back in your chat.

Build and start the native Go Harness with `make run` after exporting your model settings. To start the Harness, Console and Runner together, install Node.js 22.18+ and run `node scripts/start.mts local`. [Go host](server/README.md)

For the [desktop app](desktop/README.md), run `node scripts/start.mts desktop` to launch the Harness alongside the shared Console and its embedded Coding Runner. Use `desktop-only` if the Harness is already running.

## Architecture

![The Harness runs mainbot and its Project sessions. mainbot plans and reviews work. A Runner connects from the target machine to execute the Project’s local tool calls.](assets/architecture.svg)

| Part | What it does |
| --- | --- |
| **mainbot** | Tracks steps and dependencies, delegates work, and uses Project results to decide what to do next. It can look up relevant notes from the account wiki. |
| **Project** | Gives the work a workspace, tools and sessions. mainbot can use separate sessions to investigate, implement and verify. Open **mainbot → Projects** to inspect the commands and results yourself. You can also create a Project and work in it directly. |
| **Runner** | Brings tools to the machine that owns the files or device. The Coding Runner reads files, edits code and runs shell commands there. It connects outbound to the Harness, which handles model calls and stores conversations and virtual files. |

Project results and scheduled checks bring mainbot back to a task while the Harness and Runner are running. It can also delegate across machines. For example, mainbot on a Linux Runner can ask an Agent bound to a Mac Runner to run an Xcode build, then use the build output to continue the original task. Each Agent works through its own Projects.

## Try mainbot

1. In the source checkout, copy `.env.example` to `.env.local` and enter your model connection. [Prerequisites and model settings](QUICK_START.md#install-and-start)
2. Run `node scripts/start.mts local`. In the Console, choose **Sign in with pairing**. Run `./server/bin/jagent-server users approve CODE` with the displayed code in a second terminal. Confirm the account, optionally set a password, then open **Agents → mainbot → Chat**.
3. Send a request you can verify:

   > Make a release checklist in a new workspace. Write two items to CHECKLIST.md, “Run tests” and “Write release notes”. Mark “Run tests” complete, read the file back, and tell me its path and what is still open.

Look for the path and the remaining item in **Chat**. Open **Projects** within mainbot to see the file operations. Then ask in the same chat, “Mark the release notes complete and check the file again.” mainbot can return to that workspace. For a multi-step example, see the [personal Agent guide](docs/guides/agents.md).

On a headless Linux host, use the per-user CLI from a service account. SQLite works out of the box. The same server package can connect to PostgreSQL. [Linux installation](QUICK_START.md#linux-servers-and-existing-services) · [Database settings](QUICK_START.md#choose-a-database)

## Memory and recurring work

- **Save a project fact.** Ask mainbot to remember the release checklist’s location. In **Agents → Knowledge → Wiki**, open the Markdown file, give it a path such as `projects/atlas/release.md` and add a keyword. Saves by you, Agents and background reviewers are searchable immediately. BM25 selects relevant passages for Agent and Project chats. [Wiki search and review](docs/guides/knowledge.md)
- **Inspect shared guidance.** At 03:00 server time by default, mainbot starts a separate Dream session. It reviews new files first, checks related entries and consolidates or corrects them. Expand **Injected memory** in the wiki to see up to 1,200 characters of principles for every session. [Retrieval and dreaming](docs/guides/knowledge.md#retrieval-and-dreaming)
- **Schedule a check.** Ask an Agent to check the release checklist each weekday, or create a schedule in **Agents → Schedules** with `30 9 * * MON-FRI` for 09:30 server time. You can edit or pause any schedule, including Dream. [Scheduled tasks](docs/guides/knowledge.md#scheduled-tasks)

## Other ways to use mainbot

- **Ask about your installation.** The Coding Runner automatically downloads the running Harness’s source. mainbot can inspect the server and Console code through a local Project, including on an offline network. It can also manage supported settings, such as adding a model or installing a Skill. [Configuration](docs/guides/configuration.md#ask-mainbot-to-configure-jagentharness)
- **Choose tools per task.** Set each Agent’s catalog under **Configuration → Skills & MCP**. The Agent selects relevant Skills and MCP tools when sending work to a Project. Everyday coding starts without browser Skills. [Setup and example](docs/guides/skills-and-mcp.md)
- **Work on another computer.** Run `jagent runner --server <url>`, enter its code under **System Settings → My Devices** and confirm the account in the terminal. The CLI and app use the same Desktop Runner. [Device pairing](docs/guides/access.md)
- **Choose another interface.** Connect Feishu for messages and progress updates, or let another assistant use the Agent API. [Feishu](docs/guides/feishu.md) · [External Agent access](docs/guides/external-agents.md)

<details>
<summary>Direct Project chat and the Runner protocol</summary>

```mermaid
sequenceDiagram
    participant UI as Frontend Console
    participant S as Server Harness
    participant R as Client Runner / SDK

    R->>S: Register local tools and start long polling
    UI->>S: POST /api/v1/chat with the session and message
    S-->>UI: Keep SSE open for progress
    S-->>R: Return the conversation task in the poll response

    R->>S: POST /api/v1/device/chat with the claimed job
    Note over S: Call the model and execute server tools
    S-->>R: Return client tool calls and end this request

    Note over R: Execute tools locally
    R->>S: POST /api/v1/device/chat with role=tool results
    Note over S: Append history and continue the agent loop
    S-->>R: Return more tool calls or the final answer

    R->>S: Report task completion
    S-->>UI: Send the final result and close SSE
```

</details>

[Go Harness](server/README.md) · [Node.js Runner](sdk/node/README.md) · [HTTP protocol](protocol/README.md) · [Contributing](CONTRIBUTING.md) · [MIT License](LICENSE)
