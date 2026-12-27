# Node.js Desktop Runner

English · [简体中文](README.zh-CN.md)

Run Project tools on a machine with Node.js 20 (20.19 or later) or Node.js 22.12+. The Runner connects outbound to the Go Harness and registers seven tools: `read`, `ls`, `find`, `grep`, `write`, `edit` and `bash`. Windows requires Git for Windows to use `bash`. See [Search tools](#search-tools) for automatic ripgrep setup.

For [Skills selected by the Agent](../../docs/guides/skills-and-mcp.md), `AgentRunner` verifies and stages the granted files for this run. Local tools receive `context.skillsDirectory`. Bash commands can use `python3 "$JAGENT_SKILLS_DIR/reports/scripts/run.py"`. For Node scripts, use `ELECTRON_RUN_AS_NODE=1 "$JAGENT_NODE" "$JAGENT_SKILLS_DIR/reports/scripts/run.mjs"` to use the Runner’s runtime, including on packaged Desktop. Other interpreters and dependencies must be available on the device. Write results to the workspace because the Skill directory is temporary.

When a Project needs an uploaded file, `bash` accepts up to four distinct `fileIds` (10 MiB per file, 20 MiB total). The Runner downloads those files on demand into a private directory and numbers them in request order. For example, `wc -l "$JAGENT_ATTACHMENTS_DIR/1"` counts lines in the first file. The Runner removes this directory when the command finishes. Save results in the workspace.

The Desktop Runner keeps one copy of the Harness and Console source in `sources/current` under its identity directory. At startup or reconnect, it checks the build digest and waits for active jobs to finish before replacing the tree. A failed download leaves the previous copy intact. After a successful sync it removes old checksum directories. Reopen Projects that used those directories at the `sourceWorkspace` path reported to JAgent.

The troubleshooting snapshot keeps the Desktop SVG and PNG icons. Use a full checkout for packaging. It includes the Desktop `.icns` and `.ico` files and the iOS app icon set.

The installed Runner’s TypeScript lives separately in the npm package’s `src/` directory. JAgent sees this path as `runnerSourceWorkspace`.

## Install and connect

If your npm registry provides `jagent`, run these commands on the machine that will execute tools.

```sh
npm install --global jagent
jagent runner --server https://harness.example.com
```

On first launch, enter the terminal code in **Settings → My Devices → Add device** in a signed-in Console. Review the tools and approve. Check the account in the terminal and type `yes`. The device then reconnects with its own locally generated credential.

To upgrade the CLI Runner, let active jobs finish, stop the Runner and run `npm install --global jagent@latest`. Check `jagent version` and restart with your usual command. To upgrade the Runner built into Desktop, update the Desktop app.

For offline use, replace `<version>` with the supplied version and run `npm install --global --offline /path/to/jagent-<version>.tgz`. It includes its runtime dependencies. To produce it from a checkout, run `npm ci` and `npm pack` in `sdk/node`. For the default local Harness use `jagent runner`. The Runner starts headless. Use `npm uninstall --global jagent` to remove the CLI.

## Search tools

The npm installer checks for ripgrep (`rg`). The CLI and Desktop check again when starting local tools, including when npm skipped install scripts. The Runner uses an explicit absolute `JAGENT_RG_PATH` if configured. Otherwise it checks `PATH`, then its per-user cache under `~/.jagent-runner/bin`.

If missing, the Runner downloads the pinned [VS Code ripgrep](https://github.com/microsoft/vscode-ripgrep) package for this platform from `registry.npmjs.org`. It checks the archive against the SHA-512 digest in [ripgrep.json](src/coding/ripgrep.json), extracts only the executable with `tar` and checks its version before caching it. The binary stays outside the app and the system `PATH`. A failed download or extraction logs a warning and leaves Node.js search available. Startup retries when the binary is still missing.

For offline use, set `JAGENT_RG_DOWNLOAD=0` during installation and at runtime. An npm offline install also skips the download. An explicitly configured `JAGENT_RG_PATH` must point to a working executable.

In Chat, each completed `grep` or `find` result reports **ripgrep (rg)** or **Node.js fallback**. Check device details under **Settings → My Devices** for the engine selected at startup. Ripgrep honors repository ignore files. The fallback skips a fixed set of directories.

## Connect through SSH

When the Harness listens on the SSH host's default loopback address, start the Runner with:

```sh
jagent runner --ssh deploy@harness.example.com
```

For a gateway, add the Harness address as seen **from the gateway**, for example `--server https://harness.internal`. The system OpenSSH client must be on PATH, and the SSH server must allow TCP forwarding to that destination. SSH verifies the host key; unattended runs need a trusted host key and a working key or SSH agent. Use `--console` to display a browser-accessible Console URL.

An SSH config alias works with `--ssh`; set `Port`, `IdentityFile` or `ProxyJump` in that entry. Use `--ssh-config <file>` for another config file. The SDK equivalents are `ssh` and `sshConfig` on `AgentRunner.create`. Keep the same SSH alias, config path, Harness origin and home to reuse this Runner's identity. After pairing, `jagent runner` and `jagent recover` reuse the saved profile.

## Use the CLI

| Command | Purpose |
| --- | --- |
| `jagent version` | Print the installed Runner version. Works offline. |
| `jagent runner` | Start the Runner using its saved connection. |
| `jagent runner --enroll` | Pair the device again. |
| `jagent recover --session <id>` | Return recorded results for an interrupted run after stopping the serving Runner. |

A Runner keeps its identity, job receipts and tool results under `~/.jagent-runner`, separated by server and user. The Harness owns the SQLite or PostgreSQL database. Runner machines need filesystem access to their workspaces and outbound HTTP(S) access to the Harness. Use HTTPS on untrusted networks.

Use `--home` for another identity, `--name` and `--description` for its Console listing, or `--console` for a separate Console URL. When several profiles match, `--profile <id>` selects the ID printed at registration. After registration, a lost poll triggers re-registration with the same identity and backoff up to 60 seconds, including after a laptop wakes. An idle Runner exits after 24 hours of continuous disconnection by default. Set `--idle-disconnect-timeout <seconds>` to change this. The server and timeout environment variables match the [configuration reference](../../QUICK_START.md#configuration-reference).

## Check a Runner and recover results

Open **Settings → My Devices**. Filter by name, ID, platform or capability. **Details** shows the build, workspace, tools and any reported diagnostics. **Remove from list** hides an unused offline Runner. Enable **Show removed and revoked** to restore it.

The Runner keeps accepting new jobs while other Projects run. It has no fixed concurrency limit. It journals tool results before delivery. Saved results belong to one session, turn and tool call. A later turn can reuse the same tool call ID and read fresh data. Recovery can still read saved results for interrupted jobs accepted by earlier Runner versions. Large results stay in the journal’s `outputs` directory. The Harness receives an ID and can request a search or byte range while this device is online. Keep the journal when restarting the Runner. Removing a local snapshot makes it unavailable to JAgent. Shell output can contain invalid UTF-8. The Runner shows replacement characters for those bytes and keeps offsets relative to the original snapshot.

The Runner continues checking for cancellation while it serves one workspace, output or knowledge request at a time. It sends large groups of results in smaller batches during normal execution and recovery. If a single result still exceeds the request limit, the Runner reports the outcome with an omission notice and keeps the original in its journal.

For an interrupted job, inspect its history and local effects before stopping the Runner and using `jagent recover --session <id>`. [Dispatch and recovery](../../protocol/README.md)

The Desktop and CLI Runner advertise `knowledge-transfer`. Ask JAgent to [share memory and Skills](../../docs/guides/knowledge.md#share-memory-and-skills) using a ZIP file or a directory on the device. The Runner reads or writes these files with the local user’s permissions. Only enable this capability on a custom Runner if it should have this filesystem access.

## Embed your own tools

`codingEnvironment()` uses installed search tools synchronously. Use `await prepareCodingEnvironment()` for the same automatic ripgrep setup as the CLI.

The package exports a typed SDK. Supply the tools available on the device. Add `workspaces` only if Projects choose a local directory.

```ts
import { AgentRunner, success } from 'jagent'

// The embedding app supplies its signed-in account and authenticated fetch.
const runner = await AgentRunner.create({
  server,
  userId,
  runnerType: 'clock',
  name: 'Device clock',
  tools: [{
    name: 'clock',
    description: 'Read the device time.',
    parameters: { type: 'object', properties: {}, additionalProperties: false },
    execute: () => success(new Date().toISOString())
  }]
})
if (!runner.identity.secret) {
  await runner.enroll(async (device, headers) => {
    const response = await signedInFetch(server + '/api/v1/devices/enroll', {
      method: 'POST', headers: { ...headers, 'Content-Type': 'application/json' },
      body: JSON.stringify(device), redirect: 'error'
    })
    if (!response.ok) throw new Error('Device enrollment failed')
  })
}
process.once('SIGINT', () => runner.stop())
await runner.serve()
```

Use Node.js 22.18+ for source tests. Run `npm test` here for local tool and recovery tests. To include an end-to-end test against a packaged Harness, set `JAGENT_TEST_SERVER_BINARY` to its absolute executable path. The test uses a temporary Harness database and a local model fixture.
