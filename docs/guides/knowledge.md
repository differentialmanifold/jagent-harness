# Memory and learning

[Documentation](../README.md) · [Personal Agents](agents.md)

Every Agent in an account shares one searchable wiki. Reviewers, users and Agents publish Markdown files directly into it. Each save updates the BM25 index in the same transaction, so the file is immediately available to other sessions. Use directories such as `projects/atlas/` to group related files. Skills, conversations and learning reviews belong to the Agent that owns them.

## Try it

1. In Agent Chat, say: “Remember that I prefer small Go examples without dependencies.” Open **Knowledge → Wiki** to inspect what was saved.
2. Complete and verify a task, then say: “Save the verified way you built and tested this example as a reusable Skill.” Open **Configuration → Skills & MCP → Skill files** to read the method.
3. Start another conversation and ask for a related task. Inspect the Agent’s `projects send` selection and the Project’s `skill` call to see which instructions were used. See [Skills and MCP](skills-and-mcp.md).

No introductory Skill is required to enable planning or tools. Private Skills add domain methods and verified lessons; they are not automatically published to project or global scopes.

To organize a file, choose **New file** or **Edit**, enter a relative path such as `projects/atlas/release.md`, and give a reason for the change. Enter one keyword per line. Saving opens the file in its directory. Click a keyword to find related files, **All files** to return to the tree, or **Refresh** to pick up changes from another session.

## Review and correct knowledge

| View | Use it to… |
| --- | --- |
| Knowledge → Wiki | Browse the directory tree, open a file, search by keyword, or edit a file and its path. Expand Injected memory to see shared insights |
| Configuration → Skills & MCP → Skill files | Browse private Skills and their supporting resources |
| Learning history → View change | Compare edits, follow source conversations, or undo the latest edit to a resource |
| Search history | Find a phrase in this Agent's own conversations and projects and read nearby evidence |
| Review latest answered problem | Review the most recently answered problem in the selected conversation |

Memory and Skill edits record their previous content, reason and source conversation. Undo is recorded too. A wiki edit appears in the learning history of the Agent that made it, because that history is paged by the Agent's own revision and also lists its private Skills. Undoing it changes the shared wiki, and it is refused when any Agent has a newer edit of that same entry. Reload before saving if another edit changed the revision. Each wiki entry holds up to 24,000 characters and 16 keywords of up to 64 characters each. See [Skill file and import limits](skills-and-mcp.md#run-a-bundled-script).

History search matches literal phrases, including Chinese substrings, without an embedding service. It is useful when the relevant evidence is in another conversation or no longer in active model context. Other Agents' private history is excluded.

## What happens automatically

A personal Agent can keep a problem open across clarification, Project work and scheduled checks. It closes the problem when it sends an answer that resolves the user's original question. A Feishu answer becomes eligible after successful delivery. Plain chat replies from models that omit the completion signal remain visible but do not trigger automatic learning.

After completion, mainbot creates a background chat under **Internal chats**. Open it to inspect the decision, its source and any retry or failure. Recovery chats appear in the same collapsible group. **Review latest answered problem** reviews the latest answered problem in the selected chat. The reviews API also accepts an optional `runId` to select a specific answered problem.

The reviewer receives bounded excerpts from the original question, related turns and associated Project runs. It can submit one evidence-backed change to the originating Agent's knowledge, or choose no change. Ordinary Agent and Project tools cannot invoke the review submission. The reviewer uses the same idle timeout and network retry settings as chat. It can correct a malformed submission once. Existing memory spans are updated with `memory.edit` and an empty replacement removes the matched span. Actual edits appear in learning history and can be undone.

## Retrieval and dreaming

For each question, BM25 ranks the account wiki by matching words, keywords, paths and topics. Exact keyword matches take priority, including multiword labels and terms such as `C++` and `C#`. Each injected passage includes its file path for project context. The index supports overlapping bigrams for Chinese, Japanese and Korean text. Personal chats and project sessions in the account receive up to four matching passages, including projects that are not assigned to an Agent. Weak matches are filtered, and a question with no qualifying matches adds no wiki text. The Wiki tab also supports broader keyword searches.

By default, mainbot opens a dedicated **Dreaming** session at 03:00 in the server timezone. Dream reviews new files first, followed by changed files and older material. It reads related files together to consolidate duplicates, incorporate new evidence, correct errors and remove obsolete content. Each edit has an audit trail. A version check protects files changed while Dream was reading them.

Dream also maintains up to 1,200 characters of injected memory. It selects transferable principles that can guide decisions across unrelated sessions. Project details belong in the searchable wiki. All personal Agents and Project sessions in the account receive the principles.

## Scheduled tasks

Open **Agents → Schedules** for the selected Agent. Use **New schedule** to enter a name, instructions and a cron expression. Each card offers **Edit** and **Pause** or **Resume**. Use **Refresh** to see changes made through chat. The next run or retry appears in the browser timezone shown above the cards. Enter five fields in server time, in the order minute, hour, day of month, month and day of week (0–6, Sunday first). For example, `30 9 * * MON-FRI` runs on weekdays at 09:30 and `*/15 * * * *` runs every quarter hour. Dream defaults to `0 3 * * *`. Agents can manage their own schedules through the `schedules` tool. A custom task starts a new conversation under the Agent that owns it. The built-in Dream schedule accepts edits and can be paused. It is protected from deletion.

After downtime, an overdue schedule runs once when its Agent becomes available. Runs of the same schedule do not overlap. A failed Dream can retry after 15 minutes, up to three attempts before the next scheduled occurrence. Retries skip completed batches and use the original start time as their cutoff. Files saved later are searchable immediately and enter the next scheduled review.

The server host can configure automatic learning using the [Personal Agent settings](../../server/README.md). Foreground memory and Skill editing remain available when automatic learning is disabled.
