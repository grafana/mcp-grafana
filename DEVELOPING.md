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

Releases follow a branch-based workflow with automated tagging and publishing.

### Overview

```
/draft-release minor
  → creates release/v0.11.0 branch with CHANGELOG.md update
    → opens PR for review
      → merge PR into main
        → auto-tag.yml creates v0.11.0 tag on the merge commit
          → release.yml: goreleaser builds binaries + creates GitHub Release
          → docker.yml: builds and pushes Docker images + publishes to MCP Registry
```

### Step by step

1. **Create the release branch and PR.** If you use Claude Code, run:

   ```
   /draft-release <major|minor|patch>
   ```

   This determines the next version from the latest git tag, gathers commits since the last release, generates CHANGELOG.md entries in [Keep a Changelog](https://keepachangelog.com/) format, and opens a PR.

   To do it manually:

   ```bash
   # Determine the new version from the latest tag
   git tag --list 'v*' --sort=-version:refname | head -1   # e.g. v0.10.0 → next minor is v0.11.0

   git checkout main && git pull
   git checkout -b release/v0.11.0

   # Update CHANGELOG.md with the new version's entries
   # (see existing entries for format)

   git add CHANGELOG.md
   git commit -m "docs: add CHANGELOG.md for v0.11.0 release"
   git push -u origin release/v0.11.0
   gh pr create --title "Release v0.11.0"
   ```

2. **Review the PR.** Verify the CHANGELOG entries are accurate and complete.

3. **Merge the PR.** Once merged, the `auto-tag.yml` workflow automatically creates a `v0.11.0` tag on the merge commit.

   > **Note:** The auto-tag workflow requires a GitHub App token to trigger downstream workflows. Until that is configured, you'll need to manually push the tag after merging:
   >
   > ```bash
   > git checkout main && git pull
   > git tag v0.11.0 HEAD
   > git push origin v0.11.0
   > ```

4. **Automated publishing.** The tag triggers:
   - **goreleaser** — builds binaries for Linux/macOS/Windows and creates a GitHub Release with notes extracted from CHANGELOG.md
   - **Docker** — builds and pushes `grafana/mcp-grafana:0.11.0` (+ `:latest` for stable releases) and Alpine variants
   - **MCP Registry** — publishes the updated server metadata

### The `@grafana/mcp-shell` npm package

The React shell in `ui/mcp-apps` has its own version and its own tags (`mcp-shell/v<version>`). A server release does not publish it. See "Publish the npm package" in [ui/mcp-apps/README.md](ui/mcp-apps/README.md).

### CHANGELOG format

The project uses [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) with these sections (only include sections that have entries):

- **Added** — new features (`feat` commits)
- **Fixed** — bug fixes (`fix` commits)
- **Changed** — refactors and performance improvements (`refactor`/`perf` commits)
- **Security** — security-related fixes
- **Removed** — removed features or breaking changes

Each entry should be a concise, human-readable description with a link to the PR:

```markdown
- Description of the change ([#123](https://github.com/grafana/mcp-grafana/pull/123))
```
