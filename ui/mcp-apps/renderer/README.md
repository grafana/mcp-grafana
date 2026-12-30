# Viz renderer

The MCP App bundles `@grafana/viz-renderer/standalone` as a classic script. The npm package
provides its own React, styles and icon cache. The pnpm lockfile pins the npm tarball integrity.

The build writes the script as `dist/viz-renderer.js.gz`. Go serves it as an `application/gzip` blob.
The 4 MiB limit applies to the serialized MCP result, including base64 encoding. The App decompresses
the script once per iframe before running it inline. The URI and debug report use the SHA-256 of the
uncompressed script, so the digest identifies the JavaScript that runs.

The build copies two npm artifacts from `@grafana/viz-renderer/artifacts/` for Go to embed:

- `chart-options.json` describes the options the server accepts for each chart.
- `renderer.manifest.json` identifies the release and the chart options hash. Its JavaScript
  hash refers to the GitHub release bundle. The MCP resource URI uses the separately
  computed hash of the standalone script in `dist/viz-renderer.hash`.

The provenance workflow checks GitHub assets only. It downloads the full release for verification.

## What is checked

- The pin test checks that the npm version matches the release and compares the manifest, chart options, panel specs and icons with the release hashes.
- When `RENDERER`, the script or the lockfile changes: the `viz Renderer provenance` workflow runs
  `node scripts/renderer.mjs --verify`. It makes sure that the `commit` of `RENDERER` is the commit of the tag. For
  each file, it gets the SLSA provenance attestations from the GitHub attestations API (all pages) and verifies them
  with Sigstore. An attestation must be signed by the `grafana/dataviz/.github/workflows/release-please.yml` workflow
  on `main`, its subject must be the file, the build must have run on a GitHub-hosted runner, and it must be the build
  of that commit. A file that is the same in several releases (for example `icons.json`) has one attestation per
  build, so the commit selects the right one.
- `--bump` checks the same attestations against the commit of the tag. It also makes sure that the release is
  immutable, that the manifest has the tag version and the hash of `renderer.js`, and that `package.json` has the tag
  version.

So a pin can name only files that the dataViz release workflow built. To trust another repository or workflow, change
the constants in `scripts/renderer.mjs`.

The `viz Renderer provenance` check is not a required check, and `main` does not require a code-owner review. So do
not merge a pull request that changes `RENDERER` or `scripts/renderer.mjs` while this check is red or has not run.
A change to the trusted repository or signer in `scripts/renderer.mjs` needs a review by `grafana/dataviz-squad`.

## Upgrade

From `ui/mcp-apps`, use the same version in both commands:

```sh
pnpm add -DE @grafana/viz-renderer@<version>
node scripts/renderer.mjs --bump grafana-echarts-renderer/v<version>
```

Run `mise run build-ui` from the repository root, then run the frontend tests.
Commit the dependency, lockfile, release pin and rebuilt resources together.
To test local renderer code and metadata, install the local npm tarball.
