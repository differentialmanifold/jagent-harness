# Node.js Coding Runner

English · [简体中文](README.zh-CN.md)

Run Project tools on a machine with Node.js 20 (20.19 or later) or Node.js 22.12+. The Runner connects outbound to the Go Harness and registers seven tools: `read`, `ls`, `find`, `grep`, `write`, `edit` and `bash`. Coding Projects also discover the built-in browser skills. Windows requires Git for Windows to use `bash`. If ripgrep is available, `find` and `grep` use it. The Console shows the selected search backend.

At startup and reconnection the Coding Runner verifies and caches the running Harness source under its identity directory, including the matching Console source. The installed npm package also contains its own TypeScript under `src/`. mainbot receives both local paths. Harness upgrades select a new snapshot; existing Project directories remain accessible. Upgrade the Runner separately with npm.

## Install and connect

Once the package is published to your configured npm registry, run this on the machine that will execute tools:

```sh
npm install --global jagent
jagent runner --server https://harness.example.com --credentials /path/to/user.env
```

Before publication or in an isolated network, install a supplied tarball with `npm install --global /path/to/jagent-0.2.1.tgz`. It includes its runtime dependencies. To produce it from a checkout, run `npm ci` and `npm pack` in `sdk/node`. For the default local Harness use `jagent runner`. The Runner starts headless. Use `npm uninstall --global jagent` to remove the CLI.

## Connect through SSH

When the Harness listens on the SSH host's default loopback address, start the Runner with:

```sh
jagent runner --ssh deploy@harness.example.com --credentials /path/to/user.env
```

For a gateway, add the Harness address as seen **from the gateway**, for example `--server https://harness.internal`. The system OpenSSH client must be on PATH, and the SSH server must allow TCP forwarding to that destination. SSH verifies the host key; unattended runs need a trusted host key and a working key or SSH agent. The Harness still authenticates the user credential. Use `jagent open --console https://console.example.com` to sign in to a browser-accessible frontend.

An SSH config alias works with `--ssh`; set `Port`, `IdentityFile` or `ProxyJump` in that entry. Use `--ssh-config <file>` for another config file. The SDK equivalents are `ssh` and `sshConfig` on `AgentRunner.create`. Keep the same SSH alias, config path, Harness origin and home to reuse this Runner's identity. After registering with a credential file, `jagent runner`, `open`, `pair` and `recover` can reuse the saved profile.

## Use the CLI

| Command | Purpose |
| --- | --- |
| `jagent version` | Print the installed Runner version. Works offline. |
| `jagent runner` | Start the Runner using its saved connection. |
| `jagent open --link` | Print a single-use Console sign-in link. |
| `jagent pair <code>` | Confirm another browser from the Runner's terminal. |
| `jagent recover --session <id>` | Return recorded results for an interrupted run after stopping the serving Runner. |

A Runner keeps its identity, job receipts and tool results under `~/.jagent-runner`, separated by server and user. The Harness owns the SQLite or PostgreSQL database. Runner machines need filesystem access to their workspaces and outbound HTTP(S) access to the Harness. Use HTTPS on untrusted networks.

Use `--home` for another identity, `--name` and `--description` for its Console listing, or `--console` for a separate Console URL. When several profiles match, `--profile <id>` selects the ID printed at registration. After registration, a lost poll triggers re-registration with the same identity and backoff up to 60 seconds, including after a laptop wakes. An idle Runner exits after 24 hours of continuous disconnection by default. Set `--idle-disconnect-timeout <seconds>` to change this. The credential, server and timeout environment variables match the [configuration reference](../../QUICK_START.md#configuration-reference).

## Check a Runner and recover results

Open **System Settings → Runners**. Filter by name, ID, platform or capability. **Details** shows the build, workspace, tools and any reported diagnostics. **Remove from list** hides an unused offline Runner. Enable **Show removed** to restore it.

The Runner keeps polling for cancellations and new work while other Projects run. It journals tool results before delivery. If a connection drops while uploading a large output, the Runner can resend the same checksum-verified file once within the original upload timeout. This retry only transfers saved bytes. For an interrupted job, inspect its history and local effects before stopping the Runner and using `jagent recover --session <id>`. [Dispatch and recovery](../../protocol/README.md)

## Embed your own tools

The package exports a typed SDK. Supply the tools available on the device. Add `workspaces` only if Projects choose a local directory.

```ts
import { AgentRunner, success } from 'jagent'

const { JAGENT_SERVER_URL: server, JAGENT_USER_TOKEN: token } = process.env
if (!server || !token) throw new Error('Set JAGENT_SERVER_URL and JAGENT_USER_TOKEN')

const runner = await AgentRunner.create({
  server,
  token,
  name: 'Device clock',
  tools: [{
    name: 'clock',
    description: 'Read the device time.',
    parameters: { type: 'object', properties: {}, additionalProperties: false },
    execute: () => success(new Date().toISOString())
  }]
})
process.once('SIGINT', () => runner.stop())
await runner.serve()
```

Use Node.js 22.18+ for source tests. Run `npm test` here for local tool and recovery tests. To include an end-to-end test against a packaged Harness, set `JAGENT_TEST_SERVER_BINARY` to its absolute executable path. The test uses a temporary Harness database and a local model fixture.
