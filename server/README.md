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

Direct startup creates `jagent-go.db` and writes the initial user credential to `data/go-user.env`. The local launcher sets the database to `data/jagent-go.db`. For PostgreSQL, provide a fresh database and set `JAGENT_DATASOURCE_URL=postgresql://host:5432/jagent`, `JAGENT_DATASOURCE_USERNAME` and `JAGENT_DATASOURCE_PASSWORD`. The Harness initializes the schema on startup.

Use the executable with `users create`, `list`, `reset`, `revoke` or `link` against the same database. [Access guide](../docs/guides/access.md)

## Runtime settings

The first model configuration uses the service environment. The Console stores later edits in the database. `JAGENT_MODEL_TIMEOUT_SECONDS`, `JAGENT_MODEL_STREAM_ENABLED`, `JAGENT_MODEL_INCLUDE_USAGE`, `JAGENT_MODEL_RETRY_ENABLED` and `JAGENT_CONTEXT_WINDOW_TOKENS` control the initial model. Model credentials are used only by the Harness.

- Tool output snapshots are stored in `data/tool-outputs` under the state directory. Set `JAGENT_OUTPUT_DIR` to choose a persistent volume. Back up this volume together with the database.
- Context compaction uses `JAGENT_COMPACTION_ENABLED`, `JAGENT_COMPACTION_THRESHOLD_RATIO`, `JAGENT_COMPACTION_RECENT_MESSAGES` and `JAGENT_COMPACTION_TARGET_TOKENS`. Defaults are true, 0.8, 20 and 4000 respectively.
- Use `JAGENT_PERSONAL_LEARNING_ENABLED=false` to disable background knowledge reviews and dreaming. Set `JAGENT_DREAM_TIME` to a local time in `HH:MM` format (default `03:00`). The running server schedules mainbot in its process timezone, which can be set with `TZ`. If the server is offline at that time, pending entries carry over to the next scheduled night. A dream that fails retries at least 15 minutes after the failure, up to 3 attempts for that night, including retries after midnight and before the next scheduled time. It does not start a second dream while one is still queued or running. Each review attempt uses the model HTTP timeout, with a two-minute fallback when unset. Set `JAGENT_PERSONAL_LEARNING_TIMEOUT_MS` for a shorter deadline.
- `JAGENT_MAX_CHAT_REQUEST_BODY_SIZE` defaults to 32 MB. `JAGENT_CORS_ORIGIN` and `JAGENT_CORS_ORIGIN_127` configure the frontend origins.
- Run one host per application namespace. Optional `JAGENT_APPLICATION_ID` isolates deployments using a separate PostgreSQL schema or a namespaced SQLite filename. Use a distinct local credential output for each deployment. `JAGENT_DATASOURCE_MAX_POOL_SIZE` defaults to five PostgreSQL connections.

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

The entry point is `cmd/jagent-server`. `internal/harness` implements the API and orchestration. `internal/store` owns the SQL schema, `internal/model` communicates with model providers and `internal/mcp` communicates with MCP servers. `go generate ./internal/source` prepares the archive verified by Coding Runners.

[Quick start](../QUICK_START.md) · [Console hosting](../console/README.md) · [HTTP protocol](../protocol/README.md)
