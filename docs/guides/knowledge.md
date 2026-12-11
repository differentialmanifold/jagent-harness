# Memory and learning

[Documentation](../README.md) · [Personal Agents](agents.md)

The account has one searchable wiki, shared by every Agent the way injected memory is. Entries saved by any Agent are visible to the others. Startup still imports any legacy profile memory by paragraph, skips blank pieces, and, when older per-Agent rows share a position, orders them by Agent id. Use the wiki for stable preferences and facts, Skills for reusable procedures, and tasks for unfinished work. Skills, tasks and conversations stay private to each Agent.

## Try it

1. In Agent Chat, say: “Remember that I prefer small Go examples without dependencies.” Open **Knowledge → Wiki** to inspect what was saved.
2. Complete and verify a task, then say: “Save the verified way you built and tested this example as a reusable Skill.” Open **Knowledge → Skills & learning** to read the method.
3. Start another conversation and ask for a related task. Inspect the tool trace to see whether the Agent loads the Skill; listing a Skill does not mean it has been read.

No introductory Skill is required to enable planning or tools. Private Skills add domain methods and verified lessons; they are not automatically published to project or global scopes.

## Review and correct knowledge

| View | Use it to… |
| --- | --- |
| Knowledge → Wiki | Browse, search and edit the account wiki. The same entries appear for every Agent. Expand Injected memory to see shared insights |
| Knowledge → Skills & learning | Browse private Skills and their supporting resources |
| Learning history → View change | Compare edits, follow source conversations, or undo the latest edit to a resource |
| Search history | Find a phrase in this Agent's own conversations and projects and read nearby evidence |
| Review latest answered problem | Review the most recently answered problem in the selected conversation |

Memory and Skill edits record their previous content, reason and source conversation. Undo is recorded too. Wiki history is visible from every Agent, and undo follows the latest edit of that entry in the account. Skill history stays with the Agent that owns the Skill. Reload before saving if another edit changed the revision. Each wiki entry holds up to 24,000 characters and 16 keywords. Each Skill file holds up to 40,000 characters.

History search matches literal phrases, including Chinese substrings, without an embedding service. It is useful when the relevant evidence is in another conversation or no longer in active model context. Other Agents' private history is excluded.

## What happens automatically

A personal Agent can keep a problem open across clarification, Project work and scheduled checks. It closes the problem when it sends an answer that resolves the user's original question. A Feishu answer becomes eligible after successful delivery. Plain chat replies from models that omit the completion signal remain visible but do not trigger automatic learning.

After completion, mainbot creates a background chat under **Internal chats**. Open it to inspect the decision, its source and any retry or failure. Recovery chats appear in the same collapsible group. **Review latest answered problem** reviews the latest answered problem in the selected chat. The reviews API also accepts an optional `runId` to select a specific answered problem.

The reviewer receives bounded excerpts from the original question, related turns and associated Project runs. It can submit one evidence-backed change to the account wiki or the originating Agent's Skills, or choose no change. Ordinary Agent and Project tools cannot invoke the review submission. One correction or transient-error retry is allowed. Existing memory spans are updated with `memory.edit` and an empty replacement removes the matched span. Actual edits appear in learning history and can be undone.

## Retrieval and dreaming

For each question, BM25 ranks the account wiki by matching words, keywords and topics. The index supports overlapping bigrams for Chinese, Japanese and Korean text. Personal chats, an Agent's project sessions and unassigned projects receive up to four matching passages from that shared wiki. Weak matches are filtered, and a question with no qualifying matches adds no wiki text. The Wiki tab also supports broader keyword searches.

At 03:00 in the server’s local timezone, mainbot opens a **Dreaming** chat under **Internal chats** for each active account with pending wiki entries. In batches, it assigns topics, refines keywords and updates a shared memory of up to 2,400 characters. The dreamer is instructed to retain only verified insights that apply across projects. All Agents and project sessions in that account receive those insights and the same wiki. A failed dream is retried later the same day; it is not recorded as finished until it succeeds.

The server host can configure automatic learning using the [Personal Agent settings](../../server/README.md). Foreground memory and Skill editing remain available when automatic learning is disabled.
