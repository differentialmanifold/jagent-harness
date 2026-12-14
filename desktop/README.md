# JAgentHarness Desktop

[Quick start](../QUICK_START.md) · [User credentials](../docs/guides/access.md) · [Coding Runner](../sdk/node/README.md)

Desktop bundles the shared Vue Console and the same Desktop Runner used by the CLI. Sign in to chat, then optionally enable local tools. The app connects directly to the Go Harness over HTTP(S).

## Run from a checkout

Use Node.js 22.18+ and run these commands at the repository root. The first build installs dependencies and downloads Electron. On Windows, install Git for Windows for the Runner's shell tool.

| Goal | Command |
| --- | --- |
| Start the Go Harness and Desktop together | `node scripts/start.mts desktop` |
| Start Desktop against a running Harness | `node scripts/start.mts desktop-only` |
| Reuse a previous build | Append `--skip-build` to either command |

For the combined launch, install Go and [configure the model](../QUICK_START.md#install-and-start) first. Quit the app to stop both processes. The app-only command leaves the existing Harness running.

The local launcher supplies a one-time sign-in link and shares the device state directory with `node scripts/start.mts local`. Stop the running device before switching. Development browser data lives under `data/desktop` in the launcher state directory.

For a remote Harness, start `desktop-only` and paste the sign-in link for that origin. Use HTTPS. Model and account credentials stay on the Harness.

## Build a standalone app

```sh
npm ci --prefix desktop
npm run package --prefix desktop
```

The host platform's app directory appears under `desktop/target/`. Keep its files together. Packaging includes Electron, the compiled Console and the SDK with its dependencies. The build does not configure release signing or notarization.

1. Obtain a single-use link from **System Settings → Login Sessions → Add browser** or your Harness operator.
2. Paste the link into **JAgentHarness** within 60 seconds. Check the account and server before enabling local tools. They run with your OS permissions.
3. Open **Agents → mainbot → Chat**. If you enabled tools, check **System Settings → My Devices**.

**File → Change Connection…** stops local tools and returns to sign-in. Closing the window quits the app. Revoking a device leaves the login available for chat. Sign out separately through **Login Sessions**.

The packaged app stores device state under `~/.jagent-runner` by default. The same Harness origin, account and `JAGENT_RUNNER_HOME` reuse the same device ID. The first device is mainbot’s default.

## Development and tests

The main process exchanges the link for an HttpOnly cookie and saves the origin, account ID and optional device ID. A separate utility process executes local tools using the device credential. The sandboxed Console loads bundled assets and uses an isolated browser partition per server and account. Browser invitations require a web Console on that origin.

```sh
npm ci --prefix desktop
npm run build --prefix desktop
npm test --prefix desktop
```

To include the Electron integration test, set `JAGENT_TEST_SERVER_BINARY` to the absolute path of a [built Go Harness](../server/README.md#build-and-start). Set `JAGENT_TEST_DESKTOP_BINARY` to the executable inside a packaged build to exercise it instead of the development app. The test uses a temporary database and a local model fixture. On headless Linux run it with `xvfb-run -a npm test --prefix desktop`.
