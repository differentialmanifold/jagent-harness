# Quick start

[Project overview](README.md) · [Architecture](README.md#architecture) · [Documentation](docs/README.md)

**Already have a running Harness?** Open its web Console or [connect Desktop](desktop/README.md#run-from-a-checkout). Choose **Create account**, set a username and password, and start chatting. If you already have an account, [sign in](docs/guides/access.md#sign-in-on-another-client). To run commands on a different computer, [pair that computer](docs/guides/access.md#remote-harness-and-frontend-local-runner).

## Install and start

From a source checkout, use the Go version in [server/go.mod](server/go.mod) and Node.js 22.18+. On Windows, install Git for Windows for the `bash` tool. For a prebuilt server, see [remote setup](#use-a-remote-harness).

1. Copy [.env.example](.env.example) to `.env.local` in the repository root. Enter the model ID and OpenAI-compatible URL. Set the API key if your provider requires it. Use a model that supports tool calls for the file example below.

   ```dotenv
   JAGENT_MODEL=your-model-name
   JAGENT_OPENAI_BASE_URL=https://your-provider.example/v1
   JAGENT_OPENAI_API_KEY=your-api-key
   ```

2. Run **one** command from the repository root. The launcher installs dependencies and builds the components on first use.

   | Interface | Command | What starts |
   | --- | --- | --- |
   | Web | `node scripts/start.mts local` | Harness, [Console](http://127.0.0.1:5175) and a local device |
   | Desktop | `node scripts/start.mts desktop` | Harness and Desktop with local tools enabled at sign-in |

3. **Choose an account.** On the web or Desktop, **Create account** signs you in immediately with a new username and password. No operator approval is needed. To use the device the web launcher started for the built-in `local` account, follow [developer sign-in](#developer-sign-in) instead.
4. Open **Chat**. Desktop connects this computer automatically. For the file example on the web, use an existing device or [pair a computer](docs/guides/access.md#remote-harness-and-frontend-local-runner). Verify that **Settings → My Devices** shows it as **Online**.

Stop the local stack with Ctrl+C or quit the combined Desktop app. Both launchers use the same local device state. Stop one before starting the other. [Double-click shortcuts](scripts/README.md) · [Login and pairing help](docs/guides/access.md)

### Developer sign-in

The built-in `local` account requires no registration. Choose **Sign in with pairing** and leave the code visible. For first sign-in, run this on the Harness host within five minutes, replacing `H974-HAMK` with the code on your screen.

```sh
jagent-server users approve H974-HAMK
```

Use the launcher’s printed command for a custom port or token file. From a checkout the executable is `./server/bin/jagent-server`. From an extracted release use `./jagent-server`. Check the account and request type, type `yes` and choose **Confirm sign-in** on the client. This signs you in directly. The `local` account needs no username or password.

## Give JAgent its first job

> Make a release checklist in a new workspace. Write “Run tests” and “Write release notes” to CHECKLIST.md. Mark the first item complete, read it back and tell me its path and which item is still open.

Expect a file path and one open item, “Write release notes”. Check the tool calls under **Projects**. Follow up in the same chat with “Mark the release notes complete.” For longer work, see the [Agent walkthrough](docs/guides/agents.md).

## Use a remote Harness

1. **Harness host.** Export the model variables above. Extract the [release archive](https://github.com/differentialmanifold/jagent-harness/releases) for your OS and CPU. From a persistent working directory, run `./jagent-server` (`jagent-server.exe` on Windows). Verify it with `./jagent-server status` on that host. It listens on `127.0.0.1:18181` by default. Registration is open by default. [Review who can use your model](server/README.md#storage-and-credentials) before exposing the server. Use a tunnel or a [reverse proxy](docs/guides/access.md#remote-harness-and-frontend-local-runner) for remote access.
2. **Client.** Enter the reachable Harness URL in Desktop or [host the matching web Console](console/README.md#build-and-host). Select **Create account** to register directly. [Existing accounts](docs/guides/access.md#sign-in-on-another-client) can use a password or another signed-in client. On iPhone, [scan a QR code](mobile/README.md#scan-a-qr-code) from the signed-in Console to connect and sign in.
3. **Execution machine.** Signing in to Desktop allows the Harness to read and edit local files and run commands while the app is open. To connect a computer without Desktop, run the [CLI](sdk/node/README.md#install-and-connect) in an interactive terminal.

   ```sh
   npm install --global jagent
   jagent runner --server https://harness.example.com
   ```

   In **Settings → My Devices → Add device**, enter the terminal code, review the tools and approve. Confirm the account in the terminal. Run `jagent runner` to reconnect later.

Use the Console origin for `--server` if it proxies `/api/`. For a separate Console, add `--console <browser-facing-url>`. [SSH connections](sdk/node/README.md#connect-through-ssh) · [Offline installation](scripts/README.md#install-the-global-runner-from-source)

## Linux servers and existing services

[Pair as the service user](docs/guides/access.md#pair-with-a-linux-service-runner) and reuse that account’s home and profile. Use the absolute path from `command -v jagent` and include Node on the service PATH.

## Choose a database

SQLite is the default. The launcher stores the database in `data/jagent-go.db`. Starting the binary directly uses `jagent-go.db` in its working directory. To use PostgreSQL, create a database owned by the Harness user and set the following before startup.

```dotenv
JAGENT_DATASOURCE_URL=postgresql://db.example.com:5432/jagent
JAGENT_DATASOURCE_USERNAME=jagent
JAGENT_DATASOURCE_PASSWORD=your-database-password
```

The Harness initializes the schema. Changing the URL does not transfer data. Before upgrading, check [storage and credentials](server/README.md#storage-and-credentials).

## Run from source

To run components individually, start the [Harness](server/README.md#build-and-start) and [Console](console/README.md#run) in separate terminals. [Sign in](docs/guides/access.md#first-access-without-a-desktop-runner) and optionally [start a device](scripts/README.md#install-the-global-runner-from-source). Use `node scripts/start.mts desktop-only` to connect Desktop to an existing Harness.

## Configuration reference

The launcher reads `.env.local` from its state directory. Shell variables take precedence. The standalone CLI accepts flags and environment variables. See [Harness runtime settings](server/README.md#runtime-settings) and [credential plugins](server/README.md#model-credential-plugin) for server options.

| Variable | Component and default |
| --- | --- |
| `JAGENT_MODEL`, `JAGENT_OPENAI_BASE_URL`, `JAGENT_OPENAI_API_KEY` | Harness model connection |
| `JAGENT_MODEL_AUTH_EXEC` | Absolute path to a credential plugin on the Harness host. When unset and no static key is configured, Harness looks for `jagent-model-auth` on its `PATH`. An empty value disables discovery. |
| `JAGENT_MODEL_MAX_COMPLETION_TOKENS` | Optional initial output limit. Leave unset for the provider default. See [model options](docs/guides/configuration.md#models-and-execution-environments) |
| `JAGENT_MODEL_TIMEOUT_SECONDS` | Initial model idle limit in seconds, default 120. Chats, background reviews and Dream may keep streaming while data arrives |
| `JAGENT_MAX_CONCURRENT_RUNS` | Agent decisions and server-side Project runs share [128 slots per Harness instance](server/README.md#horizontal-scaling) by default |
| `JAGENT_REGISTRATION_ENABLED` | Defaults to `true`. Set to `false` to restrict sign-in to existing and operator-created accounts |
| `JAGENT_PERSONAL_LEARNING_ENABLED` | Set to `false` to disable automatic reviews and Dream. Other schedules keep running |
| `TZ` | Harness host timezone for five-field cron expressions, including Dream’s default `0 3 * * *` |
| `AGENT_BIND_ADDRESS`, `AGENT_SERVER_PORT` | Harness listener, `127.0.0.1:18181` |
| `JAGENT_CONSOLE_HOST`, `JAGENT_CONSOLE_PORT` | Frontend listener, `127.0.0.1:5175` |
| `JAGENT_SERVER_URL` | API origin for Runner, frontend, Desktop and operator CLI |
| `JAGENT_SSH`, `JAGENT_SSH_CONFIG` | Optional Runner SSH destination and OpenSSH config file |
| `JAGENT_CONSOLE_URL` | Browser-facing Console address |
| `JAGENT_DATASOURCE_URL`, `JAGENT_DATASOURCE_USERNAME`, `JAGENT_DATASOURCE_PASSWORD` | Harness database. SQLite defaults to `data/jagent-go.db` with the launcher or `jagent-go.db` with direct executable startup |
| `JAGENT_LOCAL_TOKEN_FILE` | Local automation credential, `data/go-user.env` |
| `JAGENT_ADMIN_TOKEN_FILE` | Private operator credential used by the running Harness and management CLI, `~/.jagent/admin/<port>.token` |
| `JAGENT_CONFIG_ROOT` | Harness configuration, `data/server-config` |
| `JAGENT_STATE_DIR` | Launcher state directory (default checkout) or standalone CLI profile directory (default `~/.jagent`) |
| `JAGENT_RUNNER_HOME` | Runner identity and journal root. Defaults to `~/.jagent-runner` for the CLI and `data/coding-runner` for the local stack |
| `JAGENT_RUNNER_NAME`, `JAGENT_RUNNER_DESCRIPTION` | Runner listing in the Console |
| `JAGENT_RUNNER_IDLE_DISCONNECT_TIMEOUT_SECONDS` | Exit after continuous idle disconnection, default 86400 seconds. Zero keeps reconnecting |
| `JAGENT_OPEN_BROWSER` | Set `false` to skip the browser in the all-in-one local launcher |
| `JAGENT_RG_PATH` | Optional absolute path to ripgrep |
| `JAGENT_RG_DOWNLOAD` | Set to `0` to skip automatic [ripgrep installation](sdk/node/README.md#search-tools) on the Runner machine |
