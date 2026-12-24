# JAgentHarness

**English** | [简体中文](README.zh-CN.md) · [Quick start](QUICK_START.md) · [Documentation](docs/README.md)

Give **JAgent** a goal in the web Console, JAgent Desktop or [Feishu](docs/guides/feishu.md). This personal Agent can remember earlier work, open a Project on the computer with your files, check the result and report back in the same chat.

## Try it locally

1. From a source checkout, [install the prerequisites and configure your model](QUICK_START.md#install-and-start).
2. Run `node scripts/start.mts local` for the web Console or `node scripts/start.mts desktop` for [Desktop](desktop/README.md).
3. Choose **Create account**. Desktop automatically connects this computer. For the web launcher’s built-in device, [sign in as `local`](QUICK_START.md#developer-sign-in). Other web accounts can [pair their own computer](docs/guides/access.md#remote-harness-and-frontend-local-runner).
4. Open **Chat** and try this request.

   > In a new workspace, write “Run tests” and “Write release notes” to CHECKLIST.md. Mark the first item complete, read the file back and tell me its path and what remains.

Check the file operations in **Projects**. Then ask in the same chat, “Mark the release notes complete and check the file again.”

[Connect to an existing Harness](QUICK_START.md#use-a-remote-harness) · [Run the Go server](server/README.md) · [Pair another computer](docs/guides/access.md#remote-harness-and-frontend-local-runner)

## Architecture

**Sign in to chat. Devices run local tools.** A client identifies your account. A Runner provides tools. Each persistent instance of a Runner registered to your account is a **device**.

```mermaid
flowchart TB
    subgraph Clients
        Desktop["Desktop app"]
        Web["Web Console"]
        IOS["iOS app · planned"]
    end
    subgraph Harness
        User["User account"]
        Bot["JAgent"]
        Registry["Device registry"]
        User --> Bot
        Bot -->|Delegates work| Team["Other Agents"]
        Bot --> Internal["Recovery · Review · Dream"]
        Bot <-->|Mutual contacts| Peer["Another account's JAgent"]
        User --> Registry
    end
    subgraph Devices
        Mac["MacBook<br/>Desktop Runner"]
        Linux["Linux server<br/>Desktop Runner"]
        Robot["Home robot<br/>Robot Runner<br/>(planned)"]
        Phone["iPhone<br/>Mobile Runner<br/>(planned)"]
    end
    Desktop --> User
    Web --> User
    IOS -.-> User
    Registry --- Mac
    Registry --- Linux
    Registry -.- Robot
    Registry -.- Phone
    Desktop -. embeds .-> Mac
    IOS -. embeds .-> Phone
```

**One personal point of contact.** Chat opens with JAgent. It can create and reuse other Agents in your account, adjust its own settings and review results. [Contacts](docs/guides/agents.md#contacts) lets two accounts exchange text by mutual consent.

**Desktop has two roles.** It opens the Console and starts its embedded Desktop Runner when you sign in. A web sign-in opens the Console without enrolling the computer. The Linux CLI runs the same Runner without a graphical interface. Mobile and robot Runners are planned.

**Where does a command run?** You can ask JAgent from your MacBook to test a repository on Linux. The Harness runs JAgent and manages conversations. JAgent opens a Project on the Linux device. Its Runner connects to the Harness, executes the selected tools there and returns the results. You can follow the results on your MacBook.

For multiple Harness replicas behind a load balancer, see [Horizontal scaling](server/README.md#horizontal-scaling).

## Explore

| Goal | Start here |
| --- | --- |
| Follow a task across conversations | [Agents, Tasks and Projects](docs/guides/agents.md) |
| Work directly in a repository | [Project workspaces and tools](docs/guides/projects.md) |
| Remember a preference or schedule a check | [Wiki, Dream and schedules](docs/guides/knowledge.md) |
| Give JAgent a reusable script or service | [Skills and MCP](docs/guides/skills-and-mcp.md) |
| Ask JAgent to explain or configure this installation | [Configuration](docs/guides/configuration.md#ask-jagent-to-configure-jagentharness) |
| Delegate from another assistant | [External Agent access](docs/guides/external-agents.md) |

<details>
<summary>Direct Project chat and the Runner protocol</summary>

```mermaid
sequenceDiagram
    participant UI as Frontend Console
    participant S as Server Harness
    participant R as Desktop Runner

    R->>S: Register local tools and start long polling
    UI->>S: GET /api/v1/sessions/{id}/events
    S-->>UI: Send history and keep the session stream open
    UI->>S: POST /api/v1/chat with Prefer: respond-async
    S-->>UI: Return a run receipt (HTTP 202)
    S-->>R: Return the conversation task in the poll response

    R->>S: POST /api/v1/device/chat with the claimed job
    Note over S: Call the model and execute server tools
    S-->>R: Return client tool calls and end this request

    Note over R: Execute tools locally
    R->>S: POST /api/v1/device/chat with role=tool results
    Note over S: Append history and continue the agent loop
    S-->>R: Return more tool calls or the final answer

    R->>S: Report task completion
    S-->>UI: Send the terminal event on the session stream
```

</details>

[Go Harness](server/README.md) · [Node.js Runner](sdk/node/README.md) · [HTTP protocol](protocol/README.md) · [Contributing](CONTRIBUTING.md) · [MIT License](LICENSE)
