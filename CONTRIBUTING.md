# Development and documentation

[Project overview](README.md) · [Documentation](docs/README.md)

## Build and check

Use the tools and model configuration described in [Quick start](QUICK_START.md). Use Node.js 22.18 or later for development. The tests use local fixtures and need no live model endpoint.

Run from the repository root:

```sh
(cd server && go generate ./internal/source && go test -race ./... && go vet ./... && go build -o bin/jagent-server ./cmd/jagent-server)
export JAGENT_TEST_SERVER_BINARY="$PWD/server/bin/jagent-server"
npm ci --prefix sdk/node
npm test --prefix sdk/node
npm ci --prefix scripts
npm test --prefix scripts
npm ci --prefix protocol
npm test --prefix protocol
npm ci --prefix console
npm test --prefix console
npm run build --prefix console
npm ci --prefix desktop
npm run build --prefix desktop
npm test --prefix desktop
```

Run the checks relevant to a change during development; CI runs the full build on pull requests. Publication is a separate action described in [Releasing](docs/releasing.md).

## TypeScript

Use TypeScript for the Console, Runner, launchers and tests. Use `<script setup lang="ts">` for Vue components. Each package checks types as part of `npm test`. The scripts package also checks the standalone Console server and the external Agent client.

Node runs the standalone `.mts` files and tests directly. Use erasable syntax, type-only imports and explicit extensions in modules run by Node. These entry points require no TypeScript loader. The Runner package still compiles to JavaScript and declarations in `sdk/node/dist/` so the installed CLI keeps its existing Node.js support.

## Source map

| Directory | Responsibility |
| --- | --- |
| `sdk/node/` | npm CLI, Runner SDK and native coding tools |
| `server/` | Go HTTP server, model runtime, orchestration and persistence |
| `console/` | Vue frontend. Shared session and stream logic lives in `src/chat/`, project actions in `src/composables/` and views in `src/components/` |
| `desktop/` | Electron app that packages the Console and runs the local Coding Runner. [Build and integration tests](desktop/README.md#development-and-tests) |
| `protocol/` | HTTP/JSON contract, schemas and conformance tests |
| `skills/jagent/` | Distributable external Agent Skill and client |
| `scripts/` | Cross-platform startup and release packaging |

## Where documentation belongs

Keep one authoritative explanation for each subject; link to it from other entry points.

| Document | Owns | Does not need |
| --- | --- | --- |
| Root READMEs | Purpose, architecture, main capabilities, shortest demo and navigation | Exhaustive settings or implementation history |
| `QUICK_START.md` | First run, launchers/manual startup, demo environment settings and startup troubleshooting | Detailed feature tutorials |
| `docs/README.md` and its translation | Task-oriented directory of guides and references | Copies of those guides |
| `docs/guides/<feature>.md` | How a user achieves an outcome, where to click, what to observe | Code-level change logs or migrations |
| Component `README.md` | Deployment, extension APIs and component-specific settings | General Console feature instructions |
| `protocol/` | Application/Runner wire contracts and fixtures | Personal Agent tutorials |
| `skills/jagent/` | Installed external Agent workflow and HTTP/SDK reference | Links that require the rest of this repository |
| `docs/releasing.md` | Publication procedure and release artifacts | Day-to-day development instructions |

The standalone application is in `server/`. Put guided examples in `docs/guides/`.

## Document a feature with its implementation

1. Update the existing guide for that capability. Add a new guide only when it serves a distinct user task, and link it from the documentation index.
2. Start with the outcome and prerequisites, show the shortest useful procedure, then explain the expected result and relevant limitations. Match the actual UI labels, routes and defaults.
3. Update the owning reference when configuration or APIs change. Link there instead of copying the same table into a tutorial. Change README or Quick start only if the introduction or first-run experience changes.
4. Keep existing English/Chinese counterparts aligned. Use `name.md` and `name.zh-CN.md` with reciprocal language links; a new English-only guide can be linked from both indexes and identified as English.
5. Check relative links and heading anchors after moving files. Keep paths relative for GitHub browsing. Try changed commands where practical; documentation-only moves do not need model calls or a full application build.

Guides use English by default and start with a link back to the documentation index. Keep headings stable, use short sections, and describe current behavior rather than the sequence of past refactors. Remove superseded explanations instead of retaining multiple competing versions.
