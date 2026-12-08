# Developing mcp-grafana

## Prerequisites

- [mise](https://mise.jdx.dev/getting-started.html): run `mise install` to get the
  pinned Go, golangci-lint, Node, uv and other tools from `mise.toml`. `mise tasks`
  lists every task.
- Docker and docker-compose (for integration/E2E tests)

## Building

```bash
mise run build          # builds dist/mcp-grafana
mise run build-image    # builds Docker image
```

## Running locally

Start the test services (Grafana, Prometheus, etc.):

```bash
mise run run-test-services
```

Then run the server in your preferred transport mode:

```bash
mise run run                 # stdio mode
mise run run-sse             # SSE mode (with debug logging + metrics)
mise run run-streamable-http # Streamable HTTP mode (with debug logging + metrics)
mise run run-app [port]      # Streamable HTTP mode on a chosen port, for a review of an App change
```

### When a port is in use

The test services publish 20 ports on the host, for example 3000 for Grafana and 9090 for
Prometheus. If another process holds one of them, the services do not start. Each published
port has a variable in `docker-compose.yaml` with the name `<SERVICE>_HOST_PORT`. Set the
variable in the shell, or in a `.env` file in the repository root, which Git ignores:

```bash
GRAFANA_HOST_PORT=3001 PROMETHEUS_HOST_PORT=9091 mise run run-test-services
```

Then give the server the new address of Grafana:

```bash
GRAFANA_URL=http://localhost:3001 mise run run-streamable-http
```

The services reach each other over the compose network, so a data source in Grafana works
with any host port. The integration and E2E tests expect the default ports. Run them with
no variable set.

## Testing

```bash
mise run test-unit           # unit tests (no external deps)
mise run test-integration    # integration tests (requires docker-compose services)
mise run test-cloud          # cloud tests (requires GRAFANA_SERVICE_ACCOUNT_TOKEN)
mise run test-python-e2e     # Python E2E tests (requires docker-compose + SSE server)
```

With the Grafana and Prometheus test services running, the cardinality guardrail
can also be checked on its own:

```bash
go test -tags integration ./tools -run '^TestPrometheusCardinalityLive$' -count=1 -v
```

This test uses `GRAFANA_URL` and the same authentication as the other integration
tests (defaults to local Grafana with `admin:admin`). It discovers a multi-series
metric from the real TSDB top 10, verifies enforcement before query dispatch,
checks cached statistics and successful scoped/shadow/off queries, and injects
an unavailable metadata endpoint through a forwarding proxy while preserving
real Grafana query execution. Histogram enforcement is checked when a bucket
metric is present in the top 10. The standard Prometheus self-scrape fixture
supplies multi-series metrics; no production-sized cardinality is needed.

## Linting

```bash
mise run lint                # Go lint + JSON schema lint
```

## Publishing a release

[release-please](https://github.com/googleapis/release-please) keeps a release PR open on GitHub. Merging that PR publishes the release.

### Overview

```
merge a PR into main
  → release-please.yml opens or updates the release PR: next version + CHANGELOG.md entry
    → merge the release PR
      → release-please creates the v2.7.0 tag and a draft GitHub Release
        → release.yml: goreleaser builds binaries + sets the release notes from CHANGELOG.md, then publishes the draft
        → docker.yml: builds and pushes Docker images + publishes to MCP Registry
```

### Step by step

1. **Open the release PR.** Its title is `chore(main): release <version>`. It exists when `main` has a `feat` or `fix` commit since the last release. The commit types set the version: `fix` gives a patch, `feat` a minor, and `!` or a `BREAKING CHANGE` footer a major. To force a version, add a `Release-As: 2.8.0` footer to a commit on `main`.

   Read the version in the title before you merge. A `BREAKING CHANGE` footer makes release-please propose 3.0.0, and Go ignores a `v3` tag while the module path ends in `/v2`. If a major release is not intended, use `Release-As`.

2. **Review the changelog.** Each line is the entry that the author of a merged PR wrote in the PR description. A PR from before this rule, a dependency update and a breaking change show the PR title.
   - To change a line, edit the `BEGIN_COMMIT_OVERRIDE` block in the description of the merged PR. See "Changelog entries" in [CONTRIBUTING.md](CONTRIBUTING.md). The release PR updates on the next merge to `main`. A block must keep the commit type of the PR title. If one does not, `release-please.yml` fails and names the PR: edit its description, then re-run the workflow.
   - To add a headline paragraph, or to merge lines, edit `CHANGELOG.md` on the release PR branch just before you merge. release-please rewrites the branch when another commit lands on `main`, and the edit is lost.

3. **Prepare customer communications.** For a major release, or a release with breaking changes, run `/draft-release` in Claude Code.

4. **Merge the release PR.** release-please creates the tag and a draft GitHub Release. The release stays a draft until `release.yml` attaches every asset, because a published release in this repo is immutable. The tag triggers:
   - **goreleaser** — builds binaries for Linux/macOS/Windows, attaches them to the draft and replaces its notes with the section from CHANGELOG.md. The last step of `release.yml` publishes the release
   - **Docker** — builds and pushes `grafana/mcp-grafana:0.11.0` (+ `:latest` for stable releases) and Alpine variants
   - **MCP Registry** — publishes the updated server metadata

### The `@grafana/mcp-shell` npm package

The React shell in `ui/mcp-apps` has its own version and its own tags (`mcp-shell/v<version>`). A server release does not publish it. See "Publish the npm package" in [ui/mcp-apps/README.md](ui/mcp-apps/README.md).

### CHANGELOG format

release-please writes the entries of each merged PR, grouped by commit type: **Features** (`feat`), **Bug Fixes** (`fix`) and **Performance Improvements** (`perf`). Other types, such as `chore` and `docs`, are left out. Releases up to 2.6.0 were written by hand in [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) format.
