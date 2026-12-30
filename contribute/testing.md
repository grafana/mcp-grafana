# Testing contributions

## Frontend validation

The UI packages share a root `pnpm-workspace.yaml` and `pnpm-lock.yaml`. Run `pnpm install --frozen-lockfile`
from the repository root to install both. Install lifecycle scripts are disabled in workspace settings.
Use `pnpm --filter @grafana/mcp-shell <command>` from the root, or run commands in the package directory.

From `ui/mcp-apps`:

```bash
pnpm install --frozen-lockfile
pnpm run lint
pnpm run typecheck
pnpm test
```

The lint command runs `oxlint` (including `no-nested-ternary`: prefer early returns, `if`/`else`, or lookup tables over nested ternary expressions). The test command runs Vitest once. Type checking and test setup fetch the pinned chart options and release manifest. The standalone Renderer comes from npm.
Network access is required. Keep the existing provenance verification and renderer fixtures.

From the repository root, run `mise run build-ui` after UI source changes and commit the resulting
`ui/*/dist` artifacts. CI rebuilds and checks for drift. This builds both `ui/mcp-apps` and
`ui/panel-viewer`. Panel-viewer has no dedicated unit test script. Its browser coverage runs through the
shared Playwright suite described below; the MCP Apps Vitest suite does not cover it.

## Frontend test conventions

When writing or reviewing frontend tests, read the
[frontend testing strategy](../.claude/skills/frontend-testing-strategy/SKILL.md) if not already loaded.
Tests live in `ui/mcp-apps/test/**/*.test.{ts,tsx}` with jsdom and Testing Library.
Use Vitest's `vi` APIs, not Jest globals. No skill read is needed merely to run existing tests.

## Reviewing MCP App changes

Unit tests run in jsdom with a mock Renderer. They do not show a layout that breaks, a control that
does not respond, or a host that refuses a call. A browser does. Approval of a PR that changes
source under `ui/mcp-apps` requires browser evidence of the changed behavior on the PR head.
A PR that changes only tests or docs there is exempt.

A dependency change counts as source when it changes the committed bundles in `ui/mcp-apps/dist`.
For a bump with no intended change of behavior, a pass of the Browser E2E Tests workflow
on the PR head is the evidence. A dependency change that leaves the bundles unchanged is exempt.

Two kinds of evidence qualify:

- **Playwright results.** Tests of the Browser E2E Tests workflow that pass on the PR head and
  use the changed behavior. See [Browser host contracts](#browser-host-contracts).
  Tests that pass but do not use the changed behavior are not evidence.
  For a visual change, look at the changed screenshots and the baseline diffs.
  A new baseline that passes is not evidence by itself.
- **A run of the App.** Where no test covers the changed behavior, add a focused Playwright test
  where practical. Otherwise, run the App with the steps below and record the result.

To run the App:

1. Check out the PR head. Both hosts below show the committed bundles in `ui/mcp-apps/dist`.
   If the Verify UI bundles check fails, the bundles do not match the source. That blocks
   approval until the author pushes rebuilt bundles. Do not review a local rebuild in their place.
2. Open the App in a host:
   - **Preview host.** From `ui/mcp-apps`, run `pnpm install --frozen-lockfile`, then `pnpm run dev`.
     Go must be on the PATH, because the host builds the Go server. Open http://127.0.0.1:5194
     and select a scenario: chart, trace, panel, error, or a visualization fixture.
     The fixtures do not query Grafana. Use a checkout whose path has no directory that starts
     with a dot. See [the browser test guide](../ui/mcp-apps/e2e/README.md#when-the-checkout-is-under-a-dot-directory).
   - **Real host.** From the repository root, run `mise run run-app [port]`. The default port is 8000.
     Connect the host to `http://localhost:<port>/mcp`. Like the other run tasks, it enables each
     source of `render_grafana_app`, `query_datasource` included. It uses the test stack of
     `mise run run-test-services`. For another local Grafana, set `GRAFANA_URL` in the shell.
     For a live instance, set `GRAFANA_URL` and `GRAFANA_SERVICE_ACCOUNT_TOKEN`.
3. Use the changed behavior. For example, pick another chart, zoom out, change the time range,
   or click Refresh.

Playwright and the preview host use the same fixture harness. The harness models one host and
does not query Grafana. They are enough for most changes. Validate in the relevant environment
when the PR changes something the harness cannot establish:

- **The contract between the App and the host.** For example, resource reads, the `_meta.ui`
  values in `tools/app.go`, tool calls from the App, host context, or messages to the chat.
  Use the real host that the change affects.
- **Behavior that depends on live Grafana data.** Use `run-app` against the test stack or
  a live instance.

Decide from the changed contract and the gaps in coverage, not from a list of files.

The review states which behavior was checked, the evidence (test names or a run of the App),
the environment, and what remains untested. A review with no browser evidence does not approve.
It can still comment on the code. An agent reviewer can use a headless browser run of the
preview host with a screenshot. The review then says so. Agent worktrees are often under
`.claude/worktrees`, where the preview host does not work. Use a checkout at another path,
as the preview host step above says.

## Visualization adapter

For chart rendering and interactions, also read the
[panel testing strategy](../.claude/skills/panel-testing-strategy/SKILL.md) if not already loaded.
Use the Renderer fixtures and setup in `ui/mcp-apps/test/` and the existing Vitest configuration.
Do not substitute Grafana core's panel-props helpers or automatic E2E server harness.
Preserve the distinction between MCP Apps unit coverage and shared browser coverage of panel-viewer.

## Server and integration

Read only "Testing" or "Linting" in [DEVELOPING.md](../DEVELOPING.md) for server validation commands.
Cloud checks require credentials. The frontend skills do not replace Go test conventions.

## Provenance

[shared-testing-source.json](../.claude/skills/shared-testing-source.json) records the original source
and hashes of these locally adapted copies. The hashes do not assert equality with upstream files.
No automated drift check consumes them. Update them when changing the local skills.
Publication of a canonical shared repository is a follow-up. Preserve the
[skill license](../.claude/skills/SHARED-TESTING-LICENSE) when distributing them.

## Browser host contracts

Chromium Playwright tests now cover both built MCP Apps and panel-viewer using
real AppBridge handshakes and resources served by the built Go binary. See the
[browser test guide](../ui/mcp-apps/e2e/README.md) for local execution, fixture
boundaries, diagnostics, and the resource-policy regression test for #1654.
The secret-free Browser E2E Tests workflow runs on pull requests.

For intentional visual changes, see [regenerating one chart or all screenshot baselines](../ui/mcp-apps/e2e/README.md#regenerate-one-chart-or-all-charts), including the Linux CI container command and verification steps.

## Daily frontend coverage

`Report Frontend Coverage to Bench` runs daily at 00:00 UTC and supports manual
runs against main. It assigns the MCP Apps unit coverage to `@grafana/dataviz-squad`
and reports with service `mcp-grafana`, suite `grafana/mcp-grafana`, and package
`@mcp-grafana/mcp-apps`. No ownership manifest is needed while one team owns the frontend.

Run locally from `ui/mcp-apps`:

```bash
pnpm test --config vitest.coverage.config.ts --coverage
```

Coverage includes app and src JavaScript/TypeScript, including untested files,
and excludes declarations. It excludes downloaded Renderer code, generated bundles,
harnesses, tests, and panel-viewer (which has no unit suite). Browser E2E result
reporting does not measure JavaScript coverage.

Publishing uses the upstream Bench action's shared `grafana-bench` Vault credentials
with job-level `id-token: write`. No repository-specific `frontend_perf_tests`
secret is needed for this destination. Credentials are fetched after tests, only
in the daily/manual workflow; pull request reporting remains secret-free.
Missing Vault access fails the job. After merging, manually run the workflow and
verify suite `grafana/mcp-grafana`, service `mcp-grafana`, package
`@mcp-grafana/mcp-apps`, and owner `@grafana/dataviz-squad` in the destination.
Local validation does not verify Vault access, remote ingestion, or dashboard
filters. Coverage artifacts are retained for 14 days.

## Flaky-test reporting preparation

CI Analysis collects GitHub Actions logs and compares job outcomes across workflow
reruns. These workflows do not need to publish Bench metrics for that analysis.
Repository registration and parser support in `grafana/ci-analysis` are still required;
these workflow changes alone do not enable dashboard reporting.

When onboarding `grafana/mcp-grafana`, configure `codeowners_path` as `CODEOWNERS`
(the file is at the repository root).

| Workflow | Job | Test steps | Output |
| --- | --- | --- | --- |
| `unit.yml` | `Test Unit` | `Run unit tests`, `Run lokiguard unit tests` | Native verbose Go output |
| `e2e.yml` | `Python E2E Tests (stdio)`, `Python E2E Tests (sse)`, `Python E2E Tests (streamable-http)` | `Run Python e2e tests` | Native pytest output with repository-relative node IDs |
| `browser-e2e.yml` | `browser` | `Run browser contract tests in the pinned browser image` | Native Playwright list output, plus separate Bench log reporting |

Before enabling per-test or team reporting, validate failed-job fixtures in
CI Analysis and implement the following upstream handling:

- Add a pytest parser for `FAILED` and `ERROR` summary entries. Strip the `::`
  test/class/parameter suffix from node IDs before matching paths to CODEOWNERS.
  Preserve the full node ID for test identification. Treat collection errors and
  dependency/service startup failures separately from failed test assertions.
- Normalize Go import paths using this repository's module paths, including the
  separate `lokiguard` module, rather than relying on a `/pkg/` directory prefix.
- Resolve Playwright paths against `ui/mcp-apps/e2e/specs` when the list reporter
  emits spec-root-relative filenames. Resolve container-absolute `/work/...`
  paths against the repository root. Confirm actual path forms from failed logs
  before applying prefixes; do not double-prefix repository-relative paths.
- Select failures from the configured test steps, not successful test filenames
  or build/setup logs. Keep job-level failure and rerun tracking when no test
  location can be resolved.

The root Go suite and lokiguard still run sequentially in one job: a root-suite
failure skips lokiguard. Browser tests have no automatic retries; flakiness signals
come from workflow reruns. Python transport jobs remain separate.
