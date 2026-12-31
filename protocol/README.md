# HTTP protocol

[Documentation](../docs/README.md) · [OpenAPI](openapi.json) · [JSON Schema](schema.json) · [Fixtures](fixtures/) · [Node.js SDK](../sdk/node/README.md)

Use this reference for clients and Runners that communicate with the Go Harness. All paths have the `/api/v1` prefix. The Harness accepts JSON and streams progress over server-sent events.

| I am building… | Start with | Credential |
| --- | --- | --- |
| A chat client | [Browser access](#personal-browser-access) and [public chat](#submit-a-user-message) | Account session cookie or `Authorization: Bearer <user-token>` |
| A Runner | [Device enrollment](#device-enrollment) and [polling](#remote-runners) | `Authorization: Device <secret>` |
| An assistant that delegates to JAgent | [External Agent API](../skills/jagent/references/api.md) | External agent bearer token |

For setup through the Console and operator CLI, see [personal access](../docs/guides/access.md).

## Personal browser access

`POST /access/register` accepts `{username,password}` and creates an account and a 30-day HttpOnly session together. No approval or device enrollment is involved. See [username and password rules](../docs/guides/access.md#first-access-without-a-desktop-runner). Hide registration when `registrationEnabled` is false. Disabled registration returns 403 and a taken username returns 409.

`POST /access/login` accepts `{username,password}` and issues a 30-day HttpOnly session cookie. `POST /access/setup` accepts `{username,password}` for a passwordless account in an operator-approved session. Preassigned usernames stay fixed. `POST /access/password` accepts `{currentPassword,password}`. Both password operations revoke other sessions, pending approvals and external agent tokens. Use `GET /access/sessions` and `DELETE /access/sessions/{id}` to manage logins.

`GET /access/identity` validates an account bearer. `GET /access/status` returns `authenticated`, `registrationEnabled`, `defaultDeviceOnline`, `insecure`, the signed-in user with `hasPassword` and optional `username` and `canSetup`, and optional `originDeviceId`. A project's `deviceId` identifies where its jobs run. Both device IDs can differ.

## External agent tokens

External assistants obtain tokens only through [pairing](#pairing) with `purpose: "AGENT_TOKEN"` and a `name` of 1–80 printable characters. A signed-in user approves access for their own account. Only the assistant redeeming the private claim receives the token.

`GET /access/tokens` returns `id`, `name` and `createdAt` (Unix milliseconds). Approvals awaiting collection include `pendingUntil` and have a zero `createdAt`. The ID stays the same after collection. `DELETE /access/tokens/{id}` revokes either state. Revocation is idempotent and leaves accepted jobs running. These management endpoints require the owner’s browser session.

Use `Authorization: Bearer <token>` for the [Skill API](../skills/jagent/references/api.md). The token can check identity and access status, list models, list and create JAgent chats, send messages, and read status, history and task cards. It cannot enroll devices, manage credentials or change settings directly. Tokens survive sign-out until revoked, a password change or reset, or account deactivation. The built-in local automation credential remains separate.

## JAgent and contacts

`GET /personal/defaults` returns `primaryAgentId` (`agent_primary` within the current account) and nullable `defaultDeviceId`. The primary role survives display name changes. Chat is available even if `defaultDeviceOnline` is false. Use `POST /personal/primary/setup` to record the primary device and its source location. See the [conversation API](../skills/jagent/references/api.md).

For a signed-in chat client, use `GET /personal/agents/{agent}/conversations/{session}?view=chat`. The [chat page](fixtures/personal-chat.json) contains up to 40 receipts in chronological order. Append `&before=<nextBefore>` for earlier pages until `nextBefore` is null. Merge updates by receipt `id`. Timestamps are Unix milliseconds.

Show `text` and optional `images` and `files` for `USER` and `FEISHU` inputs. Other sources have empty input text and omit input attachments. Show any `answer`, `answerImages` or `error` regardless of source. For example, a Project can finish after the original receipt reaches `DONE` and trigger a new reply. Omitting `view` returns the full inbox with internal inputs and delivery metadata.

For live updates, open `GET /sessions/{sessionId}/events?view=chat` before loading the chat page. On every connection the Harness subscribes to new events and sends an empty `snapshot` (`{}`). Fetch the latest chat page at that point and again after `agent_end`, `agent_error` or `agent_stopped`. This mode skips replay even with `recent=true`.

Each subsequent `event` carries only `runId` and `type`, plus `payload.delta` for a [text update](fixtures/chat-event.json). Use `agent_start` to discover new runs. Append `message_update` text to a temporary reply for the matching pending run. Clear that text on `message_start`, `model_retry` or `message_end`. The chat page supplies the saved replies and photos. Tool events and reasoning are omitted.

`POST /personal/agents/{agent}/reviews` accepts `{"sessionId":"…"}` and returns the queued review ID. It selects the latest delivered reply after linked work finishes, including ordinary chat that skipped automatic Review. An optional `runId` selects a specific request or callback. `GET /personal/agents/{agent}/reviews` lists recent decisions. A `DONE` review with outcome `unresolved` leaves prior context available. Only `saved` and `no_change` advance the history boundary to the reviewed reply. See [automatic learning](../docs/guides/knowledge.md#what-happens-automatically).

`GET /sessions?ownerAgentId=*` lists project chats across the signed-in account, excluding personal and internal chats. Omit the parameter for user-owned projects or pass an Agent ID to filter. For `POST /sessions`, specify the project owner, using `agent_primary` for new Console projects and the existing `ownerAgentId` for additional chats.

The following [contact operations](../docs/guides/agents.md#contacts) require a browser session.

- `GET /contacts` returns the caller’s `userId` and `contacts` with `userId`, private `label` and `connected`.
- `PUT /contacts/{peer}` with `{"label":"Sam"}` adds a private entry by account ID. Both active accounts must add each other to connect. `DELETE /contacts/{peer}` withdraws consent.
- `GET /contacts/{peer}/messages` returns up to 20 messages in chronological order. Unconnected accounts receive an empty list. Only JAgent can send via `harness` operation `contacts.send`. Messages carry text only and never enqueue work.

## Built-in Agent settings

Use the signed-in browser session for the account. `GET /personal/agent-settings` returns `review`, `dream`, `recovery` and `learningEnabled`. Send `{"agent":"review","enabled":false}` to `POST /personal/agent-settings` to change one switch and receive the updated settings. The allowed names are `review`, `dream` and `recovery`. Dream shares the built-in schedule’s enabled state. When `learningEnabled` is false the deployment has disabled Review and Dream regardless of the account settings.

## Evolution

[Evolution](../docs/guides/evolution.md) requires the signed-in browser session of the built-in `local` account. Other sessions, bearer tokens and operator credentials cannot access these endpoints. Both POST operations return `{"ok":true}` on acceptance. Refresh the board or issue to see background results. Timestamps are Unix milliseconds.

- `GET /evolution` returns `enabled`, `proactive`, `retryAt`, `running`, `issues` and separate `activity` and `research` arrays. Each array contains up to 60 entries, newest first.
- `POST /evolution` accepts `{"action":"configure","enabled":true,"proactive":false}`, `{"action":"review"}`, `{"action":"research","text":"…"}` or `{"action":"create","title":"…","text":"…"}`.
- `GET /evolution/issues/{id}` returns the [issue and its discussion](fixtures/evolution-thread.json).
- `POST /evolution/issues/{id}` accepts an `action` and optional `text`. Supply text for `comment`, a reason for `dismiss`, and evidence for `verify`. The other actions are `investigate`, `critique`, `confirm` and `reopen`.

Evolution starts enabled. Passive mode investigates reports and observed failures across accounts. Set `proactive` to true for automatic reviews of successful work and scheduled research. Omitting `proactive` in a configuration request turns it off. An explicit review or study works in either mode. A future `retryAt` delays pending work until that time. When a provider returns HTTP 429 without a usable `Retry-After`, the Harness [estimates the wait](../docs/guides/evolution.md#provider-limits). Zero means there is no scheduled retry.

The first investigation pins the current default model for `local`. A change to its name, endpoint or API key pauses Evolution before the next job uses the model. Work stays queued until the local user checks the provider and enables Evolution again.

Limit titles to 160 characters and text to 4,000. Enable Evolution before requesting `review`, `research`, `investigate`, `critique` or `verify`. Only a `research` request can supply [public GitHub file links](../docs/guides/evolution.md#research-improvements).

Confirm an `OPEN` issue before requesting verification. Verification moves a `CONFIRMED` issue to `VERIFYING`, then to `CLOSED` if verified or back to `CONFIRMED` otherwise. A `CLOSED` issue accepts comments and can be reopened.

## Pairing

1. `POST /pairings/start` accepts `{purpose:"LOGIN",name}` with a client name (`Web browser`, `JAgent Desktop` or `JAgent iOS`), `{purpose:"DEVICE",name,platform,runnerType,tools}` with tool names, or `{purpose:"AGENT_TOKEN",name}` with an assistant name. Display the five-minute code and keep the private claim on the requesting client.
2. A signed-in browser calls `POST /pairings/info` with `{code}` and reviews the client, purpose and account. Submit `{code,id,purpose,userId}` to `POST /pairings/approve` or `POST /pairings/reject`. A browser can approve only its own account. For LOGIN and DEVICE only, the operator CLI authenticates with `Authorization: Admin <token>` and may include `user` on both requests to select another account. It defaults to `local`.
3. The requesting client calls `POST /pairings/poll` with `{claim}`. After approval and local confirmation, call `POST /pairings/finish` with `{claim,purpose,userId}`. LOGIN sets the cookie. DEVICE also requires the full `device` descriptor and `X-Device-Secret` header. It returns the enrolled device ID. AGENT_TOKEN returns `{id,name,createdAt,token}` once to the requesting assistant. A claim is single-use and bound to the approved purpose, owner and reviewing session.

### iPhone QR sign-in

A signed-in Console generates the QR only on request. Send `POST /pairings/phone` with the current `{userId}` over HTTPS. The response contains an approved LOGIN `claim` and `expiresAt` in Unix milliseconds. Render the [QR payload](fixtures/phone-login.json) locally with the Console’s public HTTPS origin. Keep the claim out of links and logs. Anyone with the QR can sign in once before it expires.

The app checks the server and calls `POST /pairings/poll` with the scanned claim. Show the account and origin, then use `POST /pairings/finish` with the confirmed `userId`, `claim` and purpose `LOGIN`. The code lasts 60 seconds. A new QR or sign-out on the issuing session invalidates it. On closing the dialog, send `POST /pairings/phone/cancel` with `{claim}` from the same session. This leaves a completed login intact.

## Device enrollment

A device is a persistent instance of a Runner implementation. Both the CLI and Desktop use `runnerType: "desktop"`. Keep the generated random device secret private. Send it in `X-Device-Secret` only during enrollment. To rotate an existing device secret, include `X-Previous-Secret`. Re-enrollment after revocation requires a fresh secret.

- After sign-in, Desktop automatically submits its full Runner descriptor to `POST /devices/enroll`. This associates the login with the device. Account API clients can enroll a device without creating a login.
- A terminal follows the [pairing flow](#pairing) with `purpose: "DEVICE"`. The Harness verifies that the submitted descriptor matches the reviewed metadata.

The device credential authorizes `/device/*`, source synchronization and session state for assigned jobs. `POST /device/disconnect` ends the online lease. In a login session, `DELETE /devices/{id}` revokes the credential, clears its origin associations and cancels outstanding jobs. Hiding an offline device only changes discovery.

## Public chat and internal Runner chat

Frontends send messages to **`POST /api/v1/chat`** for every project. The session's project configuration selects execution; callers do not choose an endpoint based on Runner presence.

| Endpoint | Caller | Behavior |
| --- | --- | --- |
| `/api/v1/chat` | Frontend or application | Dispatch to the project's Runner when bound; otherwise execute directly. JSON waits for the result; SSE streams progress. |
| `/api/v1/device/chat` | Registered Runner holding a claimed job | Advance the model conversation and return tool calls or an answer. Requires Runner credentials and job ownership; never enqueues another job. |

For an immediate [run receipt](fixtures/run-receipt.json), send `Prefer: respond-async` with `POST /api/v1/chat`. The Harness returns HTTP 202. Observe `GET /api/v1/runs/{runId}/events` or read saved session state from any replica.

Both use the same `sessionId` and stored conversation. A Runner-bound public call accepts a user message; only the authenticated Runner can return its tool results, through the internal endpoint. The server freezes the project's tool catalog for that job. A stream disconnect does not cancel the job, and multiple observers can watch the same run. Inspect saved state/history after a disconnect rather than replaying the message.

## Agent resource selection

- `GET /api/v1/personal/agents/{agent}/resources` returns the user-facing Skill and MCP catalog with `enabled` and effective `available` flags. Send `PUT` to the same route with `{"kind":"skill","name":"browser-research","enabled":false}` to toggle a Skill. Use `"kind":"mcp"` for a server.
- `GET`, `PUT` and `DELETE /api/v1/mcp/config?scope=agent&agentId={agent}` manage private configuration. The PUT body carries the serialized MCP document in `content`. Use `scope=agent-global` for shared Agent defaults.
- The Agent’s `projects` tool accepts optional string arrays `skills`, `mcpTools` (each `server/tool`) and `mcpServers` on `action: "send"`. Each accepted send replaces only that Project session’s selection.
- When a `REQUIRES_ACTION` response includes `skillArchiveSha256`, the assigned device downloads `GET /api/v1/device/runs/{run}/skills` and verifies the ZIP digest before running tools. The server checks the current selection and active claim. Reject a mismatch. Reuse only the same digest within this run. Replace the files when the digest changes and remove them when it disappears or the run ends. Expose the temporary `skills` directory as `JAGENT_SKILLS_DIR` in Bash.

See [Skills and MCP](../docs/guides/skills-and-mcp.md) for a linked workflow.

## Submit a user message

Create a session with `POST /api/v1/sessions`. Choose the execution target when creating its project:

```json
{"title":"My project","deviceId":"device_example"}
```

Omit `deviceId` for a server-tools-only project. Use the returned `sessionId` with public `POST /api/v1/chat`:

```json
{
  "sessionId": "ses_example",
  "messages": [{"role":"user","content":"Read README.md"}]
}
```

The public request contains only `sessionId`, `messages`, optional `runId`, `modelId`, and `stream`. Exactly one `role=user` message is accepted. Do not send `clientTools`, `clientInstructions`, or `role=tool` results: these are rejected for both Runner-bound and server-only projects. The frontend does not implement a tool-execution loop.

The server obtains native tools and instructions from the registered Runner and the project's enabled tool selection. With no Runner, the Harness uses server tools only. A separate frontend can submit messages without embedding any tool SDK.

## Runner tool exchange

Only an authenticated Runner holding a claimed job advances local tool execution. See [Remote runners](#remote-runners) for registration and polling. Each tool exchange uses `POST /api/v1/device/chat` with the device credential.

Submit the claimed job's `request`. When local tools are needed, the response has status `REQUIRES_ACTION`:

```json
{
  "sessionId":"ses_example",
  "runId":"run_example",
  "status":"REQUIRES_ACTION",
  "toolCalls":[{
    "toolCallId":"call_example",
    "turnId":"turn_example",
    "name":"read",
    "arguments":{"path":"README.md"}
  }]
}
```

Execute those tools on the Runner and return results through the same **internal** endpoint:

```json
{
  "sessionId":"ses_example",
  "runId":"run_example",
  "messages":[{
    "role":"tool",
    "toolCallId":"call_example",
    "status":"SUCCEEDED",
    "content":"The contents of README.md"
  }]
}
```

Repeat until the response is terminal, then report completion. The server verifies the session/run assignment and uses the job's frozen tool catalog; callers cannot override it with another catalog. `ToolDefinition.descriptor()` supplies tool metadata during registration. Tool code and process-local context stay on the Runner.

`toolCallId` matches an unanswered call in the current batch. The same ID can appear in a later turn. Key saved results by `sessionId`, `turnId` and `toolCallId`. Results may arrive together or in parts. The model runs again after all outstanding results arrive. The server executes its own tools before returning local calls and ends that internal request while the Runner executes. The public observer can stay connected throughout the run.

Tool result status is `SUCCEEDED`, `FAILED`, or `UNKNOWN`, with string or JSON content. `UNKNOWN` means an uncertain outcome. User and tool roles cannot be mixed. Outstanding calls must be resolved before starting another user turn.

## Streaming and operation status

Send `Accept: text/event-stream` to stream a chat POST. Both streaming chat responses and `GET /api/v1/runs/{runId}/events` send named events with a JSON-object `payload`. The final `event: response` carries the complete chat response and ends that exchange. Only Runners act on `REQUIRES_ACTION` from the internal endpoint.

For a persistent chat view, open `GET /api/v1/sessions/{sessionId}/events` and submit messages using `Prefer: respond-async`. The first SSE event is a `snapshot` with `session` and `events`. Add `?recent=true` to receive only the latest 40 events and a `nextBefore` cursor when more exist. Subsequent `event` records carry one [stream event](fixtures/stream-event.json) each. Reconnects start with another snapshot. Deduplicate by `eventId` and match submissions by `runId`. A missing session emits `session_missing` and closes the stream.

Fetch older events with `GET /api/v1/sessions/{sessionId}/events/before?before=<nextBefore>`. Prepend each page in chronological order. A null cursor means the beginning of the conversation. If a reconnect misses events, page back to a known event before processing new activity.

The session stream stays open across runs. A committed run ends with `agent_end`, `agent_stopped` or `agent_error`. If the executing instance disappears, another replica can emit `agent_error` with status `INTERRUPTED` during [automatic recovery](../server/README.md#horizontal-scaling). A [context_usage event](fixtures/context-usage.json) carries provider counts for one model call. New events include `model` and `contextWindowTokens` from the configuration used for that call. Older events can omit these fields.

A `compaction_end` event can carry a recovery `code`. `COMPACTION_EMPTY_RETRY` means the second summary succeeded. `COMPACTION_EMPTY_FALLBACK` means a blank summary led to history excerpts. `COMPACTION_FALLBACK` means a different summarization failure led to excerpts.

A [`model_retry` event](fixtures/model-retry.json) keeps the same run and turn. When `resetOutput` is true, discard the pending assistant text, reasoning and partial tool calls. Show `nextAttempt` of `maxAttempts` and wait for `message_start`. All reasons below share a limit of three response attempts, including the first. The Harness keeps completed tool results and executes no tools from a rejected batch. Never resubmit the user message in response to this event.

| Code | Reason |
| --- | --- |
| `MODEL_OUTPUT_TRUNCATED` | The provider reported `finish_reason: "length"`, even if the response parses. |
| [`MODEL_RESPONSE_INTERRUPTED`](fixtures/model-response-interrupted.json) | The provider response ended unexpectedly. The Harness retries the model call with the same input. |
| `INVALID_TOOL_JSON` | Tool arguments were empty, malformed or undecodable. |
| `INVALID_TOOL_ARGUMENT_TYPE` | The arguments decoded to a non-object value such as an array or `null`. |

Retry payloads include `code`, `error` and `finishReason` (empty when unavailable). Optional diagnostics include `toolName`, `argumentBytes`, `jsonOffset` and `outputTokens`. These diagnostics omit argument contents. If the final attempt fails, the run ends with `INTERRUPTED`. Truncation and argument errors retain the diagnostics in the failed message metadata. A final disconnect reports the original `unexpected EOF` or `EOF` error.

| Status | Meaning |
| --- | --- |
| `COMPLETED` | The answer is ready. |
| `REQUIRES_ACTION` | The Runner must execute the returned tools; issued by the internal exchange. |
| `CANCELLED` | The operation was stopped. |
| `INTERRUPTED` | The operation did not finish normally. |
| `RUNNING` | A request is active; returned by the inspection endpoint. |

Inspect an operation with `GET /api/v1/sessions/{id}/state`. Request cancellation with `POST /api/v1/runs/{id}/stop`. The Runner also stops its local tools. Results can still be submitted through the internal endpoint for cancelled operations; the server records them without requesting another model response.

## Error handling

| HTTP status | Meaning |
| --- | --- |
| 400 | Invalid message, tool catalog, or result association |
| 401 | Missing or invalid credential |
| 403 | The credential lacks access to this operation or job |
| 409 | Another request is modifying the same session |
| 413 | Request body exceeds the configured limit |
| 502 | A non-streaming device exchange failed to obtain a usable model response |
| 503 | Service capacity is unavailable |

Repeated user messages start new turns; repeated tool results are rejected. A dropped response does not prove that a request or tool failed. Check session history and business effects before retrying. Automatic request replay and exactly-once execution are not part of this protocol.

## Remote runners

A device runs its own native tools. It exchanges JSON messages with the Harness and can transfer [Skill archives](#agent-resource-selection), source archives and requested output excerpts separately. Frontends always use the server APIs, whether hosted on the server or client machine.

1. [Enroll the device](#device-enrollment), then send its full descriptor to `POST /api/v1/device/register` on startup and reconnect. Include the stable `deviceId`, `runnerType`, name and one or more tools. Set `workspaces: true` when the implementation supports project directories. The Harness derives the owner and device from its credential.
2. The client [creates a session and sends a user message](#submit-a-user-message). Set `deviceId` and optionally `workspacePath` and `enabledTools` at creation. Omit `enabledTools` to select all registered tools or send `[]` to disable local tools. Sessions with the same `projectId` share these settings. Use `GET /api/v1/projects/{projectId}` to inspect them and `PUT /api/v1/projects/{projectId}/tools` to change tools for future runs.
3. Poll `GET /api/v1/device/poll` continuously, including while executing jobs. Each poll waits up to 25 seconds and can return one job, cancellations and one device request. Poll again immediately.
4. The Runner sends the job’s initial request and subsequent tool results to `POST /api/v1/device/chat`. The server checks device, claim and session ownership and uses the job's frozen tool catalog.
5. Send progress to `POST /api/v1/device/events` as a single tool start or end event or an [ordered batch](fixtures/runner-progress.json) of up to 128 events for the same session and run. A start can include `payload.previous` with the preceding tool call ID and status so the UI can show completion before the full result arrives. Report the terminal `ChatResponse` to `POST /api/v1/device/complete`.

Group saved tool results into requests of up to 128 messages within the HTTP body limit, including Base64 expansion. The Harness returns `REQUIRES_ACTION` with the remaining calls until all results arrive. On HTTP 413, split the rejected batch and send the saved results without repeating tool execution. During recovery, submit only results still pending on the Harness.

### Polling

Poll `GET /api/v1/device/poll` without parameters when idle. While jobs run, include their IDs in `activeRun` separated by commas. The Harness skips those jobs when assigning work and reports their cancellations on every poll, even when both flags are false.

Both flags default to `true`. Send only the flags you need to disable.

- During recovery, use `?activeRun=run_1&acceptJobs=false` to defer new jobs while still answering device requests.
- While serving a workspace, output or knowledge request, set `acceptRequests=false` to defer further requests. Start a fresh poll when the request finishes.

Validate the assigned directory and run only the tools selected for this job. There is no per-call approval exchange.

### Workspaces

A workspace-capable Runner may advertise `workspaceRoot`, an absolute path on its own machine. When a project omits `workspacePath`, the server allocates `workspaceRoot/user/<projectId>` or `workspaceRoot/agents/<agentId>/<projectId>`. The Node SDK's `LocalWorkspaces` creates these managed directories on first execution; an explicit workspace must already exist. Other language Runners can implement the same convention. Runners without a default root continue to require explicit directories.

The frontend browses directories with `GET /api/v1/devices/{id}/workspaces?path=...`. The server places a `workspaceRequest` (`requestId`, `path`) in the runner's next poll. The runner performs a read-only lookup and posts a `WorkspaceListing` to `POST /api/v1/device/requests/result`, with its secret. An empty path lists the runner user's home. Native absolute paths are preserved, including Windows paths. Results contain `path`, `parent`, filesystem `roots`, child `directories`, and `truncated`; failures use `error`. The browser request times out after 10 seconds. This optional lookup requires no model call, persistent job, or inbound port.

### Knowledge transfer

A device advertising `knowledge-transfer` can receive a [knowledgeRequest](fixtures/runner-knowledge-poll.json) when the user asks JAgent to [import or export knowledge](../docs/guides/knowledge.md#share-memory-and-skills). Resolve the requested path on that device. The scope is `all`, `memory` or `skills`. For export, write the supplied relative UTF-8 file map to a new ZIP when the destination ends in `.zip`, or to a new or empty folder otherwise. Never overwrite existing files. For import, return the same relative file map for ZIPs and directories. Map each selected Skill folder containing `SKILL.md` to `skills/<name>/` and retain its relative resources. Read only the requested material and reject symbolic links, binary data, duplicate paths and paths that escape the folder.

Send `requestId` and the resolved `path` to `POST /api/v1/device/requests/knowledge` using device authentication. Include the [files map](fixtures/runner-knowledge-result.json) for import. On failure send `requestId` and `error`. Only the selected device’s first matching reply within 60 seconds is accepted. Poll requests may repeat. The configured Harness body limit applies to the JSON reply. File contents stay out of the model’s tool result.

### Interruptions and recovery

Inspect dispatch at `GET /api/v1/device/runs/{runId}`. Use `GET /api/v1/runs/{runId}/events` to replay the run’s saved events and follow its progress through the final response. `POST /api/v1/runs/{runId}/stop` also flags the remote job for cancellation.

A `CLAIMED` job stays assigned across disconnects. Journal acceptance and results locally so a repeated `runId` cannot repeat a tool action. Completion reports may be retried. For an interrupted job with pending results, inspect local effects, reopen the claim with `POST /api/v1/device/runs/{runId}/recover` and submit saved results through `POST /api/v1/device/chat`.

### Device details and visibility

- `GET /api/v1/devices` lists devices. `GET /api/v1/devices/{id}` returns one device’s tools, diagnostics and source paths.
- `PUT /api/v1/devices/{id}/visibility` with `{"hidden":true}` hides an unused offline device. List hidden devices with `?includeHidden=true`. Send `{"hidden":false}` to restore one. Existing Projects and Agents keep their device IDs. A hidden device can also return by registering again with its original identity.
- During registration, `description`, `platform` and `capabilities` help clients select a device. A Runner with `workspaces=false` can expose tools without filesystem paths. Offline jobs wait for reconnection.
- Send `version`, `buildRevision` and `protocolVersion` on registration and reconnect. Missing or null values mean unknown. The wire protocol version (`"1"` for `/api/v1`) is independent of the product version. Polling only refreshes the heartbeat.

## Desktop Runner source discovery

On registration or reconnect the standard Desktop Runner reads `GET /api/v1/source/manifest` and compares its `sha256` with its local cache. For a new digest it downloads `GET /api/v1/source/archive`, verifies and extracts the ZIP, replaces `sources/current` when idle, then registers the absolute `harnessSourceWorkspace` and `harnessSourceSha256`. The independent `runnerSourceWorkspace` points to the installed Runner's own source. These optional registration fields are unnecessary for device Runners without coding tools.

## Large tool outputs

When a tool exceeds `outputLimitBytes`, save its bytes in the Runner journal under the lowercase SHA-256 digest. Include the digest in the tool message’s `outputFiles` array (up to 16 digests) and return an `outputId` reference in the content. The Harness associates it with the authenticated device, user and session.

For `tool_output`, a poll may carry an [outputRequest](fixtures/runner-output-poll.json). Search locally for the literal `query` starting at the byte `offset`, or read from that offset. Return a [UTF-8 page](fixtures/runner-output-page.json) of at most `limit` bytes, `found: false` for a miss, or an `error`. Count the encoded bytes of replacement characters toward the limit. Keep `offset` and `nextOffset` relative to the original bytes. Include `requestId` and use `POST /api/v1/device/requests/result` for both output and workspace replies. These read-only requests may repeat until answered or expired after ten seconds. Only the first timely reply is accepted. The reply body is limited to 4 MiB or the configured request limit, whichever is smaller.

A Runner receiving `resumeContext: true` can resume the saved exchange with `messages: []`.

## Chat attachments

`POST /personal/agents/{agent}/conversations/{session}`, the user message in `POST /chat`, and `POST /runs/{runId}/inputs` accept the same attachment fields. Use `text` for personal chat and `content` for Projects. Either can be empty with attachments.

- Use `images` for JPEG, PNG, GIF and WebP data URLs. These retain their preview and vision behavior.
- Use `files` for everything else. Each [upload](fixtures/user-request.json) has a basename (up to 255 UTF-8 bytes), `mediaType` (use `application/octet-stream` if unknown), and a matching Base64 data URL. Remote URLs and empty files are rejected.
- Both arrays share a limit of four attachments, 10 MiB each and 20 MiB total before encoding. Allow for Base64 overhead in proxy and request limits.

The Harness saves file bytes with the conversation. Receipts, user events, [chat history](fixtures/personal-chat.json) and Runner jobs carry only `{id, name, mediaType, size}` for each file. Size is in bytes. Send `{"id":"…"}` to reuse a file in the same session. Use `GET /sessions/{sessionId}/files/{id}` to download it as an authenticated user. Treat names, types and contents as untrusted data.

Models can query UTF-8 files with `tool_output` using the file ID as `outputId`. Forward selected IDs in `attachmentIds` to grant a delegated session its own copy. For a pending `bash` call with `fileIds`, the assigned Runner fetches each file via `GET /device/runs/{run}/files/{id}` while the run is claimed. Stage them as `1`, `2`, … in request order under a private `JAGENT_ATTACHMENTS_DIR`. Remove the directory when the command finishes or fails. A file upload alone never writes to the workspace.

## Model selection and image results

`GET /api/v1/models` returns model configuration with credentials masked; `POST /api/v1/models` saves it using its `revision`. `POST /api/v1/models/{id}/test` checks a saved connection. Connection fields match `harness.model.*`, including temperature, timeout and streaming options. The catalog includes `defaultModelId` and read-only `source` (`environment` or `saved`). Saved configuration takes priority over the environment. Capability metadata describes accepted inputs, strengths and limitations; see [schema.json](schema.json).

The initial model and new profiles default to `"inputTypes": ["text", "image"]`. Use `["text"]` for text-only providers. Omitting `inputTypes` on an existing model preserves its saved setting. The connection test checks text only.

A model’s optional `maxCompletionTokens` maps to the provider field `max_completion_tokens`. Omit it or send `null` or `0` to use the provider default. An explicit limit must be a positive integer below `contextWindowTokens`. The Harness reserves this space when budgeting input.

A public chat can set `modelId`. Omitting it selects the current default. The caller selects a model before submission. Projects and personal Agents have no model-selection tool, though personal Agents can pass along a user-requested model when delegating work. The selected model stays fixed for the run. Runners preserve the assigned request and cannot override it.

Tool messages may contain an `images` array in the same format as user attachments. Preserve it when journaling and returning results. Runners continue returning images as usual during [automatic text-only recovery](../docs/guides/configuration.md#models-and-execution-environments).

When an image request receives HTTP 400 or 422, the Harness records the failed turn and starts a new turn under the same `runId`. A failed `turn_end` can therefore precede a successful `agent_end`. Wait for the terminal run event before treating the run as finished. Personal chat history marks excluded user inputs with `contextExcluded: true`. The original attachments remain available by ID.

A completed `ChatResponse` may include `attachmentIds` for images selected in the final answer. Each reference identifies a stored message and a one-based image index **in that session**. A Runner preserves these IDs on job completion; it does not resend image bytes in the completion receipt. Web clients display the final assistant message’s `images` from session history.

## Validate protocol fixtures

```sh
npm ci --prefix protocol
npm test --prefix protocol
```

The tests validate request, response and event fixtures against JSON Schema. They also check that the device, pairing and sign-in operations in this guide match OpenAPI.
