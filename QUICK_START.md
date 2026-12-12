# Quick start

[Project overview](README.md) · [Documentation](docs/README.md)

| Where you run it | What to start | Command |
| --- | --- | --- |
| One computer | Harness, web Console and Coding Runner | `node scripts/start.mts local` |
| Desktop development | Harness and Electron app with the local Coding Runner | `node scripts/start.mts desktop` |
| Desktop with an existing Harness | Electron app with the local Coding Runner | `node scripts/start.mts desktop-only` |
| Harness host | Go executable | `./jagent-server` |
| Frontend host | Extracted Console and API proxy | `node serve.mts` |
| Machine with the files or tools | Node.js Coding Runner | `jagent runner --server <url> --credentials <file>` |

## Install and start

For a local source launch, use Go (see `server/go.mod`) and Node.js 22.18+. Windows users need Git for Windows for the Runner’s `bash` tool. [Release assets](https://github.com/differentialmanifold/jagent-harness/releases)

1. Copy `.env.example` to `.env.local` next to the `scripts` directory. Enter your provider's model ID, OpenAI-compatible base URL and API key if required.

   ```dotenv
   JAGENT_MODEL=your-model-name
   JAGENT_OPENAI_BASE_URL=https://your-provider.example/v1
   JAGENT_OPENAI_API_KEY=your-api-key
   ```

2. Run `node scripts/start.mts local` for a browser or `node scripts/start.mts desktop` for the [desktop app](desktop/README.md). Both commands build the Harness and Runner and install dependencies on first use. The [script guide](scripts/README.md) lists double-click shortcuts for macOS and Windows.
3. The local launcher opens a signed-in Console. Select **Agents → mainbot → Chat**. Use Ctrl+C to stop this stack. Running the same command again reopens the same local workspace.

For an executable that supplies model credentials instead of a static API key, see [Model credential plugin](server/README.md#model-credential-plugin).

## Give mainbot its first job

> Make a release checklist in a new workspace. Write “Run tests” and “Write release notes” to CHECKLIST.md. Mark the first item complete, read it back, and tell me its path and which item is still open.

Open **mainbot → Projects** to see the tool calls and results. Follow up in the same chat with “Mark the release notes complete.” For a longer task, **mainbot → Tasks** shows what it is tracking. [Personal Agent walkthrough](docs/guides/agents.md)

Open **Knowledge → Wiki** to see saved project notes. Open **Schedules** to check mainbot’s built-in Dream task or create a recurring check. Cron expressions use the server timezone. [Memory, learning and schedules](docs/guides/knowledge.md)

## Use a remote Harness

On the Harness host, export the model variables above and extract the archive for your OS and CPU, then run `./jagent-server` (Windows: `jagent-server.exe`). The default listener is on loopback. To connect from another host, use an SSH tunnel, a reverse proxy, or configure `AGENT_BIND_ADDRESS` for your network.

On the frontend host, install Node.js 22.18+ and extract the matching `jagent-console-<version>.zip` from the same release, set `JAGENT_SERVER_URL` to the Harness origin reachable from that host, and run `node serve.mts`. It listens on `127.0.0.1:5175` by default and proxies `/api/`. Alternatively serve `dist/` with your own web server. [Console hosting](console/README.md)

On the execution machine, install the Runner once. Run:

```sh
npm install --global jagent
jagent runner --server https://harness.example.com --credentials /path/to/my-user.env
```

If only SSH is exposed, use `jagent runner --ssh deploy@harness.example.com --credentials /path/to/my-user.env`. The Runner connects to `127.0.0.1:18181` **on the SSH host**. To open the frontend separately, run `jagent open --console <browser-accessible-url>`. [SSH options](sdk/node/README.md#connect-through-ssh)

Use the public Console origin for `--server` if it proxies `/api/`. If the Runner connects directly to the Harness, add `--console <browser-facing-url>`. Have the operator issue the credential on the Harness host. Only the execution machine needs the Runner. [Credentials and remote deployment](docs/guides/access.md)

For offline installation, install the built tarball with `npm install --global /path/to/jagent-0.2.1.tgz`. To produce it from a checkout:

```sh
cd sdk/node
npm ci
npm pack
```

Run `jagent version` to check the installed Runner version. The global `jagent` command starts a Runner by default. Use `jagent open --link` for a fresh browser link, `jagent pair CODE` to approve another device, and `npm uninstall --global jagent` to remove the command. Runner identities and workspaces persist. [Runner guide](sdk/node/README.md)

## Linux servers and existing services

Standalone Runners start headless. Project browser automation is configured by the Harness Skills. Run the Runner service under the OS account that owns the workspace. Use the absolute path from `command -v jagent` and include Node on the service's PATH. Open the Console remotely and approve the pairing code on the Runner machine. [Pairing with a service Runner](docs/guides/access.md#pair-with-a-linux-service-runner)

For a new installation, start with an empty state directory and register the Runner with the generated credential. The Harness initializes SQLite or PostgreSQL on startup.

## Choose a database

SQLite is included. The launcher stores the database and first user credential under `data/` in its state directory. For PostgreSQL, create a fresh database owned by the Harness user and configure the Harness before startup:

```dotenv
JAGENT_DATASOURCE_URL=postgresql://db.example.com:5432/jagent
JAGENT_DATASOURCE_USERNAME=jagent
JAGENT_DATASOURCE_PASSWORD=your-database-password
```

The Harness initializes the schema on startup. An empty database creates a new user space. Switching the URL does not transfer existing data. Both databases use the same Runner. Before upgrading an older installation, check the [wiki and schedule storage requirements](server/README.md#storage-and-credentials).

## Run from source

Use `node scripts/start.mts local` for development. To start the processes manually, export the model settings in the Harness terminal, then run these from the repository root in separate terminals:

1. **Harness** — `(cd server && go generate ./internal/source && go build -o bin/jagent-server ./cmd/jagent-server)`, then `./server/bin/jagent-server`.
2. **Console** — `npm ci --prefix console`, then `npm --prefix console run dev`.
3. **Runner** — `npm ci --prefix sdk/node`, `npm run build --prefix sdk/node`, then `node sdk/node/dist/cli.js runner --credentials data/go-user.env`. In another terminal, run `node sdk/node/dist/cli.js open` to open the Console. The Coding Runner automatically makes the matching Harness and Console source available to mainbot, including over SSH.

## Configuration reference

The launcher reads `.env.local` in `JAGENT_STATE_DIR` (defaults to the checkout). Shell variables take precedence. The standalone npm CLI accepts flags, environment variables and a Harness-issued credential file.

| Variable | Component and default |
| --- | --- |
| `JAGENT_MODEL`, `JAGENT_OPENAI_BASE_URL`, `JAGENT_OPENAI_API_KEY` | Harness model connection |
| `JAGENT_MODEL_AUTH_EXEC` | Absolute path to a credential plugin on the Harness host. When unset and no static key is configured, Harness looks for `jagent-model-auth` on its `PATH`. An empty value disables discovery. |
| `JAGENT_MODEL_TIMEOUT_SECONDS` | Initial model idle limit in seconds, default 120. Chats, background reviews and Dream may keep streaming while data arrives |
| `JAGENT_PERSONAL_LEARNING_ENABLED` | Set to `false` to disable automatic reviews and Dream. Other schedules keep running |
| `TZ` | Harness host timezone for five-field cron expressions, including Dream’s default `0 3 * * *` |
| `AGENT_BIND_ADDRESS`, `AGENT_SERVER_PORT` | Harness listener, `127.0.0.1:18181` |
| `JAGENT_CONSOLE_HOST`, `JAGENT_CONSOLE_PORT` | Frontend listener, `127.0.0.1:5175` |
| `JAGENT_SERVER_URL` | API origin for Runner and frontend |
| `JAGENT_SSH`, `JAGENT_SSH_CONFIG` | Optional Runner SSH destination and OpenSSH config file |
| `JAGENT_CONSOLE_URL` | Browser-facing Console address |
| `JAGENT_DATASOURCE_URL`, `JAGENT_DATASOURCE_USERNAME`, `JAGENT_DATASOURCE_PASSWORD` | Harness database. SQLite defaults to `data/jagent-go.db` with the launcher or `jagent-go.db` with direct executable startup |
| `JAGENT_LOCAL_TOKEN_FILE` | Harness credential output, `data/go-user.env` |
| `JAGENT_CONFIG_ROOT` | Harness configuration, `data/server-config` |
| `JAGENT_USER_CREDENTIALS`, `JAGENT_USER_TOKEN` | Runner credential file or token |
| `JAGENT_RUNNER_HOME` | Runner identity and journal root. Defaults to `~/.jagent-runner` for the CLI and `data/coding-runner` for the local stack |
| `JAGENT_RUNNER_NAME`, `JAGENT_RUNNER_DESCRIPTION` | Runner listing in the Console |
| `JAGENT_RUNNER_IDLE_DISCONNECT_TIMEOUT_SECONDS` | Exit after continuous idle disconnection, default 86400 seconds. Zero keeps reconnecting |
| `JAGENT_OPEN_BROWSER` | Set `false` to skip the browser in the all-in-one local launcher |
| `JAGENT_RG_PATH` | Optional absolute path to ripgrep |
