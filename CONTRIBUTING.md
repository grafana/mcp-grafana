# Contributing to the Grafana MCP server

Thanks for wanting to contribute. This document covers **what belongs in this server and how to propose it**. For build, test and lint mechanics, see [DEVELOPING.md](DEVELOPING.md).

Please read the section below before writing a new tool. It will save you time, and it means we can say yes faster.

## The one thing to understand first

Every tool in the default set is sent to the model on **every request, by every user, forever**. A tool's name, description and JSON schema are spent out of a context budget that users also want to spend on their actual data.

That makes a new tool different from most contributions: it isn't free to add and then ignore. A tool nobody uses still costs everybody. This is a real, measured constraint, not a stylistic preference — CI reports the token cost of every PR, and shrinking the server is an [open request from users](https://github.com/grafana/mcp-grafana/issues/569).

So the interesting question is never only "does this work?" It's "**should everyone pay for this?**" — and there are three possible answers.

## New tools need an issue first

**Before you write a new tool, please [open a new tool proposal](https://github.com/grafana/mcp-grafana/issues/new?template=new-tool-proposal.yml) and wait for a maintainer to agree with the approach.**

We know this is friction, and we're asking for it anyway for one reason: **we would much rather say "not like this" to a three-paragraph issue than to your finished pull request.** Declining completed work is a bad outcome for everyone, and it has happened here more than once.

This applies to:

- net-new tools, and
- changes to a tool's name, or to the shape of its inputs or outputs.

It does **not** apply to (please just send a PR):

- bug fixes
- documentation
- tests
- performance and reliability work
- adding a parameter to an existing tool, where the tool's purpose doesn't change

If you have already written the code, that's fine — open the proposal anyway and link it. We'll review the idea before the diff.

## The three tiers

Not every good idea has to be in everyone's context window. The server already supports shipping a tool that costs nothing to people who don't want it, and **that is where most new tools should land**.

| Tier | How it ships | The bar | Cost to other users |
| --- | --- | --- | --- |
| **Default-on** | Registered in the default category set | Useful to *most* people using Grafana through an MCP client | Everyone pays, every request |
| **Opt-in category** | Behind `--enabled-tools` | Coherent, with a real audience | **Zero** |
| **Not in this server** | — | — | — |

The default-on bar is deliberately high, because it is the only tier that spends a shared budget. The opt-in bar is much lower: if your tool is genuinely useful to a subset of users, it can almost certainly ship as an opt-in category. That is not a consolation prize — 12 of the server's 33 categories already work this way, including `admin`, `cloudwatch`, `clickhouse`, `athena`, `snowflake`, `graphite`, `elasticsearch`, `quickwit`, `examples`, `runpanelquery`, `agento11y` and `assistant`.

Good reasons for a tool to be opt-in rather than default-on:

- it targets one datasource type that most users don't have
- it only works on Grafana Cloud, or only with a plugin installed
- it's for operators or administrators rather than everyday querying
- it's powerful enough that some users will want it off

If you're proposing something niche, **propose it as opt-in yourself**. It makes the decision much easier to say yes to.

## Prefer extending a tool over adding one

Each tool carries fixed overhead: a name, a description, and a schema, all of them permanent. An extra optional parameter on a tool that already exists carries almost none.

Before adding a tool, please check whether an existing one could answer the same question with one more argument, or whether several related operations could be a single tool with a `action`-style parameter. `alerting_manage_rules` and `alerting_manage_routing` are examples of the latter in this repo.

If two open PRs would add overlapping tools, we'd rather consolidate them before merging than ship both and deprecate one later. Searching [open pull requests](https://github.com/grafana/mcp-grafana/pulls) for your tool's area before you start is genuinely worth the two minutes — it has saved contributors here from duplicating each other's work.

## Check for an existing solution before re-implementing Grafana behavior

Before writing code that copies Grafana behavior (such as query macro expansion, interval math, or datasource formatting), check these in order:

1. **Grafana's HTTP API and datasource backends.** Does an endpoint already do the work — for example `/api/ds/query` for macro expansion and step calculation?
2. **`gcx`.** Does `gcx` already expose the operation?
3. **Code already in this repo.** Is there an existing helper that already handles it?

If one of these does the work, use it instead of re-implementing it. If none fits, note in the PR description what you checked and why it did not fit so reviewers can see the check was made.

When a local copy is still necessary (for example, when a query must be parsed before it is sent), name the upstream Grafana function it mirrors in a comment so future changes can keep them aligned.

## A note on AI-assisted contributions

These are welcome, and plenty of good contributions to this repo were written with an agent's help. Two requests:

1. **Please read and understand the diff before you send it.** We will ask questions about design decisions, and "the agent chose that" is a difficult place to review from.
2. **The tiering question above is the part an agent is least likely to get right.** An agent asked to add a feature will add a feature. Whether *everyone* should pay for it is a judgement about this project's users, and it needs a human — which is exactly why we ask for the issue first.

A PR that is easy to generate can still be expensive to review. The proposal step is how we keep that cost from landing on you as a rejection.

## Measuring the token cost

CI runs a **Token Analysis** check on every pull request, including from forks. It compares your branch against the branch you're merging into and fails above a 5% increase.

To see the numbers, open that check's run and read its summary — you'll get the baseline, the new total, the change, and a per-tool breakdown of what was added or modified. It isn't posted as a comment, so it's worth knowing where to look.

If you want the number before you push, or you're weighing two designs against each other:

```bash
mise run token-baseline   # once, on your base branch
mise run token-check      # on your branch
```

A tool's cost is almost entirely its description and its JSON schema. If your delta looks larger than you expected, that's usually where to trim — long parameter descriptions and deeply nested schemas are the expensive parts.

## Don't update CHANGELOG.md

The changelog is generated automatically when a release is cut. PRs that touch `CHANGELOG.md` cause merge conflicts for everyone else. Leave it alone — your change will be picked up at release time.

### Changelog entries

The type of your PR title decides the next version: `fix` gives a patch release, `feat` a minor one. Other types, such as `chore` and `docs`, do not appear in the changelog. A CI check rejects a title that is not a conventional commit.

A `feat`, `fix` or `perf` PR must write its own changelog entry. The PR template has an empty block for it in the description. Write the entry between the two marker lines:

```
BEGIN_COMMIT_OVERRIDE
feat(dashboard): save charts to new or existing dashboards (#1234)
feat(dashboard): retry a chart save that has invalid options (#1234)
END_COMMIT_OVERRIDE
```

- Say what the user gains, not what the code does.
- Use one line, or more than one if the PR has more than one change that a user sees.
- End each line with the PR number in parentheses. The changelog links it.
- Start each line with the same type as the PR title. The block changes the wording, not the type.
- Mark a breaking change with `!` after the type, in the title and in each line of the entry: `feat(tools)!: remove the old tool (#1234)`. The block replaces the whole commit message, so a `BREAKING CHANGE` footer is lost, and the block cannot contain one.
- Leave the block empty for other types and for a dependency update.

CI rejects a missing entry and any other block. The entry also works on a PR that is already merged: if a block there is wrong, the release workflow stops until a maintainer fixes the description.

Do not write `BEGIN_COMMIT_OVERRIDE` anywhere else in a PR description, not even in a sentence or an HTML comment. release-please reads the text after that word as the changelog entry, so CI rejects it too.

## Conventions that CI enforces

Run `mise run lint` and `mise run test-unit` before pushing. The specifics:

- **Signed commits are required.** Every commit must have a verified signature — this is [an organisation-wide Grafana policy](https://community.grafana.com/t/action-required-signed-commits-mandatory-for-all-grafana-repositories/163404). Setting this up once saves a round trip later; it is the most common reason a finished PR sits unmerged here.
- **The CLA must be signed.** It's a required check, so nothing can merge without it, however good the code is.
- **Conventional commit messages** — `feat(tools):`, `fix(loki):`, `docs:` and so on.
- **Commas inside `jsonschema` struct tags must be escaped.** There's a dedicated linter because it's easy to get wrong: `mise run lint-jsonschema-fix` will fix it for you.
- **No bare boolean sub-schemas.** An `any` or `interface{}` field makes the schema reflector emit `true`, which breaks some MCP clients outright. Tool creation panics if this happens; add the type to the reflector's `Mapper` in `tools.go`.
- **Pass `context.Context` through Grafana API client calls** — enforced by `mise run lint-openapi`.
- **Write tools must respect `--disable-write`.** Every tool is listed once in its category in `tools/catalog.go`, and its constructor says which gates apply. A tool that creates, updates or deletes anything is `write(...)`, so it disappears when the server runs read-only.
- **Query tools must respect `--disable-query`.** A tool that executes a query against a datasource is `query(...)`, so it disappears when query execution is disabled; metadata and discovery tools are `read(...)`. If the tool passes the query through unfiltered — raw SQL, InfluxQL — it can write, so it is `writeQuery(...)` and `--disable-write` removes it too.
- **New tools declare their RBAC permissions** with `mcpgrafana.RequiresPermissions(...)` on the `MustTool` call (see `tools/rbac.go` for shared groups such as `datasourceQuery`), and **need a row in the README's tool table** with the category and required scopes. The permissions column is generated: run `go test ./cmd/mcp-grafana -run TestReadmeToolPermissions -update-readme`.

The checks that must pass to merge are `license/cla`, `Test Unit`, `Test Integration`, `Lint Go`, `Lint JSON Schemas`, `docker` and `docker-alpine`. `Test Cloud` and the Python E2E suites are informational — `Test Cloud` cannot pass from a fork at all, because it needs credentials, so please don't worry about it being red.

## What you can expect from us

- **Your CI will not start on its own.** For security reasons, workflow runs on pull requests from forks require manual maintainer approval — and that applies to *every push*, not just your first. If your checks show as pending or never seem to start, you are not being ignored; it needs one of us to click. Feel free to comment if it's been a while.
- **We'll tell you the tier.** If we ask for your tool to be opt-in rather than default-on, that's a yes with a placement, not a rejection.
- **If we're going to say no, we'll try to say it on the issue, not on your PR.** That's the whole point of proposing first.

Thanks — the constraint this document describes exists because people rely on this server being fast and cheap to load, and that's worth protecting.

## Preparing a contribution

Keep each PR focused on one change. Describe the problem, resulting behavior, and validation performed.
Include regression tests with bug fixes and meaningful coverage with new functionality.
For visible UI changes, include before/after screenshots and check keyboard access, semantic HTML,
accessible names, and theme behavior. Follow the [frontend testing guide](contribute/testing.md)
when writing or reviewing UI tests. Report checks that could not run rather than claiming they passed.

Report vulnerabilities through
[Grafana's security reporting page](https://grafana.com/legal/report-a-security-issue/), not public issues.

## Signed commits

Every contributed commit must have a signature that GitHub verifies, including commits authored
with an agent. A `Signed-off-by` trailer (`git commit -s`) is not a cryptographic signature.

Set up [SSH or GPG commit signing](https://docs.github.com/en/authentication/managing-commit-signature-verification/about-commit-signature-verification)
with your own identity and register the public signing key with GitHub. Once configured:

```bash
git config --local commit.gpgsign true
git commit -m "docs: clarify contribution guidance"
```

[Check GitHub's verification status](https://docs.github.com/en/authentication/troubleshooting-commit-signature-verification/checking-your-commit-and-tag-signature-verification-status)
on every commit in the PR. Local signing alone does not guarantee GitHub verification.
If signing fails, fix the key or signing-agent setup rather than disabling signing. Preserve original
authorship when repairing signatures. Coordinate before rewriting published history. Agents must
obtain explicit approval before doing so. Do not re-sign another contributor's commits as your own.

For local SSH signature verification with `git log --show-signature`, first configure
`gpg.ssh.allowedSignersFile` with the trusted signing identity and public key. An error about a
missing allowed-signers file means local verification is not configured. It does not mean signing failed.

## Testing skill licenses

The two Markdown skills under `.claude/skills/frontend-testing-strategy/` and
`.claude/skills/panel-testing-strategy/` adapt guidance from grafana/grafana. They retain
AGPL-3.0-only, with the text in [SHARED-TESTING-LICENSE](.claude/skills/SHARED-TESTING-LICENSE).
They are development guidance, not server or UI implementation files. This exception does not replace
this repository's Apache-2.0 license. Moving these skills to a
shared repository does not itself change their license. Any relicensing requires authorization.
