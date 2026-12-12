# Web frontend

[Documentation](../docs/README.md) · [Quick start](../QUICK_START.md)

The frontend is independent of the Harness and runner. Host this same application on the server machine, on a client machine, or elsewhere. All API requests go to the Harness server; local tools execute in the selected runner.

## Run

Use Node.js 22.18+ for development and the standalone `serve.mts` launcher. Run these commands from the repository root.

```sh
npm ci --prefix console
export JAGENT_SERVER_URL='https://agent.example.com'
npm --prefix console run dev
```

With your authorized Runner online, use `jagent open --console http://127.0.0.1:5175` to open the page. For a local Harness use `http://127.0.0.1:18181`. The Vite proxy forwards `/api` to `JAGENT_SERVER_URL` and forwards the browser's own session cookie. Model credentials belong only to the Harness. Direct npm commands do not read the repository's `.env.local`; `node scripts/start.mts frontend` does.

For using the UI, see [Projects](../docs/guides/projects.md), [Personal Agents](../docs/guides/agents.md), and [Configuration](../docs/guides/configuration.md).

## Build and host

Run `npm test --prefix console` to check Vue templates and TypeScript types and run the chat, project and wiki tests.

For a release, extract the Console ZIP, set `JAGENT_SERVER_URL`, and run `node serve.mts` in the extracted directory. Its static files are under `dist/`; `/version.json` reports the version and revision of this UI build. Set `JAGENT_CONSOLE_HOST` and `JAGENT_CONSOLE_PORT` for your listener.

To build from source:

```sh
npm run build --prefix console
```

Deploy `console/dist/` to a static web host. Configure that host to forward `/api/` to your Harness server, with SSE buffering disabled and a suitable long request timeout. Keep the frontend and API under the same origin. Do not inject a shared Authorization header. Preserve cookies and the original Host. For HTTPS termination, set the [forwarded scheme at the ingress](../docs/guides/access.md#remote-harness-and-frontend-local-runner). The UI uses relative API paths, so no build-time server URL is embedded in the bundle.

For a local preview of the built files:

```sh
export JAGENT_SERVER_URL='https://agent.example.com'
npm --prefix console run preview
```

Vite dev and preview bind to loopback by default. Use `-- --host 0.0.0.0` only when intentionally exposing them on another interface. HTTP is accepted with a non-blocking notice; HTTPS is recommended. Browsers exchange one-time links from a Runner, an authorized browser, or an operator for independent sessions. **System Settings → Devices** adds and revokes browsers. Business pages wait for the user's mainbot Runner; sign-in survives its disconnection. See [personal access](../docs/guides/access.md).

## Other frontends

A desktop application or another interface can use the same [server APIs](../protocol/README.md). Create a session for the project and send messages to `POST /api/v1/chat`. The server selects execution from the project configuration; the frontend displays the streamed events. `/api/v1/runners/chat` is reserved for authenticated Runners advancing claimed work. Neither frontend hosting nor its programming language changes where tools execute.
