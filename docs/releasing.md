# Releasing

[Documentation](README.md) · [Development checks](../CONTRIBUTING.md#build-and-check)

## Check release impact

Run this from the repository root with Node.js 22.18+ and a full Git checkout. CI shows the same report in the job summary on pull requests and pushes to `main`.

```sh
git fetch --tags
node scripts/check-release.mts impact
```

Each row compares the current checkout, including staged, unstaged and new unignored files, with that component’s last release. **UPDATE** shows one changed build input. **SKIP** means no runtime changes were found. **REVIEW** means a release could not be verified or the API contract changed and compatibility needs checking. The command never publishes anything.

| Component | Release baseline | What to update |
| --- | --- | --- |
| Harness | Latest GitHub release with checksums, `v<version>` | Go server and built-in resources |
| Console | Same GitHub release | Web UI, external Agent Skill and standalone server |
| Desktop | `desktop-v<version>` | Electron app, including the Console UI and Runner |
| npm Runner | Public `jagent@latest` and its `runner-v<version>` tag | npm CLI and SDK. Check pending staging before starting another release |
| TestFlight | `ios-v<version>-<build>` | iOS app, Share Extension and the shared chart renderer |

The check ignores tests, ordinary Markdown documentation and OpenAPI metadata such as a version bump. Skill instructions ship with the product and count as changes. GitHub and npm lookups use public metadata. If a service is unavailable, rerun the check when online.

### Record a Desktop or TestFlight release

After distributing a [Desktop build](../desktop/README.md#build-a-standalone-app) or successfully uploading an [iOS build](../mobile/README.md#build-from-source), run `git tag <tag> <commit>` using the format in the table and the exact commit used for that build. Run `git push origin <tag>` to make it available to CI and other checkouts.

The check uses the highest version and build number in the current branch’s history. Until the first release tag is available, the app shows **REVIEW**. These tags record delivery without starting a publishing workflow.

## Runner on npm

`sdk/node` is the `jagent` npm package. Its version is independent of the Harness version. It exports the SDK and installs the `jagent` CLI. Run `jagent version` to check the installed version. The package includes TypeScript sources, compiled JavaScript, declarations, runtime dependencies and the license. Client machines need Node.js 20 (20.19 or later) or Node.js 22.12+.

1. Set the package version and update `package-lock.json` in `sdk/node`. Run `npm ci` and `npm test` there with Node.js 22.18+. Set `JAGENT_TEST_SERVER_BINARY` to the absolute path of the packaged Harness to include the protocol integration test.
2. Run `npm publish --dry-run` to inspect the files. Run `npm pack` and test the resulting archive with `npm install -g /path/to/jagent-<version>.tgz`. A private npm registry or an operator-supplied tarball can serve an internal deployment.
3. **First public release.** Confirm the unscoped name is available, sign in to the intended npm account with publishing permissions and 2FA, then run `npm publish ./jagent-<version>.tgz --access public` from `sdk/node`. If the name is unavailable, choose a scope you own and update package references before releasing. The executable can still be called `jagent`.
4. **Subsequent releases.** In the npm package settings, configure GitHub Actions as a trusted publisher for `differentialmanifold/jagent-harness` and workflow `publish-runner.yml`. Leave **Allow npm publish** unchecked: the workflow only stages. Push a `runner-v<package-version>` tag for a new version. The workflow checks the tag, tests against the real Harness, installs the packed CLI, and stages that tarball with the `latest` tag via OIDC. The version stays private until a maintainer reviews it under **Staged Packages** on npmjs.com and clicks **Approve**, or runs `npm stage approve <stage-id>` with npm 11.15 or later. Both confirm with 2FA. [npm trusted publishing](https://docs.npmjs.com/trusted-publishers/) · [npm staged publishing](https://docs.npmjs.com/staged-publishing/)

The npm package and Desktop ship the [ripgrep manifest](../sdk/node/src/coding/ripgrep.json). To update it, pin a single `@vscode/ripgrep` release and copy each platform package's `dist.integrity` SHA-512 value without its `sha512-` prefix. Verify the archive paths and test [automatic installation](../sdk/node/README.md#search-tools) with an empty cache and no `rg` on `PATH`.

## Harness and Console releases

Set the Harness version in `server/internal/source/assets/VERSION` and the Console version and push a matching `v<version>` tag. CI builds the standalone Harness with Go, tests the Runner against the executable and builds the Console. The GitHub release contains:

- `jagent-server-<version>-<os>-<arch>.zip` for Linux, macOS and Windows on amd64 and arm64 with its source snapshot.
- `jagent-console-<version>.zip` with the static site, build identity and the standalone `serve.mts` launcher for Node.js 22.18+.
- The installable Runner tarball at its independent npm version, the external Agent Skill ZIP and checksums.

The release workflow uploads the executable directly to GitHub. npm publication follows the separate Runner tag above.
