# HTTP client reference

The client talks to the authenticated user's JAgent. Include any request for a specialist or a particular Runner in the goal you send to JAgent.

## SDK

```ts
import { JAgentClient } from '/absolute/path/to/jagent/scripts/jagent.mts'

const client = new JAgentClient() // Uses the paired token for JAGENT_SERVER_URL
const account = await client.whoami()
const chats = await client.conversations()
```

Check the account before reading chats. The CLI filters out internal chats. The SDK returns all chats, so choose one without `internalKind` before sending a message. For a separate topic, obtain a new `sessionId` with `client.createConversation(title)`.

```ts
const sessionId = 'session_id_from_the_conversation_list'
const receipt = await client.send(sessionId,
  'Build a small todo CLI with add, list and complete commands. Verify persistence and provide the test results.')
const turn = await client.wait(sessionId, receipt.messageId, { timeoutMs: 30000 })
const tasks = await client.tasks(sessionId)
const page = await client.history(sessionId, { limit: 40 })
```

Constructor options: `server`, `token`, and per-request `timeoutMs` (default 15 seconds). `wait` accepts `timeoutMs` (default 30 seconds, maximum 5 minutes) and `intervalMs` (default 2 seconds). It waits for one submitted message to reach `DONE`, `FAILED`, or `CANCELLED`; it does not wait for the entire goal or automatically retry failed requests.

`send(sessionId, text, { messageId, modelId, images, files })` optionally accepts a caller-chosen message ID. Otherwise it generates one before making the request. Sending the same ID with the same Agent, conversation, text, model and attachments returns the original receipt; reusing it for different content is a conflict.

## Pairing

Pairing is the only way to issue a new external agent token. Use `client.pair({ name: "Codex on laptop" })` to get the public code and expiration time. After the user approves that code in **External agents**, call `client.pair({ finish: code })` from the same environment. It returns `{approved: false}` while waiting, or `{approved: true, userId, tokenId}` after saving the token. Verify the account with `whoami()`.

The CLI and SDK share one pending request and one saved token per Harness base URL under `~/.jagent/external/`. Use separate private `JAGENT_SKILL_HOME` directories for independent assistants. A new pairing replaces the saved token locally. Revoke unused access under **Settings → Advanced → External agents**. An explicit `token` or `JAGENT_USER_TOKEN` overrides saved access and disables pairing.

For a custom HTTP client, use JSON and these public endpoints without an Authorization header.

1. `POST /api/v1/pairings/start` with `{"purpose":"AGENT_TOKEN","name":"Codex on laptop"}`. Show only the public code. Keep the `claim` private.
2. After user approval, `POST /api/v1/pairings/poll` with `{claim}`. Check `purpose` and `approved` and take `userId` from the response.
3. `POST /api/v1/pairings/finish` with `{purpose:"AGENT_TOKEN",claim,userId}`. Store the returned `token` securely. The claim is single-use. On HTTP 410, stop. If the result is uncertain, ask the user to check External agents and revoke any unused approval before starting over.

## Endpoints

Use `Authorization: Bearer <token>` for the calls below and `Content-Type: application/json` for JSON bodies.

`whoami` calls `GET /api/v1/access/identity` and returns `userId`, `name` and optional `username`. `models` calls `GET /api/v1/models`.

All paths below start with `/api/v1/personal/agents/agent_primary`. The user token determines whose JAgent receives the request.

| Method and path | Request | Result |
| --- | --- | --- |
| `GET /conversations` | — | IDs, titles and running flags. Read-only chats include `internalKind` (`review`, `dream` or `recovery`). Reviews also include `reviewedAgentId`. |
| `POST /conversations` | `{"title":"Todo CLI"}` | Conversation including `sessionId` |
| `POST /conversations/{session}` | `{"text":"Goal…","messageId":"msg_…"}` | Persisted inbox receipt; processing is asynchronous |
| `GET /conversations/{session}/status` | Optional `messageId` query | Current activity counts and, when requested, that message's status, answer and error |
| `GET /conversations/{session}/history` | Optional `after` cursor and `limit` (1–100; default 40) | `messages`, `nextAfter`, `hasMore` |
| `GET /cards` | — | Agent-managed tasks; SDK `tasks` filters to the requested conversation |

`agentId` in a receipt identifies JAgent. `sessionId` identifies one conversation with it. `messageId` identifies an accepted input or background event, not a task or a model run. Keep these identifiers distinct.

Status fields:

- `enabled`: whether the Agent can process new work.
- `queuedMessages`, `runningMessages`: decision events waiting or running; automatic learning reviews are excluded.
- `completedMessages`, `failedMessages`: completed and failed decision events, also excluding learning reviews. These count messages, not completed or failed goals.
- `latestFailure`: `null` when no decision event failed; otherwise `{ id, source, error, createdAt }` for the most recently created failed message (ties use message ID). `createdAt` is the message creation time, not the failure time. Pass its `id` as `messageId` to inspect the full receipt. Historical failures remain visible after later successful messages.
- `pendingProjectRuns`: project executions still being observed by this conversation.
- `openTasks`, `completedTasks`, `cancelledTasks`: task counts scoped to the conversation.
- `nextCheckAt`: earliest scheduled check as Unix milliseconds, or `0` when none is scheduled.
- `message`: present when `messageId` was requested; contains `id`, `status`, `answer`, `error`. `DONE` applies only to that event.

History includes user, assistant and tool messages. A page contains up to `limit` messages in chronological order. `nextAfter` is the last returned message ID, or the supplied cursor when no new messages exist. Continue while `hasMore` is true. An unknown cursor is rejected instead of silently skipping content.

Tasks include `status` (`TODO`, `DOING`, `WAITING`, `DONE`, `CANCELLED`), acceptance criteria, dependencies, progress, evidence and scheduled checks. They are maintained by the Agent; use conversation messages to adjust the goal rather than editing its task records.

## Errors and delivery

Errors use HTTP status and a JSON error body. Common cases are 401 (token required/invalid), 404 (Agent, conversation or message missing), and 409 (Agent paused or conflicting message ID). Treat a failed turn's `error` as an execution outcome even when the HTTP read itself succeeds.

The SDK does not follow redirects, retry writes, install tools, or start services. A transport failure during a send preserves `messageId` on the thrown `JAgentError`; the CLI includes it in stderr JSON. Inspect the existing message/conversation before retrying. For uncertain chat creation, list JAgent’s conversations first. Titles can repeat. A disconnected observer does not cancel accepted Agent work.

`models()` reads `/api/v1/models` and returns the default ID and enabled models' metadata without connection details. Use it to resolve an explicit user choice, not to select models autonomously. Omit `modelId` on sends to use the system default; an explicit ID applies to that run and its tracked follow-ups.

## Attachments

Use `images` for JPEG, PNG, GIF and WebP previews and `files` for other formats. Both take arrays of `{name, mediaType, url}`. Use a basename and a matching Base64 data URL. Unknown types use `application/octet-stream`. The combined limit is four nonempty attachments, 10 MiB each and 20 MiB total. The text may be empty with attachments.

```js
await client.send(sessionId, 'Summarize the failures', {
  files: [{ name: 'build.log', mediaType: 'text/plain', url: 'data:text/plain;base64,' + bytes.toString('base64') }]
})
```

Here `bytes` is a Node.js Buffer. Reuse a stored file in the same conversation with `files: [{id}]`. JAgent reads text on demand and can delegate binary files to a suitable Runner.

Unknown or disabled explicit model IDs are rejected before enqueueing with HTTP 400 and `{ code: "MODEL_UNAVAILABLE", message }`. Retrying an already accepted message with identical input returns its existing receipt even if that model has since been disabled. Omission (or a blank model ID) leaves the choice to the default at execution start. A model disabled after acceptance but before execution causes a `FAILED` receipt with an explanatory error; a run that has already selected its model keeps that configuration.

Conversation listings report `running` while any inbox entry is running. `latestTurnFailed` describes the most recent finished, non-learning turn. A subsequent successful turn clears it. Open the conversation or read its status for failure details and cumulative counts.
