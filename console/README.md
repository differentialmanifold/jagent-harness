# Web frontend

[Documentation](../docs/README.md) · [Quick start](../QUICK_START.md)

The web Console is a client. Host it with the Harness or separately. It sends requests to the Harness, which dispatches local tools to the Project’s device. [Architecture](../README.md#architecture)

## Run

Use Node.js 22.18+ for development and the standalone `serve.mts` launcher. Run these commands from the repository root.

```sh
npm ci --prefix console
export JAGENT_SERVER_URL='https://agent.example.com'
npm --prefix console run dev
```

Open `http://127.0.0.1:5175` and [create an account or sign in](../docs/guides/access.md#first-access-without-a-desktop-runner). Vite forwards `/api` and the login cookie to `JAGENT_SERVER_URL`. Model credentials belong on the Harness. Direct npm commands skip the repository’s `.env.local`. The launcher reads it.

For using the UI, see [Projects](../docs/guides/projects.md), [Personal Agents](../docs/guides/agents.md), and [Configuration](../docs/guides/configuration.md).

## Build and host

Run `npm test --prefix console` to check Vue templates and TypeScript types and run the chat, project and wiki tests.

For a release, extract the Console ZIP, set `JAGENT_SERVER_URL`, and run `node serve.mts` in the extracted directory. Its static files are under `dist/`; `/version.json` reports the version and revision of this UI build. Set `JAGENT_CONSOLE_HOST` and `JAGENT_CONSOLE_PORT` for your listener.

To build from source:

```sh
npm run build --prefix console
```

Deploy the entire `console/dist/` directory to a static web host. The login screen loads first. The browser fetches the workspace scripts and styles after sign-in, so serve the matching `assets/` files alongside `index.html`. If a deployment replaces these files during sign-in, reload the page to get the new build.

Keep `/visualization.html` alongside `index.html` to support [interactive charts](../docs/guides/agents.md#interactive-charts). It bundles Observable Plot and D3 locally. If your host sets a Content Security Policy, allow the Console to frame this file and preserve its separate policy. It allows inline scripts and styles inside the renderer and blocks external resource loads. Keep the main Console's script policy strict.

Configure that host to forward `/api/` to your Harness server, with SSE buffering disabled and a suitable long request timeout. Keep the frontend and API under the same origin. Do not inject a shared Authorization header. Preserve cookies and the original Host. For HTTPS termination, set the [forwarded scheme at the ingress](../docs/guides/access.md#remote-harness-and-frontend-local-runner). The UI uses relative API paths, so no build-time server URL is embedded in the bundle.

For a local preview of the built files:

```sh
export JAGENT_SERVER_URL='https://agent.example.com'
npm --prefix console run preview
```

Vite dev and preview bind to loopback by default. Use `-- --host 0.0.0.0` only when intentionally exposing them on another interface. Use HTTPS for remote access. **Settings → Login Sessions** manages sign-ins. **My Devices** pairs and revokes execution devices. See [personal access](../docs/guides/access.md).

## Other frontends

A desktop application or another interface can use the same [server APIs](../protocol/README.md). Create a session for the project and send messages to `POST /api/v1/chat`. The server selects execution from the project configuration; the frontend displays the streamed events. `/api/v1/device/chat` is reserved for authenticated Runners advancing claimed work. Neither frontend hosting nor its programming language changes where tools execute.
