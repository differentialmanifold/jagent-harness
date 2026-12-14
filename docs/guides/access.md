# Personal access and remote deployment

[Documentation](../README.md) · [Quick start](../../QUICK_START.md)

A **Runner** defines the tools an implementation provides. A **device** is one persistent instance of that Runner in a user's account. The CLI on Linux and JAgent Desktop use the same Desktop Runner. A browser login alone creates a session. You can sign in, chat and manage settings before adding your first device.

## Local startup

`node scripts/start.mts local` launches the Harness, Console and a local device. The launcher uses the account token in `data/go-user.env` to enroll it and open a one-time sign-in link. Keep this file private on the Harness host. The device reconnects with its own credential.

For separate processes, start the Harness and Console, [issue a sign-in link](#first-access-without-a-desktop-runner), then pair the device where the files and tools live.

## Issue a user credential

Run these commands **on the Harness host**, from the same working directory and with the same database configuration as the server. They do not start a web server or Agent execution loops.

```sh
./server/bin/jagent-server users create --name Alice --output alice.env
./server/bin/jagent-server users list
```

With the prebuilt application, use the extracted executable. For SQLite, point `JAGENT_DATASOURCE_URL` at the same database file as the running Harness. For PostgreSQL, export the same database URL, username and password in this shell. Direct executable commands read the process environment. [Database settings](../../QUICK_START.md#choose-a-database)

The output file contains `JAGENT_USER_TOKEN`. It grants full account API access including issuing login links and enrolling devices. Store it privately on the Harness host. Give the user a one-time sign-in link. The server stores only the token hash.

## Remote Harness and frontend, local Runner

Host the Console and `/api/` under one public origin. Preserve cookies and the original Host, disable SSE buffering, and forward each user's own credentials. See [Console hosting](../../console/README.md).

At the public ingress, overwrite `X-Forwarded-Proto` with the browser-facing scheme (`http` or `https`). Only the ingress should be able to reach the Harness or any intermediate Console relay in this deployment. The Harness uses a single valid header value, falling back to the connection's TLS state when the header is missing or ambiguous.

On the new computer, [install the matching CLI](../../QUICK_START.md#use-a-remote-harness) and run the following in an interactive terminal.

```sh
jagent runner --server https://harness.example.com
```

1. Sign in to the Console. Open **System Settings → My Devices → Add device** and enter the code shown in the terminal. It expires in five minutes.
2. Check the device name, platform, Runner type and tools. Approve only a connection you initiated.
3. Check the account name, user ID and server in the terminal. Type `yes` to allow that account to read files, edit them and run commands with your OS permissions.

The approving session determines the owner and must stay signed in until enrollment finishes. The code alone grants no access. Subsequent starts reuse the saved profile. Use `--profile <id>` if several profiles match. To pair again after revocation, use `jagent runner --enroll` with the same profile and state directory.

**My Devices** lists execution environments. Removing an unused device from the list hides it. Revoking one invalidates its credential and cancels outstanding jobs. Its Projects keep their original device assignment. A clean shutdown marks the device offline immediately. An interrupted connection may take up to 65 seconds to appear offline.

## Access from another browser or device

Choose **System Settings → Login Sessions → Add browser**. Open the single-use link in a browser, scan its QR code, or paste it into Desktop. Use it within 60 seconds. Sessions last up to 30 days. Revoke logins separately from devices.

Desktop asks whether to enable local tools. Choosing chat only creates a login session. Enabling tools enrolls this computer under the signed-in account and associates the session with the device. The Harness can then identify where a request came from. A Project can run on a different device.

### Pair with a Linux service Runner

Run the initial command interactively as the service user. Use the same `--home`, Harness address, SSH settings and profile for the unattended service. Keep its device state private. Never copy the account token to the service host.

### First access without a desktop Runner

An operator can generate a link on the Harness host, using the same database configuration as the running server:

```sh
./server/bin/jagent-server users link \
  --id usr_example --console https://harness.example.com --output console-link.txt
```

Use the user ID from `users list` (`local` for the automatically created local user). With the prebuilt package, use `./jagent-server`. The private output file contains a single-use link valid for 60 seconds. Open it promptly on the intended browser. This does not reset the User Token or require a Runner on the browser's device.

## Runner idle disconnection

A running Runner exits normally after **24 consecutive hours both idle and disconnected from the Harness**. Retry delays increase up to 60 seconds with jitter. A successful poll or tool activity resets the idle-disconnection timer. Idle Runners stay running while the Harness is reachable; active work is not interrupted by this timeout. Authentication failures still end the connection immediately.

Set `JAGENT_RUNNER_IDLE_DISCONNECT_TIMEOUT_SECONDS` or `--idle-disconnect-timeout <seconds>` to change the default `86400`; `0` keeps reconnecting indefinitely. The timeout applies to the running receiver; initial credential validation still needs a reachable Harness.

Pending results are saved before exit. Restart with the same state directory and use the existing recovery workflow for interrupted work; do not replay a tool merely because delivery failed. Independent background processes launched by tools are not automatically removed. A stopped Runner requires local startup, a service manager, or SSH from another terminal. If a process supervisor is used, configure it to respect a normal exit rather than immediately restarting it.

## Reset or revoke access

```sh
./server/bin/jagent-server users reset --id usr_example --output replacement.env
./server/bin/jagent-server users revoke --id usr_example
```

Use the ID from `users list`. Resetting replaces the account token, invalidates login sessions and re-enables the user. Enrolled devices have independent credentials. Revoke lost devices in **My Devices**. Revoking the user blocks access for the whole account, including devices, while preserving data.

## HTTP and HTTPS

Both are accepted. Remote HTTP produces a Runner warning and a non-blocking Console notice. Authentication still applies, but credentials, messages and tool commands can be intercepted or modified in transit. Use HTTP only with a trusted network or protected tunnel; HTTPS is recommended for remote access. HTTP browser cookies omit `Secure`; HTTPS cookies include it. Both retain HttpOnly, SameSite and cross-site request checks.

## Server identity settings

The Go server enables user authentication on startup. Set `JAGENT_LOCAL_TOKEN_FILE` to choose the initial private credential file. All user commands operate on the database selected by `JAGENT_DATASOURCE_URL`. [Go Harness deployment](../../server/README.md)
