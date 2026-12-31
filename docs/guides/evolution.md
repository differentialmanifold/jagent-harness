# Evolution and Issues

Evolution is a built-in Harness agent that investigates how JAgent performs across accounts. It can propose improvements, discuss objections and check evidence after a fix. Its findings and decisions stay in **Evolution**, separate from each account’s [Review and Dream knowledge](knowledge.md). Code changes and deployment remain with the maintainer.

## Choose what Evolution investigates

Sign in as the [built-in `local` account](../../QUICK_START.md#developer-sign-in) in the web or desktop Console. Open **Settings → Advanced → Agents**. Only this account has the Evolution switches and access to **Evolution → Issues**, **Activity** and **Research**.

| Setting | Default | What runs |
| --- | --- | --- |
| **Evolution** | On | Investigate reported issues, failed requests and failed delegated work. Respond to comments and requests for investigation or verification. |
| **Proactive evolution** | Off | Also review successful conversations and periodically study JAgent’s source for improvements. |

The Harness uses the [local account’s default model](configuration.md#models-and-execution-environments) for excerpts from **all accounts**, including past requests. Choose a provider approved for this data. The first investigation records the model, endpoint and credential identity. Changing any of them pauses Evolution before it sends evidence to the new model. Check the provider, then turn Evolution on again.

Turning off Evolution pauses queued work and keeps the issue history. While enabled, it runs on the Harness even when the Console is closed. Chats take priority. One investigation runs at a time across replicas. When nothing is due, Evolution waits without calling the model.

## Check a previous execution

For example, a file export stopped with `unexpected EOF`. In passive mode, Evolution can investigate the failed run, even if the model was unavailable at the time. A later successful chat asking “Why did that stop?” is eligible for **Review now** or proactive review. A successful retry and a terminal interruption are distinct in the evidence.

**Review now** examines the next eligible conversation. To report a specific problem, choose **New issue** and describe the symptoms. An investigation can conclude that a provider outage needs no software change. Check **Activity** for the conclusion even if no issue was opened.

Evolution starts with the oldest eligible request and groups up to eight requests from that conversation. It waits for related Projects, Agent replies, scheduled checks and delivery attempts to finish. It skips cancellations. It sees request and reply excerpts, earlier exchanges, delegated outcomes, tool counts and failure categories. It can inspect individual steps if needed. Raw tool results, private reasoning and attachments stay out of the evidence.

## Provider limits

Evolution decides when it has enough evidence to finish. There is no daily investigation limit. On HTTP 429, the Harness keeps the assignment pending, releases the worker and shows the next retry time in **Activity**. The wait survives a Harness restart.

The provider’s `Retry-After` takes priority. Without it, Evolution uses the last observed recovery for the same model, endpoint and credential. With no history, it retries the pending work after one minute, then two, then four, doubling the interval up to one hour. If a learned estimate proves too early, the same backoff starts again.

For example, if requests fail at minutes 0, 1 and 3 and succeed at minute 7, Evolution estimates that access returned around minute 5. The next time the provider gives no deadline, it waits five minutes before retrying. These estimates come from actual investigations. Evolution sends no separate test requests. A billing issue may still require action.

## Research improvements

Choose **Research → New research** to ask a specific question in either mode. With proactive evolution enabled, the Harness also schedules daily studies of the packaged source and checks for new builds.

> How could JAgent detect incomplete file conversions without adding a verification step to every command?

Evolution fetches public GitHub files only when the `local` user includes links in a research request. Supply up to three file URLs such as `https://github.com/owner/repository/blob/main/path/to/file.go`. Keep customer data and credentials out of requests, issue descriptions and comments.

## Work through an issue

Start with an observation that someone else can check. For example, a Project reported that it converted a three-sheet workbook to PDF, but the PDF contained only the first sheet.

- Open an existing issue or use **New issue** to record the expected outcome, actual result and steps to reproduce it.
- Use **Comment** to challenge a conclusion or supply context. While enabled, Evolution investigates new reports and responds to comments on unresolved issues. **Investigate** asks it to look further. With **Second opinion**, a separate reviewer examines only the issue discussion and challenges the conclusion. Evolution then responds.
- Choose **Confirm issue** when the evidence warrants a fix. If no change is needed, **Dismiss** it and explain why. Evolution can also close an open issue if it accepts a counterargument. The discussion preserves that decision.
- After implementing a fix for a confirmed issue, choose **Verify fix**. Describe the change and supply evidence, such as a test result showing that each of the three sheet names appears in the PDF. Evolution checks the evidence without running code. It closes the issue if the evidence demonstrates a fix, or returns it to **Confirmed** if the problem remains or the evidence is insufficient.
- **Reopen** a closed issue if new evidence challenges the decision or the problem recurs.

The [Evolution API](../../protocol/README.md#evolution) requires the same local browser session as the Console.
