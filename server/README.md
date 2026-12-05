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
- Use `JAGENT_PERSONAL_LEARNING_ENABLED=false` to disable background knowledge reviews. `JAGENT_PERSONAL_LEARNING_TIMEOUT_MS` defaults to 30000.
- `JAGENT_MAX_CHAT_REQUEST_BODY_SIZE` defaults to 32 MB. `JAGENT_CORS_ORIGIN` and `JAGENT_CORS_ORIGIN_127` configure the frontend origins.
- Run one host per application namespace. Optional `JAGENT_APPLICATION_ID` isolates deployments using a separate PostgreSQL schema or a namespaced SQLite filename. Use a distinct local credential output for each deployment. `JAGENT_DATASOURCE_MAX_POOL_SIZE` defaults to five PostgreSQL connections.

## Model credential plugin

The static `JAGENT_OPENAI_API_KEY` path is unchanged unless an operator configures a local executable on the **Harness host**. The Runner never invokes it. For example:

```dotenv
JAGENT_MODEL_AUTH_EXEC=/opt/jagent/bin/my-model-auth
JAGENT_MODEL_AUTH_EXEC_ARGS=["--state","/var/lib/jagent/model-auth.json"]
JAGENT_MODEL_AUTH_EXEC_TIMEOUT=5m
```

- `JAGENT_MODEL_AUTH_EXEC`: absolute path to a trusted executable. Setting it selects plugin authentication for the configured model URL; Harness does not fall back to the environment API key.
- `JAGENT_MODEL_AUTH_EXEC_ARGS`: optional JSON array of arguments appended after the literal `get` subcommand. No shell is used. Do not pass secrets as arguments.
- `JAGENT_MODEL_AUTH_EXEC_TIMEOUT`: Go duration, default `5m`. `0` adds no plugin deadline; cancellation from the calling context and server shutdown can still interrupt the call. The model HTTP timeout applies separately.

Harness runs only `my-model-auth get`, passing one JSON line on stdin:

```json
{"version":1}
```

A successful plugin exits zero and writes a single JSON object (up to 16 KiB) on stdout:

```json
{"version":1,"bearerToken":"<provider-accepted-token>","expiresAt":"2027-01-01T00:00:00Z"}
```

`expiresAt` is optional and uses RFC 3339. On a cache miss, the plugin may read its own store, refresh a token, or begin interactive login and wait for it to complete before returning. Any interaction (browser, callback, device instructions) is the plugin's responsibility; Harness does not expose plugin stderr or provide a terminal. Keep keys used for login and refresh tokens in the plugin's store and return only the bearer credential accepted by the inference endpoint. Work with the service user's home or an explicitly configured credential store. Harness only forwards a small allowlist of OS, home, desktop and locale environment variables; it does not forward model keys or the full service environment.

Harness coalesces concurrent credential fetches, caches the credential in memory, and renews it before expiration (or after 30 seconds when expiry is omitted). A provider `401` invalidates the cached credential used by that request; Harness does not resend the current inference request. Harness sends the bearer credential directly to the operator-configured HTTP or HTTPS model base URL and does not follow redirects. Use HTTPS if sending real credentials over a network you do not trust. A model configuration with a different base URL or its own key does not use the server plugin. Any model inheriting the server URL without its own key can use the shared plugin credential; this is not per-user OAuth.

See the [get-only demo](../examples/credential-plugin/README.md) to exercise the protocol with a fake token.

## Source layout

The entry point is `cmd/jagent-server`. `internal/harness` implements the API and orchestration. `internal/store` owns the SQL schema, `internal/model` communicates with model providers and `internal/mcp` communicates with MCP servers. `go generate ./internal/source` prepares the archive verified by Coding Runners.

[Quick start](../QUICK_START.md) · [Console hosting](../console/README.md) · [HTTP protocol](../protocol/README.md)
