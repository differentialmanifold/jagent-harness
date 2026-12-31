# Memory and learning

[Documentation](../README.md) · [Personal Agents](agents.md)

Every Agent in an account shares one searchable wiki. Reviewers, users and Agents publish Markdown files directly into it. Each save updates the BM25 index in the same transaction, so the file is immediately available to other sessions. Use directories such as `projects/atlas/` to group related files. Skills, conversations and learning reviews belong to the Agent that owns them.

## Try it

1. In Agent Chat, say: “Remember that I prefer small Go examples without dependencies.” Open **Knowledge → Wiki** to inspect what was saved.
2. Complete and verify a task, then say: “Save the verified way you built and tested this example as a reusable Skill.” Open **Settings → Skills & MCP → Skill files** to read the method.
3. Start another conversation and ask for a related task. Inspect the Agent’s `projects send` selection and the Project’s `skill` call to see which instructions were used. See [Skills and MCP](skills-and-mcp.md).

Each Agent chooses which Skills to send to a Project chat. Manage its files under [Skills & MCP](skills-and-mcp.md#configure-an-agent).

To organize a file, choose **New file** or **Edit**, enter a relative path such as `projects/atlas/release.md`, and give a reason for the change. Enter one keyword per line. Saving opens the file in its directory. Click a keyword to find related files, **All files** to return to the tree, or **Refresh** to pick up changes from another session.

## Share memory and Skills

Ask JAgent in **Chat**. For example, try one of these requests.

> Export your memory and Skills to `~/Documents/jagent-export.zip` on this computer.

> Export only your Skills to `~/Documents/shared-methods.zip` on my Mac.

> Import the Skills from `/home/sam/shared-methods.zip` on my Linux device.

> Import all Skills from `~/Downloads/my-tools`.

Use an absolute path or `~/` on an online [Runner](../../sdk/node/README.md). Desktop defaults to the device that sent the message. Web chat uses JAgent’s assigned device. Name a different device when needed. JAgent can finish your request after a Project checks the directory. The Runner transfers files directly with the Harness. Chat receives a path and counts.

Use a new `.zip` file for easy sharing, or specify a new or empty folder for unpacked files. Both formats contain the same files.

| File or directory | Contents |
| --- | --- |
| `memory/` | Account wiki entries at their relative Markdown paths |
| `memory.json` | Topics and search keywords for those entries |
| `insights.md` | Shared Dream insights, when available |
| `skills/<name>/` | JAgent’s available custom Skills, including `SKILL.md`, scripts and references |

Review the contents before sharing. Memory can include private preferences and facts, and scripts may contain sensitive text. Built-in Skills, other Agents’ private Skills, conversations, model credentials and MCP configuration are excluded.

Copy the ZIP or folder to the recipient’s device and ask JAgent to import it. You can select memory or Skills alone. A complete export preserves wiki topics and keywords. JAgent also accepts a `memory/` directory or a single Markdown file.

**Standard Skill folders work without an export.** Point JAgent at a single Skill or the parent of several Skills. Each Skill needs a `SKILL.md` file. Scripts and references keep their relative paths. For example, the following folder imports two Skills. You can also zip it. If `SKILL.md` sits at the ZIP root, the Runner uses the archive filename without `.zip` as the Skill name.

```text
my-tools/
  db-query/
    SKILL.md
    scripts/query.py
  pdf-docs/
    SKILL.md
    references/guide.md
```

Existing wiki paths, nonempty Dream insights and entire Skills with an existing name are skipped. New wiki entries are searchable immediately. Validation errors roll back the import. Review unfamiliar Skills before using them. Importing runs no scripts.

A transfer supports up to 2,048 UTF-8 files and 32 MiB of text. The encoded import must also fit the [Harness request size limit](../../server/README.md#runtime-settings). Use smaller groups if needed. Symbolic links and binary files are rejected.

## Review and correct knowledge

| View | Use it to… |
| --- | --- |
| Knowledge → Wiki | Browse the directory tree, open a file, search by keyword, or edit a file and its path. Expand Injected memory to see shared insights |
| Settings → Skills & MCP → Skill files | Browse private Skills and their supporting resources |
| Learning history → View change | Compare edits, follow source conversations, or undo the latest edit to a resource |
| Search history | Find a phrase in this Agent's own conversations and projects and read nearby evidence |
| Review latest reply | Ask Review to evaluate the latest eligible reply in the selected conversation |

Memory and Skill edits record their previous content, reason and source conversation. Undo is recorded too. A wiki edit appears in the learning history of the Agent that made it, because that history is paged by the Agent's own revision and also lists its private Skills. Undoing it changes the shared wiki, and it is refused when any Agent has a newer edit of that same entry. Reload before saving if another edit changed the revision. Each wiki entry holds up to 24,000 characters and 16 keywords of up to 64 characters each. See [Skill file and import limits](skills-and-mcp.md#run-a-bundled-script).

History search matches literal phrases, including Chinese substrings, without an embedding service. It is useful when the relevant evidence is in another conversation or no longer in active model context. Other Agents' private history is excluded.

## What happens automatically

Manage Review and Dream in **Settings → Advanced → Agents**. With Review enabled, the Harness queues one automatic Review when a conversation is idle and has unreviewed work. It groups work that finishes before the chat becomes idle, even if the last message was a plain follow-up.

- **Idle** means no messages are queued, running or waiting for repair, no delegated Agent or Project is still working, and no task has a scheduled check outstanding in that chat. A recurring schedule or an open task without a check does not keep the chat busy. Other chats can keep running.
- **Unreviewed work** includes results from Projects, Agent delegations, task checks and successful actions such as creating a schedule. Ordinary chat, clarification, context lookups, failed tool calls and memory or Skill maintenance do not trigger Review on their own. Feishu replies require successful delivery.

Suppose you ask for an export and spend several exchanges clarifying the requirements. After JAgent delivers the report, Review traces the final reply and execution evidence back to the original goal. It can consult exchanges since the last resolved Review in this chat, or from the beginning if none has resolved. If the history exceeds the context budget, Review gets the first exchange and the most recent ones. These excerpts provide context only.

- **Unresolved** means the goal or outcome is unclear, or work remains. Review saves nothing.
- **No change** is the default for completed work. Routine commands, successful checks, one-time choices and known information stay in the conversation.
- **Saved** means Review cited evidence and identified a future decision the lesson would change. It can make one edit for a lasting preference, a recurring constraint or correction that prevents a costly mistake, or a verified, non-obvious method worth reusing. “Export this report as CSV” is a one-time choice. “Always use CSV for our invoices” can justify a wiki preference.

Only **Saved** and **No change** move the history boundary to the reply reviewed. An unresolved task stays in context for the next review without triggering a retry on its own. Review first sees the request, final answer, brief reports and tool names and statuses. It can finish in one model call. If the outcome or a potential lesson needs verification, it can request selected tool excerpts in one follow-up. It can retry an invalid submission once. Open **Settings → Advanced → Internal chats** to inspect the decision or any failure. **Review latest reply** also works for ordinary chat. To save a preference immediately, ask JAgent to remember it.

## Retrieval and dreaming

In personal chats and Project sessions, the Harness searches the account wiki once for each new user message, including a follow-up sent while work is running. It supplies up to four matching passages and their file paths just before that message in the model’s conversation history. A weak match adds nothing.

Tool calls and retries reuse that snapshot, even when the search found nothing. Earlier excerpts remain with their messages until the Harness compacts that part of the conversation. They stay out of the visible chat and the system prompt. This keeps earlier model input stable for providers that cache matching prompt prefixes. The excerpts still count toward the context window.

If a new topic comes up or a file has changed, JAgent can search the current wiki with the `memory` tool using `{"action":"read","query":"staging database"}`. You can also ask JAgent to search again or use **Knowledge → Wiki**.

BM25 ranks words, keywords, paths and topics. Exact keywords take priority, including multiword labels, `C++` and `C#`. The index uses overlapping bigrams for Chinese, Japanese and Korean.

By default, JAgent opens a dedicated **Dreaming** session at 03:00 in the server timezone. Dream reviews new files first, followed by changed files and older material. It reads related files together to consolidate duplicates, incorporate new evidence, correct errors and remove obsolete content. Each edit has an audit trail. A version check protects files changed while Dream was reading them.

**Injected memory** appears in the system prompt of every personal Agent and Project in the account. Dream weighs new and previous insights as it reviews the wiki. It keeps principles and lasting user preferences that would materially improve future decisions even without the original context. Injected memory can be empty and has a limit of 1,200 characters.

For example, a single explicit request to “Always use metric units” can justify a standing preference. Project facts stay in the searchable wiki, and reusable procedures belong in Skills.

## Scheduled tasks

Open **Tasks → Schedules** for the selected Agent. Use **New schedule** to enter a name, instructions and a cron expression. Each card offers **Edit** and **Pause** or **Resume**. Use **Refresh** to see changes made through chat. The next run or retry appears in the browser timezone shown above the cards. Enter five fields in server time, in the order minute, hour, day of month, month and day of week (0–6, Sunday first). For example, `30 9 * * MON-FRI` runs on weekdays at 09:30 and `*/15 * * * *` runs every quarter hour. Dream defaults to `0 3 * * *`. Agents can manage their own schedules through the `schedules` tool. A custom task starts a new conversation under the Agent that owns it. The built-in Dream schedule accepts edits and can be paused. It is protected from deletion.

After downtime, an overdue schedule runs once when its Agent becomes available. Runs of the same schedule do not overlap. A failed Dream can retry after 15 minutes, up to three attempts before the next scheduled occurrence. Retries skip completed batches and use the original start time as their cutoff. Files saved later are searchable immediately and enter the next scheduled review.

The server host can configure automatic learning using the [Harness runtime settings](../../server/README.md#runtime-settings). Foreground memory and Skill editing remain available when automatic learning is disabled.
