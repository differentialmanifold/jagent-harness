# JAgentHarness Desktop

[Quick start](../QUICK_START.md) · [User credentials](../docs/guides/access.md) · [Coding Runner](../sdk/node/README.md)

Desktop runs the shared Vue Console and one local Coding Runner in Electron. The Go Harness owns conversations, model calls, and mainbot's assignment. The app connects to the Harness over HTTP(S) and needs no separate web server or global Runner CLI.

## Run from a checkout

Use Node.js 22.18+ and run these commands at the repository root. The first build installs dependencies and downloads Electron. On Windows, install Git for Windows for the Runner's shell tool.

| Goal | Command |
| --- | --- |
| Start the Go Harness and Desktop together | `node scripts/start.mts desktop` |
| Start Desktop against a running Harness | `node scripts/start.mts desktop-only` |
| Reuse a previous build | Append `--skip-build` to either command |

For the combined launch, install Go and [configure the model](../QUICK_START.md#install-and-start) first. Quit the app to stop both processes. The app-only command leaves the existing Harness running.

Both commands read the launcher's [environment settings](../QUICK_START.md#configuration-reference). On the default local connection they use the same credential file and Runner home as `node scripts/start.mts local`. Stop any Runner using that home before switching. The development app keeps its browser data under `data/desktop` in the launcher state directory.

For a remote Harness, set `JAGENT_SERVER_URL` to the HTTPS origin and select your credential file when prompted. To automate startup, set `JAGENT_USER_CREDENTIALS` to the path of that file, or supply `JAGENT_USER_TOKEN` in the environment. Model credentials belong on the Harness.

## Build a standalone app

```sh
npm ci --prefix desktop
npm run package --prefix desktop
```

The host platform's app directory appears under `desktop/target/`. Keep its files together. Packaging includes Electron, the compiled Console and the SDK with its dependencies. The build does not configure release signing or notarization.

1. Open **JAgentHarness**. Enter the Harness origin, for example `https://agent.example.com`.
2. Click **Choose credential file and connect…** and select the file issued by your Harness operator. Only connect to a trusted Harness. Its agents can execute shell commands and access files with your OS account's permissions.
3. Open **Agents → mainbot → Chat**. Check the local Runner under **System Settings → Runners**.

The app remembers the server and credential file path. Keep the file in place. **File → Change Connection…** stops the current Runner and returns to setup. Minimizing keeps the Runner online. Closing the window quits the app and stops the Runner, including active tools. Signing out of the Console ends only its browser session.

The packaged app uses the SDK's default `~/.jagent-runner` home. To reuse an existing local mainbot assignment, start with the same Harness origin, user, and `JAGENT_RUNNER_HOME` as the original Runner. For a checkout using the default launcher settings, that home is the absolute path to `data/coding-runner`. A fresh account binds mainbot to its first Runner. If another Runner already owns that assignment, Desktop warns you and leaves it intact.

## Development and tests

The main process reads the credential, starts the SDK in a utility process and exchanges a one-time ticket for a Console session. The sandboxed Console loads bundled files under the configured origin. Its existing API and event-stream requests go to the Harness using a separate browser partition for each server and user. The Console has no Node access or privileged desktop bridge. Browser invitation links require a web Console serving the same origin.

```sh
npm ci --prefix desktop
npm run build --prefix desktop
npm test --prefix desktop
```

To include the Electron integration test, set `JAGENT_TEST_SERVER_BINARY` to the absolute path of a [built Go Harness](../server/README.md#build-and-start). Set `JAGENT_TEST_DESKTOP_BINARY` to the executable inside a packaged build to exercise it instead of the development app. The test uses a temporary database and a local model fixture. On headless Linux run it with `xvfb-run -a npm test --prefix desktop`.
