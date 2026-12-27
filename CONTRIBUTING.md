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

Run the checks relevant to your change during development. CI runs the full build on pull requests. Publication is a separate action described in [Releasing](docs/releasing.md).

## TypeScript

Use TypeScript for the Console, Runner, launchers and tests. Use `<script setup lang="ts">` for Vue components. Each package checks types as part of `npm test`. The scripts package also checks the standalone Console server and the external Agent client.

Node runs the standalone `.mts` files and tests directly. Use erasable syntax, type-only imports and explicit extensions in modules run by Node. These entry points require no TypeScript loader. The Runner package still compiles to JavaScript and declarations in `sdk/node/dist/` so the installed CLI keeps its existing Node.js support.

## Source map

| Directory | Responsibility |
| --- | --- |
| `sdk/node/` | npm CLI, Runner SDK and native coding tools |
| `server/` | Go HTTP server, model runtime, orchestration and persistence |
| `console/` | Vue frontend. Shared session and stream logic lives in `src/chat/`, project actions in `src/composables/` and views in `src/components/` |
| `desktop/` | Electron app that packages the Console and starts the embedded Desktop Runner at sign-in. [Build and integration tests](desktop/README.md#development-and-tests) |
| `mobile/ios/` | Native SwiftUI chat client. [Build and test on macOS](mobile/README.md#build-from-source) |
| `protocol/` | HTTP/JSON contract, schemas and conformance tests |
| `skills/jagent/` | Distributable external Agent Skill and client |
| `scripts/` | Cross-platform startup and release packaging |

## Where documentation belongs

Keep one explanation for each task. Other pages should link to it.

| When changing… | Update… |
| --- | --- |
| How the product fits together | [English overview](README.md) and [Chinese overview](README.zh-CN.md), including the architecture diagrams |
| First launch, model setup or startup defaults | [Quick start](QUICK_START.md), [launcher guide](scripts/README.md) and [.env.example](.env.example) as applicable |
| A Console workflow or Agent capability | The guide for that task in [the documentation index](docs/README.md) |
| Deployment, recovery or extensions | The owning component’s README, such as [Harness](server/README.md), [Console](console/README.md), [Desktop](desktop/README.md) or [Runner](sdk/node/README.md) |
| Application or Runner APIs | [Protocol](protocol/README.md), OpenAPI, JSON Schema and affected fixtures |
| External Agent integration | The [distributable Skill](skills/jagent/SKILL.md) and [API reference](skills/jagent/references/api.md). Keep them usable outside this repository |
| Release commands or artifacts | [Releasing](docs/releasing.md) |

## Document a feature with its implementation

1. **Find the user task.** Update the owning page in the same change. For a new task, add a guide under `docs/guides/` and link it from the [English](docs/README.md) and [Chinese](docs/README.zh-CN.md) indexes. Internal changes with no visible effect need no documentation edits.
2. **Walk the shortest path.** State the outcome, prerequisites, steps and observable result. Match UI labels, commands, API fields and defaults to the code. Label planned features explicitly. Remove superseded instructions and avoid hard-coded package versions in examples.
3. **Check related entry points.** Update existing `.zh-CN.md` translations with the English page. Link each translation back to its counterpart. When changing Agent behavior, also check the [built-in help](server/internal/harness/builtin/personal/skills/jagent-help/SKILL.md) and tool descriptions.
4. **Verify.** Try the changed workflow, preview diagrams and run `node --test scripts/lib/docs.test.mts` from the root with Node.js 22.18+. In the pull request, link the affected pages or explain why documentation is unchanged.

The documentation tests also run in CI through `npm test --prefix scripts`. They check local inline Markdown links, images, heading anchors, guide discovery and reciprocal translation links. For changes to device, sign-in or pairing routes, run `npm test --prefix protocol` to compare the guide with OpenAPI. Review external links, rendering, translations and workflow accuracy manually.
