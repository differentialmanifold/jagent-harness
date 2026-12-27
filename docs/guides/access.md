# Personal access and remote deployment

[Documentation](../README.md) · [Quick start](../../QUICK_START.md)

A login gives you access to an account. A [device](../../README.md#architecture) runs tools for that account. You can chat without a device.

On an iPhone, [connect the iOS app to your Harness](../../mobile/README.md). Scan the QR code from a signed-in Console, use a password or enter a pairing code. You can also register if the server allows it. The app uses your existing JAgent and leaves tool execution to the Harness and connected computers.

## First access without a desktop Runner

1. Open the web Console or enter your Harness address in Desktop. Choose **Create account**.
2. Choose a username of 3–48 letters (a–z), digits, dots, hyphens or underscores. Start with a letter or digit. Names are case-insensitive. `local` and the prefix `user_` are reserved.
3. Enter and confirm a password of 15–256 characters. Choose **Create account** to sign in immediately. No approval code or access to the server host is required.

Each account has its own JAgent. Web and iOS registration leave the account without a device. [Desktop](../../desktop/README.md#sign-in-and-use-local-tools) automatically connects this computer. If **Create account** is hidden, the operator has disabled registration. Sign in to an existing account or ask the operator to create one.

### When to use pairing

| Goal | Where to get a code | Where to approve it |
| --- | --- | --- |
| [Sign in on iPhone without typing an address](../../mobile/README.md#scan-a-qr-code) | Signed-in web or Desktop Console, **Settings → Login Sessions → Sign in on iPhone** | In the iPhone app, tap **Scan QR code**, verify the server and account, then tap **Continue** |
| Use the built-in `local` account or an operator-created account without a password | **Sign in with pairing** on the web, Desktop or iOS | [Developer sign-in](../../QUICK_START.md#developer-sign-in) on the Harness host. Add `--user alice` for a named account |
| Sign in on another client without entering a password | **Sign in with pairing** on the new client | Console, **Settings → Login Sessions → Pair another client** |
| Connect an external assistant | Ask the assistant to pair using the JAgent Skill | Console, **Settings → Advanced → External agents → Pair assistant** |
| Run tools from the CLI | Terminal running `jagent runner` | Console, **Settings → My Devices → Add device** |

Confirming a paired sign-in skips registration and password entry. In a server-approved Console session, you can add a password in **Settings → Login Sessions**. Choosing a username for `local` keeps the same account ID. The local web launcher enrolls its device for that account using `data/go-user.env`. Keep this credential on the Harness host.

## Sign in on another client

Enter your username and password, or choose **Sign in with pairing**. In a signed-in web or Desktop Console, open **Settings → Login Sessions → Pair another client**, enter the new client's code, review the request and approve it. Confirm the account on the new client. The new session belongs to the approving account. Keep the approving session signed in until pairing finishes.

Only approve requests you initiated. Anyone who gets a login can use your account, including its connected devices. Each login lasts up to 30 days. Use **Login Sessions** to revoke individual sessions or change your password. Setting or changing a password signs out all other sessions and revokes external agent tokens.

Signing in to Desktop enrolls this computer and links the login session to its device. While Desktop is open, the Harness can read and edit files and run commands as your OS user. The Harness can identify where a request came from even when the Project runs on another device.

## Connect an external assistant

Sign in and open **Settings → Advanced → External agents** to [download the JAgent Skill, pair an assistant or revoke access](external-agents.md). Pair each assistant separately. Access survives sign-out. A password change, password reset or account deactivation revokes access for all assistants.

## Manage the running Harness

The operator CLI sends HTTP requests to the running Harness. Its working directory and database settings do not select the server. `status` reports the instance ID, server PID, version and revision. The instance ID changes each time the process starts. For a [multi-replica deployment](../../server/README.md#horizontal-scaling), target the replica directly using its own operator credential. The target defaults to `http://127.0.0.1:18181`. Set `AGENT_SERVER_PORT` for another local port, `JAGENT_SERVER_URL` for a different origin, or pass `--server` to override both.

```sh
jagent-server --server http://127.0.0.1:18181 status
jagent-server users create --username alice --name Alice
jagent-server users list
jagent-server users approve ABCD-EFGH --user alice
jagent-server devices list --user alice
```

Use the username or stable user ID with `--user`. Approval and device listing default to `local`. Accounts created with `users create` start without a password. Use `users reject CODE` to cancel a request, or let it expire.

The server creates a private operator credential at `~/.jagent/admin/<port>.token` and prints its path on startup. The CLI reads it automatically for loopback connections under the same OS account. For a service account, set `JAGENT_ADMIN_TOKEN_FILE` to an absolute path for the service and CLI, or use `--admin-token-file PATH` on the CLI. Keep this file accessible only to the operator. Use a separate OS account for untrusted execution environments. Remote administration requires HTTPS and an explicit credential file. Prefer connecting to the host over SSH and running the command there.

If the server is stopped or the credential is wrong, the command fails. Check the server's bound address and operator file path in its startup log. The CLI needs no database configuration.

## Remote Harness and frontend, local Runner

Host the Console and `/api/` under one public origin. Preserve cookies and the original Host, disable SSE buffering, and forward each user's own credentials. See [Console hosting](../../console/README.md).

At the public ingress, overwrite `X-Forwarded-Proto` with the browser-facing scheme (`http` or `https`). Only the ingress should be able to reach the Harness or any intermediate Console relay in this deployment. The Harness uses a single valid header value, falling back to the connection's TLS state when the header is missing or ambiguous.

Password attempt limits are shared across replicas. By default, the Harness counts attempts by username and by the connecting IP. If a single reverse proxy connects directly to the Harness, set `JAGENT_TRUSTED_PROXY_IP` to that proxy’s IP on each replica and configure it to overwrite `X-Real-IP` with the client’s IP. Only set this when the proxy controls that header. Missing, malformed or repeated values fall back to the connecting IP.

On the new computer, [install the matching CLI](../../QUICK_START.md#use-a-remote-harness) and run the following in an interactive terminal.

```sh
jagent runner --server https://harness.example.com
```

1. Sign in to the Console. Open **Settings → My Devices → Add device** and enter the code shown in the terminal. It expires in five minutes. The operator can also use `jagent-server users approve CODE --user alice` on the Harness host.
2. Check the device name, platform, Runner type and tools. Approve only a connection you initiated.
3. Check the account name, user ID and server in the terminal. Type `yes` to allow that account to read files, edit them and run commands with your OS permissions.

For approval through the Console, the signed-in account becomes the owner. Stay signed in until enrollment finishes. The code alone grants no access. Subsequent starts reuse the saved profile. Use `--profile <id>` if several profiles match. To pair again after revocation, use `jagent runner --enroll` with the same profile and state directory.

**My Devices** lists execution environments. **Remove from list** hides an unused offline device. Choose **Show removed and revoked → Restore** to show it again. **Revoke device** invalidates its credential and cancels outstanding jobs. Its Projects keep their original device assignment. A clean shutdown marks the device offline immediately. An interrupted connection may take up to 65 seconds to appear offline.

### Pair with a Linux service Runner

Run the initial command interactively as the service user. Use the same `--home`, Harness address, SSH settings and profile for the unattended service. Keep its device state private. Never copy the account token to the service host.

## Runner idle disconnection

A running Runner exits normally after **24 consecutive hours both idle and disconnected from the Harness**. Retry delays increase up to 60 seconds with jitter. A successful poll or tool activity resets the idle-disconnection timer. Idle Runners stay running while the Harness is reachable; active work is not interrupted by this timeout. Authentication failures still end the connection immediately.

Set `JAGENT_RUNNER_IDLE_DISCONNECT_TIMEOUT_SECONDS` or `--idle-disconnect-timeout <seconds>` to change the default `86400`; `0` keeps reconnecting indefinitely. Initial credential validation still needs a reachable Harness.

Pending results are saved before exit. Restart with the same state directory and use the existing recovery workflow for interrupted work; do not replay a tool merely because delivery failed. Independent background processes launched by tools are not automatically removed. A stopped Runner requires local startup, a service manager, or SSH from another terminal. If a process supervisor is used, configure it to respect a normal exit rather than immediately restarting it.

## Reset or revoke access

```sh
jagent-server users reset-password --user alice
jagent-server users revoke --user alice
jagent-server users enable --user alice
```

Reset clears the password, login sessions, external agent tokens and pending approvals. Approve a new sign-in for that user so they can choose a new password. Enrolled devices and the local automation credential have separate lifetimes. Revoke lost devices in **My Devices**. Revoking a user blocks access for the entire account, including its devices. Enabling it restores access to existing data.

## HTTP and HTTPS

Use HTTPS for remote access. HTTP is supported on trusted networks or over a protected tunnel. It produces a Runner warning and a Console notice. You can still send messages and add models while the notice is visible.

HTTP traffic can expose credentials, messages and tool commands to interception or modification. HTTPS cookies include `Secure`. Both transports retain authentication, HttpOnly, SameSite and cross-site request checks.

## Server identity settings

Set `JAGENT_LOCAL_TOKEN_FILE` to choose the initial local automation credential file. For database and upgrade requirements, see [storage and credentials](../../server/README.md#storage-and-credentials).
