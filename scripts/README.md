# Run JAgentHarness

[Quick start and model settings](../README.md)

## Start locally

Use Node.js 22.18+ to run the TypeScript launcher directly. Copy `.env.example` to `.env.local` and set the model connection. Start the Harness, Console and Runner together from the application root:

| Platform | Start locally |
| --- | --- |
| macOS | Double-click `scripts/macos/start.command`. |
| Windows | Double-click `scripts/windows/start.cmd`. |
| Linux or any terminal | Run `node scripts/start.mts local`. |

To start a single service, use `node scripts/start.mts harness` or `node scripts/start.mts frontend`. Run these commands from the application root. Press Ctrl+C to stop.

## Install the global Runner from source

From the repository root, run:

```sh
cd sdk/node
npm ci
npm pack
npm install --global ./jagent-0.2.1.tgz
jagent version
```

Use the filename printed by `npm pack`. On the execution machine, connect with `jagent runner --server <url> --credentials <file>`. To uninstall, run `npm uninstall --global jagent`.

Build the [Go executable](../server/README.md#build-and-start) and [Console](../console/README.md#build-and-host) independently.
