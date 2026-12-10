# Memory and learning

[Documentation](../README.md) · [Personal Agents](agents.md)

An Agent keeps knowledge across conversations. Use memory for stable preferences and facts, Skills for reusable procedures, and tasks for unfinished work.

## Try it

1. In Agent Chat, say: “Remember that I prefer small Go examples without dependencies.” Open **Knowledge → Memory** to inspect what was saved.
2. Complete and verify a task, then say: “Save the verified way you built and tested this example as a reusable Skill.” Open **Knowledge → Skills & learning** to read the method.
3. Start another conversation and ask for a related task. Inspect the tool trace to see whether the Agent loads the Skill; listing a Skill does not mean it has been read.

No introductory Skill is required to enable planning or tools. Private Skills add domain methods and verified lessons; they are not automatically published to project or global scopes.

## Review and correct knowledge

| View | Use it to… |
| --- | --- |
| Knowledge → Memory | Read and edit persistent preferences and facts |
| Knowledge → Skills & learning | Browse private Skills and their supporting resources |
| Learning history → View change | Compare edits, follow source conversations, or undo the latest edit to a resource |
| Search history | Find a phrase in this Agent's own conversations and projects and read nearby evidence |
| Review latest answered problem | Review the most recently answered problem in the selected conversation |

Memory and Skill edits record their previous content, reason and source conversation. Undo is recorded too. Reload before saving if another edit changed the revision. Memory is limited to 24,000 characters and Skill files to 40,000 each; oversized edits are rejected instead of silently truncated.

History search matches literal phrases, including Chinese substrings, without an embedding service. It is useful when the relevant evidence is in another conversation or no longer in active model context. Other Agents' private history is excluded.

## What happens automatically

A personal Agent can keep a problem open across clarification, Project work and scheduled checks. It closes the problem when it sends an answer that resolves the user's original question. A Feishu answer becomes eligible after successful delivery. Plain chat replies from models that omit the completion signal remain visible but do not trigger automatic learning.

After completion, mainbot creates a background chat under **Internal chats**. Open it to inspect the decision, its source and any retry or failure. Recovery chats appear in the same collapsible group. **Review latest answered problem** reviews the latest answered problem in the selected chat. The reviews API also accepts an optional `runId` to select a specific answered problem.

The reviewer receives bounded excerpts from the original question, related turns and associated Project runs. It can submit one evidence-backed change to the originating Agent's knowledge, or choose no change. Ordinary Agent and Project tools cannot invoke the review submission. One correction or transient-error retry is allowed. Existing memory spans are updated with `memory.edit` and an empty replacement removes the matched span. Actual edits appear in learning history and can be undone.

The server host can configure automatic learning using the [Personal Agent settings](../../server/README.md). Foreground memory and Skill editing remain available when automatic learning is disabled.
