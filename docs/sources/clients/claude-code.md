---
title: Claude Code
menuTitle: Claude Code
description: Set up the Grafana MCP server for the Claude Code CLI.
keywords:
  - Claude Code
  - Anthropic
  - MCP
  - client
weight: 5
aliases:
  - /docs/grafana-cloud/machine-learning/mcp/clients/claude-code/
---

# Claude Code

This guide helps you set up the `mcp-grafana` server for the Claude Code CLI.

## Before you begin

- Claude Code CLI installed (`npm install -g @anthropic-ai/claude-code`)
- Grafana 9.0 or later with a service account token
- `mcp-grafana` binary in your PATH

## One-command setup

Add the server with a single `claude mcp add-json` command:

```bash
claude mcp add-json "grafana" '{"command":"mcp-grafana","args":[],"env":{"GRAFANA_URL":"http://localhost:3000","GRAFANA_SERVICE_ACCOUNT_TOKEN":"<SERVICE_ACCOUNT_TOKEN>"}}'
```

## Manual configuration

Claude Code stores MCP configuration alongside other settings. Use the CLI to manage servers.

```bash
# List configured servers
claude mcp list

# Add a server
claude mcp add grafana -- mcp-grafana

# Remove a server
claude mcp remove grafana
```

## Scope options

Claude Code supports three scopes for MCP servers:

| Scope             | Description                              |
| :---------------- | :--------------------------------------- |
| `local` (default) | Available only to you in current project |
| `project`         | Shared with team via `.mcp.json` file    |
| `user`            | Available to you across all projects     |

```bash
# Add for all your projects
claude mcp add grafana --scope user -- mcp-grafana

# Add for current project only (default)
claude mcp add grafana --scope local -- mcp-grafana
```

## Full configuration with environment variables

You can also split the JSON across lines, which makes it easier to edit:

```bash
claude mcp add-json "grafana" '{
  "command": "mcp-grafana",
  "args": [],
  "env": {
    "GRAFANA_URL": "http://localhost:3000",
    "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<SERVICE_ACCOUNT_TOKEN>"
  }
}'
```

## Docker setup

To run the server in Docker, use this configuration. The `-t stdio` argument overrides the image's default SSE transport:

```bash
claude mcp add-json "grafana" '{
  "command": "docker",
  "args": ["run", "--rm", "-i", "--add-host", "host.docker.internal:host-gateway", "-e", "GRAFANA_URL", "-e", "GRAFANA_SERVICE_ACCOUNT_TOKEN", "grafana/mcp-grafana", "-t", "stdio"],
  "env": {
    "GRAFANA_URL": "http://host.docker.internal:3000",
    "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<SERVICE_ACCOUNT_TOKEN>"
  }
}'
```

The `--add-host` arguments map `host.docker.internal` to your machine on Linux with Docker Engine. Drop them if you use Docker Desktop or connect to a remote Grafana instance.

## Debug mode

Add `--debug` to `args` to log HTTP requests and responses between the server and Grafana:

```bash
claude mcp add-json "grafana" '{
  "command": "mcp-grafana",
  "args": ["--debug"],
  "env": {
    "GRAFANA_URL": "http://localhost:3000",
    "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<SERVICE_ACCOUNT_TOKEN>"
  }
}'
```

Then run Claude Code with debug output:

```bash
claude --debug
```

## Verify configuration

To check that Claude Code can use the server:

1. Start a new Claude Code session:

   ```bash
   claude
   ```

2. Ask: "List my Grafana dashboards"
3. Claude should use the Grafana MCP tools automatically

## View current configuration

To list the MCP servers Claude Code has configured:

```bash
claude mcp list --json
```

## Read-only mode

Add `--disable-write` to `args` to block every write operation, so the assistant can read from Grafana but not change it:

```bash
claude mcp add-json "grafana" '{
  "command": "mcp-grafana",
  "args": ["--disable-write"],
  "env": {
    "GRAFANA_URL": "http://localhost:3000",
    "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<SERVICE_ACCOUNT_TOKEN>"
  }
}'
```

## Troubleshooting

Try these fixes for common problems:

**Server not found:**

- Verify binary path: `which mcp-grafana`
- Use full path in configuration if needed

**Permission errors:**

- Check Grafana service account token
- Verify token has required RBAC permissions

**No Refresh or time picker on a chart in the Claude Desktop Code tab:**

- The Code tab doesn't report the `serverTools` host capability for servers in Claude Code's MCP config, so the chart hides both controls ([anthropics/claude-code#106708](https://github.com/anthropics/claude-code/issues/106708))
- Set up the server in `claude_desktop_config.json` instead, as in [Claude Desktop](../claude-desktop/)

## Next steps

- [Set up](../../set-up/) for other install options.
- [Configure authentication](../../configure/authentication/) for Grafana credentials.
