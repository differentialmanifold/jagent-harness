# JAgentHarness Desktop

[Quick start](../QUICK_START.md) · [User credentials](../docs/guides/access.md) · [Desktop Runner](../sdk/node/README.md)

Desktop bundles the shared Vue Console and the same Desktop Runner used by the CLI. Signing in automatically connects this computer as a device. The app connects directly to the Go Harness over HTTP(S).

The connection window follows your system appearance. In the workspace, use **Settings → Appearance** to choose **System**, **Light** or **Dark**. The Console includes [interactive charts and PNG export](../docs/guides/agents.md#interactive-charts).

When local tools start, the Runner looks for ripgrep on the computer and tries a verified download if it is missing. Packaging leaves the binary out of the app. See [Search tools](../sdk/node/README.md#search-tools) for offline setup and diagnostics.

Use **Settings → Advanced → External agents** to [download the JAgent Skill and connect another assistant](../docs/guides/external-agents.md).

## Run from a checkout

Use Node.js 22.18+ and run these commands at the repository root. The first build installs dependencies and downloads Electron. On Windows, install Git for Windows for the Runner's shell tool.

| Goal | Command |
| --- | --- |
| Start the Go Harness and Desktop together | `node scripts/start.mts desktop` |
| Start Desktop against a running Harness | `node scripts/start.mts desktop-only` |
| Reuse a previous build | Append `--skip-build` to either command |

For the combined launch, install Go and [configure the model](../QUICK_START.md#install-and-start) first. Quit the app to stop both processes. The app-only command leaves the existing Harness running.

The local launcher fills in the Harness address and shares the device state directory with `node scripts/start.mts local`. Stop the running device before switching. Development browser data lives under `data/desktop` in the launcher state directory.

For a remote Harness, start `desktop-only` and enter the HTTPS origin of the Harness. The app uses the same sign-in flow as the web Console.

## Build a standalone app

```sh
npm ci --prefix desktop
npm run package --prefix desktop
```

The host platform's app directory appears under `desktop/target/`. Keep its files together. Packaging includes Electron, the compiled Console and the SDK with its dependencies. The build does not configure release signing or notarization.

The [JAgent icon](assets/jagent.svg) has matching exports in `desktop/assets`. The packager uses `jagent.icns` on macOS and `jagent.ico` on Windows. Desktop uses `jagent.png` for the connection screen and window icons on Linux and Windows.

## Sign in and use local tools

Enter a trusted Harness address. Choose **Create account** or [sign in with a password or pairing code](../docs/guides/access.md). Desktop automatically starts the embedded Runner. While the app is open, Projects can read and edit files and run commands as your OS user. Use the web Console to chat without connecting this computer.

Look for **This device** in **Settings → My Devices**. A Project can run on another device even when you send a message from this one.

Closing the window stops the Runner. Reopening Desktop reconnects the same device. Revoking the device leaves chat available and keeps the Runner disconnected on restart. To reconnect a revoked device or a previously chat-only session, use **File → Change Connection…** and sign in again.

The packaged app stores device state under `~/.jagent-runner` by default. The same Harness origin, account and `JAGENT_RUNNER_HOME` reuse the same device ID. The first device is JAgent’s default.

## Development and tests

The main process verifies the login in a temporary browser partition, transfers the HttpOnly cookie to the account partition and saves the origin, account ID and optional device ID. A separate utility process executes local tools using the device credential. The sandboxed Console loads bundled assets and uses an isolated browser partition per server and account.

```sh
npm ci --prefix desktop
npm run build --prefix desktop
npm test --prefix desktop
```

To include the Electron integration test, set `JAGENT_TEST_SERVER_BINARY` to the absolute path of a [built Go Harness](../server/README.md#build-and-start). Set `JAGENT_TEST_DESKTOP_BINARY` to the executable inside a packaged build to exercise it instead of the development app. The test uses a temporary database and a local model fixture. On headless Linux run it with `xvfb-run -a npm test --prefix desktop`.
