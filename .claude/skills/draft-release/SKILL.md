---
name: draft-release
description: Prepare customer communications (What's new / What's next) for the open release-please release PR.
allowed-tools: Bash(git *), Bash(gh *), Read, Write, Edit, Glob
---

# Draft Release

release-please opens the release PR, sets the version and writes CHANGELOG.md. See "Publishing a release" in DEVELOPING.md. Do NOT create a release branch, a tag, or CHANGELOG.md entries.

Your job is the customer communications for the release that the open release PR describes.

## Step 1: Find the release

```
gh pr list --label "autorelease: pending" --json number,title,url
git tag --list 'v*' --sort=-version:refname | head -1
git log <PREV_TAG>..origin/main --no-merges --format="%H %s"
```

The PR title gives the new version. If no release PR is open, say so and stop.

## Step 2: Customer communications

For every major release, or minor release containing breaking changes, prepare customer communications:

- Use [grafana-product:whats-new](https://github.com/grafana/ai-kit/tree/main/plugins/grafana-product/skills/whats-new) for new or improved capabilities.
- Use [grafana-product:whats-next](https://github.com/grafana/ai-kit/tree/main/plugins/grafana-product/skills/whats-next) for breaking changes, deprecations, removals, or disruptive behaviour changes (e.g. renamed or removed tools, changed flags or env vars, changed tool arguments).
- If both apply, prepare separate entries. If neither applies (e.g. a patch release), skip this step and say why in the report.

Identify the required entries by inspecting the source PRs and compatibility changes, not just the commit prefixes or the CHANGELOG entry in the release PR. Reuse existing contributions where appropriate.

Read the relevant upstream skill and its required references, using `gh` to retrieve them if they are not installed. Follow their content and formatting guidance, but override their advance-notice timing: prepare the content during the release, without requiring a 2–4 week lead time or delaying the release to create one. Describe the actual release timing; do not present an already available change as upcoming.

Include affected users, exact before/after behaviour, and concrete migration instructions for breaking changes. Verify CMS metadata rather than treating an mcp-grafana version as a Grafana self-managed release version.

Do not commit the drafts.

## Step 3: Report

Print a summary:
- New version and the release PR URL
- Customer communications: draft paths and CMS submission/publication status for each required What's new / What's next entry. If submission is outstanding, name the comms owner and remaining action; a local draft alone is not a submitted contribution. If none was required, state why.
