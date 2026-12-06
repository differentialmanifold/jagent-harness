# Projects and conversations

[Documentation](../README.md) · [Quick start](../../QUICK_START.md)

Use a Project when you want to direct the work yourself. A Project holds its workspace, execution target and configuration; each conversation has its own history. For delegated planning and follow-through, use a [Personal Agent](agents.md).

## Create a project and run a task

1. Start the services using Quick start, then open the Console.
2. Add a project, enter a name and select an online Runner. Choose **Server tools only** if the project needs no terminal tools.
3. For a Coding Runner, browse an existing workspace or leave the directory empty to allocate a new one. The browser lists directories on the Runner machine, not the browser machine.
4. Send: “Create a hello.txt file with a greeting, then read it back.” Watch the tool calls and final answer in Chat.

New coding projects enable all registered client tools. Change the selection under **Configuration → Tools → Client tools**; it applies to future runs. Selected tools execute with the Runner OS account's permissions, without approval prompts. A workspace is a working directory, not an OS sandbox.

## Work with conversations

- Create separate conversations for separate lines of work. They share the project workspace and configuration, but not conversation history.
- Use the conversation menu to rename or delete a chat. Switch between conversations to inspect messages and tool output; independent conversations can run concurrently.
- Stop a running conversation from Chat when you need to intervene. Closing the browser does not cancel accepted work. Inspect local effects after interruption before repeating commands.
- Concurrent project chats can modify the same files. Give them independent directories when writes should not overlap; worktrees are not created automatically.

### Large tool results

Use `grep` on the Runner to find a request ID, error code or other keyword in a large file. Each result gives the path, line number, one-based byte column in the decoded UTF-8 line and up to 512 bytes around its first match. Excerpts of matches longer than 512 bytes start at the match. The default is 10 matching lines, with a maximum of 20. Use `read` for nearby lines. For an exact count, run a command over the original file, such as `rg -c -F 'requestId=abc123' service.log` to count matching lines. The default inline tool result limit is 128 KiB (131,072 UTF-8 bytes). Larger results carry a SHA-256 output ID, byte count and retrieval instructions. The Runner streams oversized file ranges and shell output to snapshots and uploads them to the Harness, including over SSH. Use `tool_output` with a literal `query` or a byte `offset` and `limit` to read the snapshot even if the original file changes or the Runner disconnects.

With `projects inspect`, pass `query` to search the owned session’s stored message text for a case-insensitive literal phrase. Each hit shows the message ID, the line number within the stored message, and the text around its first match. At most 10 matching messages are returned. Refine the phrase if `truncated` is true. Omit `query` to browse the usual message excerpts and pass the returned `beforeMessageId` for the preceding page. Mainbot can inspect or change a Project’s inline budget with `projects.outputLimit` using any session in that Project and an optional `bytes` argument (1 KiB to 8 MiB). New runs pick up the change. Agent conversations use the default.

If ordinary compaction cannot fit the request, or the provider rejects its context length, the Harness opens a recovery conversation under the same user’s mainbot. Its repair tool can shorten message text in place and keeps the original by reference. Mainbot prioritizes repetitive tool results and preserves user instructions, decisions and tool-call identities. The recovery request includes the largest visible tool results since the last compaction checkpoint. For a local input-budget rejection, each committed edit reduces the measured deficit. Once the edits cover it, the original run resumes at its model call and checks the rebuilt request. A failed recovery or a second rejection at that checkpoint is reported in the session. The recovery chat remains visible in the Agents list.

## Inspect the effective configuration

Open **Configuration → Runtime Context** for **Runtime Preview**, **Context** and **Tools**. It shows the current model, prompt, discoverable Skills and tool catalog. Runtime Preview is generated from current settings, not a captured historical request. A discoverable Skill has not necessarily been read by the model.

See [Configuration and Skills](configuration.md) for project overrides, defaults and tool selection. See the [Runner guide](../../sdk/node/README.md#use-the-cli) for local journals and recovery.

## User projects and Agent projects

Your projects and each Agent's projects have separate lists. An Agent's **Projects** tab opens its ordinary project conversations, so you can inspect the work and participate. Agent tools are scoped to that Agent's own projects.

With the Coding Runner, automatically allocated directories live under `~/.jagent/workspaces/user/` or `~/.jagent/workspaces/agents/<agent-id>/`. Explicitly choosing the same directory still shares files. Ownership organizes work and scopes Agent actions; it does not create separate OS accounts or tenant authentication.
