# Personal Agents

**English** | [简体中文](agents.zh-CN.md)

[Documentation](../README.md) · [Projects](projects.md)

Each account starts in **Chat** with JAgent, its primary Agent. Give it a goal. JAgent can create or reuse other Agents for lasting roles and report back in the same chat. You can follow the work in **Tasks** and **Projects** without managing the team.

Chat replies render inline formulas such as `$x^2$` or `\(x^2\)`. For a displayed equation, put `$$\frac{1}{2}$$` or `\[\frac{1}{2}\]` on its own line. Use code spans or fenced code blocks to show the source.

Choose **Settings → Appearance** on web or desktop, or **Chats → Appearance** on iOS. **System** follows your device. **Light** and **Dark** override it for this client. The choice stays on this device.

![JAgent sends work to a Project. Its Runner executes tools on the selected device and returns the results.](../../assets/architecture.svg)

## 1. Start and meet JAgent

[Sign in](access.md) and open **Chat**. You can chat right away. For this walkthrough, [start a device](../../QUICK_START.md#install-and-start) with Go on its PATH and check **Settings → My Devices** for **Online**.

Your first device becomes JAgent’s default. You can ask JAgent to open a new Project on a different online device or delegate to another Agent. The original conversation receives the result.

## 2. Send one message

Try this request in **Chat**.

> Build a tiny Go TODO program that can add a task, list tasks, and mark a task complete. Keep tasks in memory and use only the standard library. Run a small test covering those three operations, fix any failures, and tell me where the files are and whether the test passed.

The Agent chooses how to solve the request. Open its **Projects** tab to see the project and tool execution. Return to the Agent's **Chat** for the result. A “started” update is followed by the result once the project finishes.

By default, the Desktop Runner gives each new Project its own directory.

```text
~/.jagent/workspaces/
├── user/project_…/                 Your projects
└── agents/agent_…/project_…/        Each Agent's projects
```

Directories are created on first execution. Explicitly selected project directories still work. Project ownership separates lists and defaults, not OS permissions.

## 3. Try a follow-up

Send in the same chat:

> Add the ability to delete a task. Update and run the test.

The Agent can reuse its project and check the updated result. You can also open the project chat to inspect the files, commands, and output yourself.

## 4. Follow a goal through planning, work and verification

Send:

> Extend this TODO program with saving and loading a file, plus keyword search. Keep it dependency-free. Existing behavior must keep working. Invalid files must produce a clear error without destroying the current tasks. Deliver the code and reproducible tests, and resolve any failures you find.

The Agent should inspect the existing project before deciding how to change it. Watch these places:

1. **Tasks:** browse the goal and its steps in the left list. Search or filter by status, then select a task to see its plan, current progress, dependencies and acceptance criteria in **Overview**.
2. **Projects:** sessions investigating, implementing and checking the actual program. Independent read-only investigations may run together; writes to the same directory run in sequence.
3. **Task details:** **Evidence** shows verification notes and links to project conversations. **Executions** keeps the requirements and report for each attempt. If a check fails, the Agent adjusts its approach and tries again.
4. **Chat:** meaningful progress and the verified result. Project results wake the Agent automatically; you do not need to send “continue”.

Tasks are maintained by the Agent; there is no manual task editor. To change the plan, say so in **Chat**. The model chooses how many sessions and tasks it needs. A task need not fail to demonstrate the workflow; if it does, inspect how the plan and evidence change. Execution completing is separate from the Agent accepting the task as done.

Keep the server, Runner and Agent active. You can close the browser. If a server stops, another running replica or a replacement checks interrupted decisions automatically. When the Harness marks delegated work as interrupted, it releases the task reservation and reports the interruption to the requesting Agent. The Agent inspects existing work before deciding what to repeat. If a tool result is missing, the next model request marks its outcome as unknown. The Agent may need your help to verify the effect before trying again.

To also try a scheduled follow-up, send “In two minutes, check this project's saved-file tests again and tell me only if there is a problem.” Select the task and look for **Next check** in **Overview**. Checks fire once and stay quiet when there is nothing to report. Long-running external jobs need their own job identifiers and logs; a scheduled check does not keep a shell command alive.

For recurring work, ask “Every weekday at 09:30 server time, check this project’s saved-file tests and report failures.” Open **Tasks → Schedules** and verify the instructions and `30 9 * * MON-FRI`. Each occurrence starts a new conversation, so include the Project name or directory in the instructions. [Schedule behavior](knowledge.md#scheduled-tasks)

## Switch projects or execution environments

In the same chat, ask “Explain the project at `/absolute/path/to/another-repository`.” The Agent can open a separate project for that directory. Later, ask to continue the TODO program: its original project and tasks remain available. A new session within the same repository does not require another project.

For work on another machine, start a Runner there with a useful description, for example `--name mac-dev --description "Mac development machine with Xcode; verify signing configuration before building"`. In the Agent chat, ask:

> Find an Agent on the Mac Runner, or create one if needed. Ask it to check whether this repository can build for iOS. Give it the repository URL and branch, then review its build evidence and report the result.

Use a real repository URL and branch. The Agent discovers Runner capabilities, reuses or creates a colleague and sends the goal asynchronously. The colleague has its own conversations, tasks and projects; its replies wake the originating Agent. To inspect a colleague, open **Settings → Advanced → Agents** and select **Open**. The banner identifies the active Agent. Choose **Back to JAgent** to return. A tracked delegation stays waiting until its result is reviewed; an acknowledgement alone is not completion. The account wiki is shared. Conversations, tasks, private Skills and unrelated history are not. Files and paths are not copied between machines automatically.

## Interactive charts

Try asking in **Chat**.

> Plot a normal distribution with sliders for the mean and standard deviation. Show both values on the chart.

The built-in `visualization` Skill lets JAgent include an interactive chart in a reply. Once the reply finishes, move a slider to redraw locally. A self-contained chart needs no Runner or further model calls. Reopening the conversation starts from the values in the reply.

Choose **Full screen** in the Console or **Expand** for a tall chart on iOS. **Export PNG** saves the first visible SVG or canvas with the current values. On iOS it opens the share sheet. Controls and text outside the graphic stay in chat.

Charts run generated code in a sandbox. Keep passwords and other secrets out of chart controls. To see the code, choose **View source** in the Console.

## Attach files and images

In JAgent or a Project chat, choose **Attach files**, drop files into the composer or paste them. On [iOS](../../mobile/README.md), tap **+ → Choose Files**. Mix up to four nonempty attachments per message, up to 10 MiB each and 20 MiB total. You can send them without a caption.

JPEG, PNG, GIF and WebP images keep their previews. Other files show a name and size. Remove an item before sending with **×** or select a sent file to download it.

Try attaching a log and a screenshot and asking “Which log entry explains this error?” JAgent sees file details first and can search or read text in sections. PDFs, archives and other binary formats need a connected Runner with suitable tools. The Harness keeps uploads with the chat. A Runner receives selected files temporarily when needed. Ask JAgent to save a copy if you want one in the workspace.

### Try it: return and describe a screenshot

Choose a model that supports vision. In **Settings → Models**, check that **Image input** is on. New models have it on by default. If a provider rejects an image request with HTTP 400 or 422, Chat shows the failed turn followed by an [automatic text-only retry](configuration.md#models-and-execution-environments). You can still view the original image. Later messages keep its reference without resending it.

Save a screenshot in a directory on your Desktop Runner. In JAgent's web chat, send:

> Open the project in `<directory>`. Use the actual pixels of `screen.png` to describe its layout and colors. Return the original screenshot here with the description.

You should see a clickable image and a description in the same reply. Refresh the page to reopen the image from chat history. If an earlier Project report contained only a description, ask JAgent to attach the stored screenshot to this chat; the Runner need not be online again. JAgent can inspect an attached image directly, use the source Project, open a fresh Project session for an independent reading, or delegate to a colleague. The reader receives the image itself; it does not need the originating machine or OCR. Explicit model requests are honored. If there is no enabled vision model, JAgent can still deliver the image but should report that it could not inspect it. See [model selection](configuration.md#models-and-execution-environments).

## Ask JAgent about JAgentHarness

> Explain how this version loads a Skill and why it might not appear in a Project. Check the source and show the relevant code locations.

JAgent loads `jagent-help`, reads its registered source location/version and opens an ordinary source Project on its Desktop Runner. Further questions reuse that Project with independent sessions when needed. The source comes from the running Go executable and includes the Web Console source at that revision. For a separately deployed UI, compare its `/version.json` with the snapshot. JAgent checks evidence before claiming a match or a repair; editing source does not deploy it.

Other Agents can ask JAgent for help through the `agents` tool.

## Ask JAgent to prepare an SSH machine

In JAgent’s chat, ask:

> Prepare `deploy@build.example.com` as a Linux execution environment connected to this Harness. Reuse a suitable device or deploy a Runner and keep it running. Create a Build Agent on it and report the device and Agent IDs. SSH access is already configured on your current Runner. The Harness address reachable from the target is `https://harness.example.com`.

Use your own SSH destination and the Harness URL reachable from that destination. Configure SSH credentials on the controlling machine. Keep passwords, keys and tokens out of chat.

1. JAgent reads the built-in `runner-setup` Skill and looks for an existing device and Agent.
2. If needed, a Project on the current device uses SSH to install the [Desktop Runner](../../sdk/node/README.md) on the target and configure startup and logs.
3. For a new device, [approve its pairing code](access.md#remote-harness-and-frontend-local-runner) and confirm the account in the target terminal.
4. JAgent verifies that the device is online and creates or reuses the Build Agent in the same Harness. Check the reported device ID in **Settings → My Devices → Details**.

For a one-time environment, ask it to stop the dedicated Runner after the whole task is verified and keep the Agent and project files for reuse. `runner-setup` records restart/stop instructions and any tunnel ownership in the controlling Project. Existing shared Runners keep their lifecycle. Restarting requires SSH from a still-running terminal or local startup; a stopped Runner cannot wake itself through chat.

| Need or observation | JAgent's action |
| --- | --- |
| Another role with private Skills on the same machine | `agents create` without `deviceId` shares its current Runner |
| Another repository or task | Open a Project or conversation; no extra Runner is needed |
| Another machine, tool set or independently managed process | Use a Project to prepare that environment, verify its registered Runner, then pass its ID to `agents create` |
| Runner state directory is locked | Reuse the running process; an intentionally separate Runner needs a distinct persistent `--home` |
| Project ownership, concurrent writes or directory permissions conflict | Use the authorized project, wait, use a separate checkout, or fix access; creating identities does not resolve these conflicts |

Automatically allocated project directories are separated by Agent and Project IDs. A new Runner's `--home` separates its identity and execution records; it does not isolate shared files or change OS permissions. Agent creation itself does not require a directory or start a process.

Replies from other Agents and background project events appear as expandable process messages in Chat, with their source shown. Your Agent’s own summary remains the main reply.

## Contacts

To exchange messages with another account on this Harness, open **Contacts** and share your account IDs with each other. Each person enters the other account’s ID, chooses a private label and selects **Add contact**. Select **Refresh** to check the connection.

In **Chat**, ask JAgent to “Send Sam the message ‘The build is ready’.” Sam can ask their JAgent to read the latest messages and reply. **Contacts → Messages** shows the last 20 messages. Each message can contain up to 2,000 characters of text. Receiving one starts no work and grants no access to the other account’s projects, files, or devices.

**Remove** blocks messaging and hides the thread for both accounts. Stored messages become visible again if both accounts reconnect.

## Manage the Agent

In **Settings → Advanced → Agents**, choose **Open** beside JAgent or another Agent to view its profile.

The switches under **Built-in Agents** are on by default. **Review** checks completed work for reusable lessons. **Dream** uses the same switch as its built-in schedule. **Context recovery** controls new repair chats when compaction cannot fit a request. The server can disable Review and Dream together. Only `local` sees [Evolution](evolution.md), which starts in passive mode.

Use **Settings → Personalization** to edit the current Agent or choose **Pause Agent**. To resume, choose **Resume Agent** in the banner. Renaming JAgent keeps its primary role. You can also ask it to change its own instructions, pause a colleague, or retire one. Retirement pauses the Agent and removes it from discovery. Its history remains available in **Settings → Advanced → Agents**. Open it and choose **Restore Agent** to resume.

Open **Settings → Advanced → Internal chats** to read a transcript alongside the conversation list. Chats are grouped by Agent and then by purpose (learning review, Dream or context recovery). Reviews appear under the Agent whose work was reviewed. Internal chats are read-only. Switch back to **Chat** to continue your conversation.

- Use **…** beside a chat to rename or delete it. Deletion is blocked during an active Agent turn. It removes queued messages and detaches follow-ups; projects, memory and Skills remain. A later Feishu message creates a new chat.
- Open **Settings → Runtime Context** to inspect the current model, available tools and discoverable Skills. Listed Skills have not necessarily been read by the model.
- Open **Settings → Skills & MCP → Skill files** to browse built-in and custom Skills. Only JAgent has the built-in `jagent-help` and `runner-setup` Skills. Browsing a file does not load it into a conversation.
- **Settings → Tools** selects this Agent's own server-side operations. Check **Settings → Personalization → Assigned device** for its execution environment. Select local tools in the Project’s **Configuration → Tools**.
- **Settings → Runtime Context → Runtime Preview** shows the system prompt produced from current settings. It is not a saved historical model request. Current memory and task progress are visible in **Knowledge** and **Tasks**; see [Configuration](configuration.md).

Pausing an Agent prevents new decisions and stops its active conversation turns. Already submitted project jobs and external processes need to be inspected or stopped through their Projects. Each conversation processes its messages in queue order. Other conversations of the same Agent can run concurrently, including while a conversation waits for context recovery. For writes in the same workspace, Agent-dispatched work runs in sequence; this does not lock commands started manually outside that dispatch.

Each Agent has configurable work tools. Their schemas describe the available operations.

| Tool | Purpose |
| --- | --- |
| `projects` | Find or open the correct project, then inspect, send, steer and stop work |
| `agents` | Discover colleagues and Runners, delegate and inspect replies. JAgent can also create Agents |
| `tasks` | Track plans, dependencies, acceptance evidence and one-shot checks |
| `schedules` | List, create, edit and pause recurring jobs. Custom jobs can also be deleted |
| `memory` | Search and edit the account wiki, including Markdown paths and keywords |
| `skills` | Discover and maintain private reusable methods |
| `mcp` | List available MCP services and register a new private endpoint on request |
| `history` | Find evidence in older conversations and project work |

JAgent also has `harness` for user-requested Console management: models, Agent settings, project sessions, Runner tool selection and virtual knowledge files. It discovers detailed operation schemas only when needed. For example, ask it to add an image-capable model using an existing connection while keeping the default unchanged. See [Manage configuration through JAgent](configuration.md#ask-jagent-to-configure-jagentharness) for supported operations and credential handling. A visual task does not change the user’s default model.

Core planning rules are always present; no Skill must be read to enable these tools. The Agent uses Project sessions to investigate files, execute changes and verify results. Its Runner selection does not give the Agent chat direct shell access.

## Explore when ready

- **Memory:** say “Remember that I prefer small examples without dependencies.” Check **Knowledge → Wiki**; every Agent in the account can use it in later chats.
- **Skills:** after a successful task, say “Save the verified way you built and tested this example as a reusable Skill.” Inspect **Settings → Skills & MCP → Skill files**.
- **Feishu:** connect later from the Agent's **Settings → Channels** using the [connection guide](feishu.md).

See [Memory and learning](knowledge.md) for reviews and undo, or [External Agent access](external-agents.md) to submit goals from another assistant.

If work does not start, check that the model supports tool calls and the selected Runner is online. If a command fails, open the project chat for its error and ask the Agent to resolve it.

## Tool output and conversation recovery

If a model response hits its output limit or a tool’s arguments are malformed, Chat shows up to two automatic retries. The Agent keeps earlier results and no tools from the rejected batch run. See [conversation recovery](projects.md#conversation-recovery).

Large tool results stay on the device that produced them. Reconnect it to read a snapshot. Results from Harness tools stay in the database. If a request still exceeds the model’s context window after compaction, JAgent can shorten repetitive results in a recovery chat and resume the original conversation. Other chats can continue. See [large tool results and recovery](projects.md#large-tool-results).
