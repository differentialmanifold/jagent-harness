# Go Harness

The Harness serves the HTTP protocol, runs Agent and Project conversations, and dispatches tools to connected Runners. The Console and Node Runner can run on separate machines.

## Build and start

From this directory, with the Go toolchain specified in `go.mod` installed:

```sh
go generate ./internal/source
go build -trimpath -o bin/jagent-server ./cmd/jagent-server
go test -race ./...
```

Export `JAGENT_MODEL`, `JAGENT_OPENAI_BASE_URL` and, if required by the provider, `JAGENT_OPENAI_API_KEY`. Start the executable from a persistent working directory. On Windows use `jagent-server.exe`. The prebuilt native executable includes the SQLite driver and its matching source snapshot. The default listener is `127.0.0.1:18181`; health is available at `/api/v1/health`.

## Storage and credentials

Direct startup creates `jagent-go.db` and writes the initial user credential to `data/go-user.env`. The local launcher sets the database to `data/jagent-go.db`. For PostgreSQL, provide a fresh database and set `JAGENT_DATASOURCE_URL=postgresql://host:5432/jagent`, `JAGENT_DATASOURCE_USERNAME` and `JAGENT_DATASOURCE_PASSWORD`. The Harness initializes the schema on startup. Use a fresh database or convert existing data separately. Startup does not migrate older Agent identities, device bindings, conversations, wiki or schedules. JAgent uses `agent_primary` within each account and `harness_default_device` for its device binding. Rebuild clients together with the server and pair devices again.

By default, anyone who can reach the Harness can register from the Console or Desktop and use the configured model and server-side tools. Limit access to trusted users. For a private installation, set `JAGENT_REGISTRATION_ENABLED=false` before startup to disable new signups. Existing accounts, operator-created accounts and [developer sign-in for `local`](../QUICK_START.md#developer-sign-in) remain available.

Run `jagent-server status` on each host to verify its `instanceId`, PID and build. The CLI uses HTTP and the operator credential in `~/.jagent/admin/<port>.token`. Set `JAGENT_ADMIN_TOKEN_FILE` for a custom path. [Access guide](../docs/guides/access.md)

[Evolution](../docs/guides/evolution.md) defaults to passive investigation of reported issues and failed work. The local default model may receive excerpts from any account. Choose a provider approved for this data. Only `local` can see issues or change **Settings → Advanced → Agents → Evolution**. Proactive reviews and scheduled research are off by default. On HTTP 429, Evolution releases the worker and saves the next retry time in the database. It follows `Retry-After` when supplied and otherwise estimates the wait from the last recovery for that model, endpoint and credential. Other temporary investigation failures retry after 15 minutes.

## Runtime settings

The first model configuration uses the service environment. The Console stores later edits in the database. `JAGENT_MODEL_TIMEOUT_SECONDS` (default 120), `JAGENT_MODEL_STREAM_ENABLED`, `JAGENT_MODEL_INCLUDE_USAGE`, `JAGENT_MODEL_RETRY_ENABLED` and `JAGENT_CONTEXT_WINDOW_TOKENS` control the initial model. `JAGENT_MODEL_TIMEOUT_SECONDS` is the idle limit for opening the model connection and for gaps between bytes on the request and response. A saved profile's `timeoutSeconds` replaces it. A streamed answer may run longer while bytes keep arriving; the call fails when nothing arrives for the whole interval, or when its caller cancels it. Model credentials are used only by the Harness. On HTTP 429 the model client honors a short `Retry-After` within its HTTP retry policy. Longer waits return to the caller. Evolution schedules its retry separately.

- Set `JAGENT_MODEL_MAX_COMPLETION_TOKENS` to a positive integer below `JAGENT_CONTEXT_WINDOW_TOKENS` to set the initial output limit. By default the Harness omits `max_completion_tokens`. Saved profiles use their own [model options](../docs/guides/configuration.md#models-and-execution-environments).
- [Response recovery](../docs/guides/projects.md#conversation-recovery) allows up to two additional generations per model call, even when HTTP retries are disabled. Premature EOF, output truncation and invalid tool arguments share this budget. Each generation can consume provider tokens. Cancellation and content filtering stop the call.
- Large device tool results stay in the originating Runner’s journal. Back up that journal to retain them. The database holds references and any retrieved excerpts, plus snapshots produced by the Harness itself (including MCP and context repair). No shared output directory is required.
- Context compaction is enabled by default (`JAGENT_COMPACTION_ENABLED`). It starts at `JAGENT_COMPACTION_THRESHOLD_RATIO` (0.8) and aims to keep `JAGENT_COMPACTION_RECENT_MESSAGES` (20) plus a summary of up to `JAGENT_COMPACTION_TARGET_TOKENS` (4000). The Harness adjusts both to fit the input budget and keeps tool calls with their results. It retries a blank summary once and uses bounded history excerpts if summarization fails. Original messages stay in the database.
- The Harness queues one [background Review](../docs/guides/knowledge.md#what-happens-automatically) for outstanding work once the source conversation is idle. Other conversations can continue. Use `JAGENT_PERSONAL_LEARNING_ENABLED=false` to disable knowledge reviews and dreaming. Configure JAgent’s built-in Dream schedule in **Tasks → Schedules**. It defaults to `0 3 * * *` (03:00) in the server timezone, configurable with `TZ`. Custom schedules continue to run with learning disabled. Background reviews and Dream use the selected model’s idle timeout, just like chats.
- For MCP, `connectTimeoutSeconds` limits connection setup and `requestTimeoutSeconds` limits stalled writes, response headers and reads. Active event streams can run longer.
- `JAGENT_MAX_CHAT_REQUEST_BODY_SIZE` defaults to 32 MiB. Allow the same request size at a reverse proxy to accommodate Base64 overhead for [chat attachments](../protocol/README.md#chat-attachments). Uploaded files live in the Harness database with the conversation and count towards database backups.
- `JAGENT_CORS_ORIGIN` and `JAGENT_CORS_ORIGIN_127` configure the frontend origins.
- `JAGENT_APPLICATION_ID` isolates deployments in separate PostgreSQL schemas or SQLite filenames.

## Horizontal scaling

Use SQLite for a single process or a shared PostgreSQL database for multiple replicas. Give all replicas the same `JAGENT_APPLICATION_ID`, timezone, model credentials and registration settings. Keep operator credentials local to each host. The default PostgreSQL connection pool has five connections per replica (`JAGENT_DATASOURCE_MAX_POOL_SIZE`).

Start identical replicas behind a load balancer. Send client, Runner and Feishu settings requests to any replica. Each process generates a new `instanceId` at startup. You can add, remove or replace replicas without assigning IDs or changing routes.

- Each process updates one heartbeat every 10 seconds. Replicas check for expired instances at startup and every 15 seconds. After 30 seconds without a heartbeat, the instance loses ownership. A process that cannot renew in time stops serving. An orderly shutdown retires its ID after local workers stop.
- `JAGENT_MAX_CONCURRENT_RUNS` sets the number of slots per replica (positive integer, default `128`). Agent decisions and server-side Project runs share these slots. The Harness takes up to 32 items per database batch and immediately fetches another batch while slots remain. Excess work waits in the database.
- Direct and Feishu chats go first when a slot opens. Messages in each conversation stay in order. Other Agent decisions and Projects follow in arrival order, then Review and Dream, then Evolution. Running work continues uninterrupted. Recovery and context repair can proceed even when all slots are busy. Runner tools execute on the device.
- Workers retry failed result writes without repeating model or tool calls. If a queued chat refers to a removed or disabled model, that message fails and other chats continue.
- A survivor marks unfinished server runs `INTERRUPTED`, releases reservations and notifies the requesting Agent. JAgent checks prior progress before resuming. Context repair resumes from a checkpoint. Review, Dream and Evolution return to the queue. Claimed device jobs stay with the Runner and its [local journal](../sdk/node/README.md).
- One replica manages [Feishu](../docs/guides/feishu.md) sockets and delivery. Another automatically restores enabled connections after it leaves. All replicas need outbound Feishu access if you use this channel.
- Replicas with active work or listeners check for cross-instance cancellations and events every half second. Scheduled work and recovery use batches of up to 32 per queue.
- Behind a reverse proxy, configure [client addresses for login limits](../docs/guides/access.md#remote-harness-and-frontend-local-runner).

To exercise three independent connection pools, set `JAGENT_TEST_POSTGRES_URL` to a test database and run `go test -race -run TestReplicas ./internal/harness` from `server/`. The test creates and drops its own schema.

## Model credential plugin

Install your executable as `jagent-model-auth` (`jagent-model-auth.exe` on Windows) in a directory on the **Harness service's PATH**, or set `JAGENT_MODEL_AUTH_EXEC` to its absolute path. The server resolves the path at startup and runs the plugin before each model HTTP attempt, including retries and requests from resumed runs.

```dotenv
JAGENT_MODEL_AUTH_EXEC=/opt/jagent/bin/my-model-auth
JAGENT_MODEL_AUTH_EXEC_ARGS=["--state","/var/lib/jagent/model-auth.json"]
JAGENT_MODEL_AUTH_EXEC_TIMEOUT=5m
```

- An explicit `JAGENT_MODEL_AUTH_EXEC` path takes precedence over `JAGENT_OPENAI_API_KEY`. An invalid explicit path fails startup. When the variable is **unset**, the server uses the static key if present. Otherwise, for a configured model URL it searches absolute `PATH` directories in order. If no plugin is found, the model can be called without credentials. Set `JAGENT_MODEL_AUTH_EXEC=` to disable discovery on a host that has the plugin installed.
- An explicit key saved on an individual model takes precedence. To switch a profile with a saved key to plugin authentication, add a new profile for the same URL, leave its key blank, and select it as the default.
- `JAGENT_MODEL_AUTH_EXEC_ARGS` accepts an optional JSON array of arguments. Harness starts the executable directly with the literal subcommand `get` followed by these arguments. Use arguments for settings such as a storage path.
- `JAGENT_MODEL_AUTH_EXEC_TIMEOUT` accepts a Go duration and defaults to `5m`. Set it to `0` to rely on cancellation by the caller or server shutdown. The model HTTP timeout applies separately.

The plugin receives one JSON line on stdin.

```json
{"version":1}
```

On success, the plugin exits with status zero and writes one JSON object of up to 16 KiB to stdout.

```json
{"version":1,"bearerToken":"<provider-accepted-token>"}
```

The required `bearerToken` field holds the API key to send. Returning `{"version":1,"bearerToken":""}` explicitly requests an HTTP call without an Authorization header. The optional RFC 3339 `expiresAt` must be in the future. A plugin error, malformed response, or expired credential stops the request before it reaches the model.

Each concurrent model request runs its own `get`. Plugins own credential storage, caching and refresh, including coordination between processes when a login or refresh must run only once. The plugin receives only the protocol version on stdin and an allowlist of OS, home, desktop and locale environment variables. Harness discards stderr. An interactive plugin must provide its own user interaction.

The plugin applies to models that inherit or match the server base URL and have no explicit key. The scheme, host and path must match, allowing trailing slashes. Harness sends the credential directly to that endpoint and rejects redirects. A saved run records its authentication mode and obtains a fresh plugin credential when it resumes. Use HTTPS across untrusted networks.

See the [get-only demo](../examples/credential-plugin/README.md) to exercise the protocol with a fake token.

## Source layout

[`cmd/jagent-server`](cmd/jagent-server) starts the HTTP service and command-line tools. Follow a request from the routes in [`internal/harness`](internal/harness) into the package that owns the operation.

| Area | Code and responsibilities |
| --- | --- |
| Conversation lifecycle | [run.go](internal/harness/run.go) enqueues, stops and finishes runs. [conversation.go](internal/harness/conversation.go) advances model and tool turns |
| Device enrollment | [pairings.go](internal/harness/pairings.go) handles login and device pairing. [devices.go](internal/harness/devices.go) authenticates and revokes devices. [Access guide](../docs/guides/access.md) |
| Replicas | [coordination.go](internal/harness/coordination.go) wakes local streams, device polls and cancellation handlers. [instances.go](internal/harness/instances.go) manages heartbeats and recovery |
| Runner transport | [runner.go](internal/harness/runner.go) handles registration and availability. [device_requests.go](internal/harness/device_requests.go) carries directory listings, output excerpts and [knowledge transfers](internal/harness/knowledge_transfer.go). [runner_jobs.go](internal/harness/runner_jobs.go) handles claims, cancellations, chat exchanges, completion and recovery |
| Agent tools | [agenttools](internal/agenttools) embeds the action and management schemas. One policy controls what the model sees and what dispatch accepts. [personal_tools.go](internal/harness/personal_tools.go) routes calls to the project, task, delegation and history handlers |
| Skill selection and files | [project_resources.go](internal/harness/project_resources.go) resolves the Agent’s selection for each chat. [skill_archive.go](internal/harness/skill_archive.go) handles ZIP import, export and device downloads |
| Knowledge and schedules | [wiki](internal/wiki) indexes Markdown and ranks matches. [schedule](internal/schedule) calculates cron occurrences and reserves jobs. [learning.go](internal/harness/learning.go) and [dream.go](internal/harness/dream.go) coordinate reviews and curation |
| Providers and storage | [model](internal/model) and [mcp](internal/mcp) use [idlehttp](internal/idlehttp) for streamed requests. [store](internal/store) owns the SQL schema and transactions |
| Source distribution | [source](internal/source) embeds the archive verified by Desktop Runners. Run `go generate ./internal/source` after source changes |

When adding a personal Agent operation, update [personal-tools.json](internal/agenttools/personal-tools.json), implement the handler, then test both the advertised schema and dispatch permissions. Management operations for JAgent live in [operations.json](internal/agenttools/operations.json).

[Quick start](../QUICK_START.md) · [Console hosting](../console/README.md) · [HTTP protocol](../protocol/README.md)
