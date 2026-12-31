# Projects and conversations

[Documentation](../README.md) · [Quick start](../../QUICK_START.md)

Use **Projects** when you want to direct the work yourself. For planning and follow-up, [give the goal to JAgent](agents.md). Either way, the Project records the execution target and tools. Each chat keeps its own history.

## Create a project and run a task

1. Open **Projects → Add new project** in the [Console](../../QUICK_START.md).
2. For **Execution target**, choose the online device that holds your files. If the list is empty, [pair a device](access.md#remote-harness-and-frontend-local-runner). **Server tools only** works for tasks that need no local files or commands.
3. For a Desktop Runner, choose a workspace on that device or leave it empty to allocate a new directory. Give the Project a name and choose **Add project**.
4. With a device selected, ask “Create hello.txt with a greeting and read it back.” Check the file path and contents in **Chat**.

The dialog prefers this Desktop computer when online, then the online **JAgent default**, then the only online device. If several devices remain, choose one. If the lookup fails, select **Retry** or explicitly choose **Server tools only**.

**Tool access.** New device Projects enable all registered device tools by default. In **Configuration → Tools**, find the section named for your device. Changes apply to the next run. Tools run as the Runner’s OS user without an approval prompt for each action. The workspace sets the working directory and does not restrict filesystem access.

**Skills.** When an Agent sends work, it chooses the [Skills and MCP tools](skills-and-mcp.md#select-resources-on-dispatch) for that chat. You can inspect the current selection in **Configuration → Runtime Context**.

## Work with conversations

- Create separate conversations for separate lines of work. They share the project workspace and configuration, but not conversation history.
- Project chats open on recent activity. Scroll up or select **Load earlier messages** to read older work. Loading history keeps your draft and any running tools in place.
- On narrow screens, tap **Projects** with the project count beside **Add new project** to show the list. Selecting a chat closes the list. Use the conversation menu to rename or delete a chat.
- Switch between conversations to inspect messages and tool output. Independent conversations can run concurrently. Open **Worked for…** or **View work** above a completed reply to inspect tool details. **ERR** indicates failure. **UNKNOWN** means the Runner could not confirm the outcome. Check the actual files or process before trying again.
- You can [attach files and images](agents.md#attach-files-and-images) to an initial message or a follow-up. Send a follow-up during a run to queue it. If the run ends before the Agent receives the follow-up, the open Console puts its text above any newer draft and restores attachments up to the attachment limits. Review the draft before sending. Reloading the page clears local drafts.
- During a connection loss, wait for **Connecting to conversation…** to clear. The Console catches up on saved events without sending your message again.
- Stop a running conversation from Chat when you need to intervene. Closing the browser does not cancel accepted work. Inspect local effects after interruption before repeating commands.
- Concurrent project chats can modify the same files. Give them independent directories when writes should not overlap; worktrees are not created automatically.

### Large tool results

By default, each tool can return up to 128 KiB of text inline. Larger results include a snapshot ID, byte count and retrieval instructions. Device tools save the snapshot on the originating device. Reconnect that Runner to search or read it. The Harness saves its own snapshots, including MCP results, in the database.

| To inspect | Use |
| --- | --- |
| A file on the device | `grep` for a keyword, then `read` for nearby lines. Results include the path, line and one-based UTF-8 byte column. |
| A saved output | `tool_output` with a literal `query` or byte `offset` and `limit`. Continue at `nextOffset`. The Runner reports offsets in the original bytes even if it displays invalid UTF-8 as replacement characters. |
| Messages in an Agent’s Project | `projects inspect` with a case-insensitive literal `query`. Refine the phrase if `truncated` is true. Omit `query` and pass `beforeMessageId` to page through history. |

`grep` returns 10 matching lines by default, up to 20, with an excerpt of up to 512 bytes around each first match. To count matching lines exactly, run `rg -c -F 'requestId=abc123' service.log` on the original file. A message search returns up to 10 matching messages.

Ask JAgent to change the Project’s inline output budget for future runs. The `projects.outputLimit` operation takes a session ID and optionally `bytes` from 1 KiB to 8 MiB. Agent chats use the default.

### Conversation recovery

**Image request rejected.** Chat keeps the failed turn visible while the Harness [retries without images](configuration.md#models-and-execution-environments). If a Runner tool supplied the image, the retry uses the saved tool result so the operation does not need to run again.

**Interrupted response.** If the model connection closes mid-response (`unexpected EOF`), Chat clears the partial output. The Harness retries the same request with the saved tool results. For example, if JAgent created a schedule before the connection dropped, the retry uses the creation result without creating the schedule again.

**Output limit or invalid arguments.** The Harness rejects the entire tool batch and asks the model to shorten its answer, split large operations or correct the arguments. These errors and interrupted responses share two retries per model call. If all three attempts fail, check the error and the last completed tool before asking JAgent to continue. For repeated truncation, check the [output token limit](configuration.md#models-and-execution-environments).

**Input too large.** The Harness summarizes older messages and keeps as much recent history as fits, including complete tool batches. If the summary is blank, it asks once more. If summarization fails, it uses short excerpts from the saved history. The original messages remain available.

If the request still exceeds the input limit or the provider rejects its length, the Harness pauses the run and opens a recovery chat under JAgent. Turning off **Settings → Advanced → Agents → Context recovery** leaves automatic compaction enabled and reports any remaining input error directly. Other chats can continue. JAgent can shorten repetitive results while retaining the originals by reference. When the request fits, the original run resumes at the model call.

## Inspect the effective configuration

Open **Configuration → Runtime Context** for **Runtime Preview**, **Context** and **Tools**. It shows the current model, prompt, discoverable Skills and tool catalog. Runtime Preview is generated from current settings, not a captured historical request. A discoverable Skill has not necessarily been read by the model.

See [Configuration](configuration.md) for instructions and tool selection. See the [Runner guide](../../sdk/node/README.md#use-the-cli) for local journals and recovery.

## User projects and Agent projects

**Projects** lists all project chats in your account. New projects created in the Console belong to JAgent. New chats in an existing project keep its owner and device. Each Agent’s project tools still operate on its own projects.

With the Desktop Runner, automatically allocated directories live under `~/.jagent/workspaces/user/` or `~/.jagent/workspaces/agents/<agent-id>/`. Explicitly choosing the same directory still shares files. Ownership organizes work and scopes Agent actions; it does not create separate OS accounts or tenant authentication.
