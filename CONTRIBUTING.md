# Contributing

## Signed commits are required

> [!IMPORTANT]
> All commits must be [signed](https://docs.github.com/en/authentication/managing-commit-signature-verification/signing-commits) (GPG, SSH, or S/MIME) to be merged into this repository. Pull requests with unsigned commits will need to be re-committed with signatures before they can be merged.

Thank you for your interest in contributing to the Azure Monitor data source for Grafana! We welcome contributions from the community.

Feel free to [browse open issues](https://github.com/grafana/grafana-azure-monitor-datasource/issues) or open a new one. For more general guidance, see [Grafana's Contributing Guide](https://github.com/grafana/grafana/blob/main/CONTRIBUTING.md).

This project adheres to the [Grafana Code of Conduct](https://github.com/grafana/grafana/blob/main/CODE_OF_CONDUCT.md). By participating, you are expected to uphold this code.

## Prerequisites

- [Git](https://git-scm.com/)
- [Go](https://golang.org/dl/) (see [go.mod](go.mod) for the minimum required version)
- [Mage](https://magefile.org/)
- [Node.js LTS](https://nodejs.org)
- [npm](https://docs.npmjs.com/downloading-and-installing-node-js-and-npm) (see [package.json](package.json) for the minimum required version)
- [Docker](https://docs.docker.com/get-docker/)

## Frontend

1. Install dependencies:

   ```shell
   npm install
   ```

2. Build plugin in development mode and watch for changes:

   ```shell
   npm run dev
   ```

3. Build plugin in production mode:

   ```shell
   npm run build
   ```

4. Run frontend tests:

   ```shell
   npm run test:ci
   ```

## Backend

1. Build the backend binaries:

   ```shell
   mage -v
   ```

## Data Source Configuration Schema

`pkg/schema/dsconfig.json` is the **single source of truth** for the data source's
configuration surface — every field a user can set, where it is stored (`root`,
`jsonData`, `secureJsonData`), its type, validation rules and UI hints. It is consumed by
provisioning tooling, documentation and automation.

The schema format is defined and documented by [`grafana/dsconfig`](https://github.com/grafana/dsconfig/tree/main/dsconfig):

- [README](https://github.com/grafana/dsconfig/tree/main/dsconfig#readme) — concepts and a worked example for each field shape (root / jsonData / secret / array / virtual), plus current gaps and limitations.
- [`schema.md`](https://github.com/grafana/dsconfig/blob/main/dsconfig/schema.md) — full property reference.
- [`schema.json`](https://github.com/grafana/dsconfig/blob/main/dsconfig/schema.json) — the JSON Schema `dsconfig.json` validates against. It is pinned via the `$schema` key at the top of our file, so editors autocomplete from it; bump that URL when you bump `github.com/grafana/dsconfig/schema` in `go.mod`.

The rest of this section covers only what is specific to this repository.

### Layout

| File in `pkg/schema/` | Description |
| --------------------- | ----------- |
| `dsconfig.json` | Source of truth — **edit this** |
| `dsconfig_test.go` | Wires the schema into the shared conformance suite; also holds `SecureKeys` |
| `*.gen.json` | Generated artifacts — **never hand-edit**; `npm run build` copies them into `dist/schema/` via `webpack.config.ts` |

### Adding a new settings option

1. **Declare the field** in `pkg/schema/dsconfig.json` under `fields`, and add its `id` to
   the appropriate `groups[].fieldRefs` entry. Field ids follow the `<target>_<key>`
   convention, e.g. `jsonData_subscriptionId`.
2. **Add the matching Go field** to `AzureMonitorDataSourceSettings` in `pkg/schema/models/settings.go` with a json tag equal
   to the schema `key`. This parity is enforced in both directions — a field in the schema
   but not the struct (or vice versa) fails the test suite. Secrets
   (`target: secureJsonData`) are the exception: they get no struct field, but their key
   must be added to `SecureKeys` in `pkg/schema/dsconfig_test.go`.
3. **Regenerate the artifacts** and commit them with your change:

   ```bash
   go generate ./pkg/schema/...
   ```

4. **Verify**:

   ```bash
   go test ./pkg/schema/...
   ```

This repo does not ship provisioning examples yet, so `settings.examples.gen.json` is
empty. To add them, set `SettingsExamples` on the `schema.PluginUnderTest` value in
`pkg/schema/dsconfig_test.go` — one worked configuration per auth type is the usual
shape. Use placeholders like `REPLACE_WITH_PASSWORD`, never real credentials.

### When the conformance suite fails

Most failures are self-explanatory from the assertion message. The three you are most
likely to hit:

- `SchemaArtifactInSync` — a `.gen.json` file has drifted. Run `go generate ./pkg/schema/...` and commit the result.
- `JSONDataMatchesStruct` / `JSONDataTypesMatchStruct` — the schema and `AzureMonitorDataSourceSettings` disagree on keys or types. Update whichever side is behind.
- `SecureValuesMatchLoadSettings` — the schema's `secureJsonData` fields and `SecureKeys` disagree.

## Local development environment

TODO: fix this, it's not true

`npm run server` starts a local Azure Monitor instance and a Grafana instance with the plugin pre-provisioned:

```shell
npm run server
```

<!-- Add any plugin-specific environment variables or version-pinning notes here. -->

## E2E tests

```shell
npm run server
npm run e2e
```

Or, to install Playwright browsers first:

```shell
npx playwright install --with-deps
npm run server
npm run e2e
```

## Release

[release-please](https://github.com/googleapis/release-please) creates releases. Don't change the version in `package.json` or edit `CHANGELOG.md` by hand.

Title each pull request as a [Conventional Commit](https://www.conventionalcommits.org/), for example `fix(resource-picker): keep advanced values and searches when the query editor re-renders`. The repository squash-merges, so the title becomes the commit subject that release-please reads. The **PR Title** check enforces the format, and the subject must start with a lowercase letter.

1. After each merge to `main`, release-please opens or updates a release pull request titled `chore(main): release X.Y.Z`. It bumps the version and adds a `CHANGELOG.md` section built from the commit subjects since the last release.
2. To publish the release, merge the release pull request. The merge creates the `vX.Y.Z` tag and the GitHub release, and publishes that version to the Grafana plugin catalog. The release also builds the bundled backend image from the tag and starts its rollout to Grafana Cloud.

The commit type sets the version bump:

- `feat` bumps the minor version.
- A breaking change bumps the major version. Mark it with `!` before the colon in the pull request title, for example `feat(logs)!: remove the legacy query type`. Pull requests merge through a merge queue, and the squash commit on `main` has only the pull request title, so a `BREAKING CHANGE:` footer in a branch commit doesn't reach release-please.
- Every other type except `chore` bumps the patch version. `chore` commits don't appear in the changelog and don't start a release.

Routine dependency updates use `chore(deps)`, so they don't start a release. Security updates use `fix(deps)`, so they start a release.

To set the release version, add a `BEGIN_COMMIT_OVERRIDE` block to the pull request description. A `Release-As` footer in a branch commit doesn't reliably reach release-please, because GitHub builds the squash commit message at merge time and the person who merges can edit it. release-please uses the block in place of the commit message, so start the block with the title. For example, to release a routine update on its own:

```text
BEGIN_COMMIT_OVERRIDE
chore(deps): update dependency foo to v2 (#1234)

Release-As: 13.2.1
END_COMMIT_OVERRIDE
```

The block also works in the description of a merged pull request, so you can use it to correct the changelog entry of a pull request that merged without a Conventional Commit title.

To publish outside this flow, for example an emergency fix for on-premises users or a docs-only update, run the **Plugins - Publish plugin** workflow (`.github/workflows/publish.yml`) manually.
