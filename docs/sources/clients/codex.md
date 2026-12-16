---
title: Codex CLI
menuTitle: Codex CLI
description: Set up the Grafana MCP server for the OpenAI Codex CLI.
keywords:
  - Codex
  - OpenAI
  - MCP
  - client
weight: 3
aliases:
  - /docs/grafana-cloud/machine-learning/mcp/clients/codex/
---

# Codex CLI

This guide helps you set up the `mcp-grafana` server for the OpenAI Codex CLI.

## Before you begin

- Codex CLI installed (`npm install -g @openai/codex`)
- Grafana 9.0 or later with a service account token
- `mcp-grafana` binary in your PATH

## TOML format

Codex uses **TOML** configuration, not JSON. Configuration file: `~/.codex/config.toml`

## Configuration

Add the server with the Codex CLI or by editing `~/.codex/config.toml`.

### CLI setup (recommended)

Register the server with `codex mcp add`:

```bash
codex mcp add grafana -- mcp-grafana
```

Add environment variables:

```bash
codex mcp add grafana \
  --env GRAFANA_URL=http://localhost:3000 \
  --env GRAFANA_SERVICE_ACCOUNT_TOKEN=<SERVICE_ACCOUNT_TOKEN> \
  -- mcp-grafana
```

### Manual configuration

Create or edit `~/.codex/config.toml`:

```toml
[mcp_servers.grafana]
command = "mcp-grafana"
args = []
env = { GRAFANA_URL = "http://localhost:3000", GRAFANA_SERVICE_ACCOUNT_TOKEN = "<SERVICE_ACCOUNT_TOKEN>" }
```

**Note:** Use `mcp_servers` (underscore, not hyphen).

## Debug mode

Add `--debug` to `args` to log HTTP requests and responses between the server and Grafana:

```toml
[mcp_servers.grafana]
command = "mcp-grafana"
args = ["--debug"]
env = { GRAFANA_URL = "http://localhost:3000", GRAFANA_SERVICE_ACCOUNT_TOKEN = "<SERVICE_ACCOUNT_TOKEN>" }
```

## Docker setup

To run the server in Docker, use this configuration. The `-t stdio` argument overrides the image's default SSE transport:

```toml
[mcp_servers.grafana]
command = "docker"
args = ["run", "--rm", "-i", "--add-host", "host.docker.internal:host-gateway", "-e", "GRAFANA_URL", "-e", "GRAFANA_SERVICE_ACCOUNT_TOKEN", "grafana/mcp-grafana", "-t", "stdio"]
env = { GRAFANA_URL = "http://host.docker.internal:3000", GRAFANA_SERVICE_ACCOUNT_TOKEN = "<SERVICE_ACCOUNT_TOKEN>" }
```

The `--add-host` arguments map `host.docker.internal` to your machine on Linux with Docker Engine. Drop them if you use Docker Desktop or connect to a remote Grafana instance.

## Verify configuration

List the configured servers, then start Codex to test the connection:

```bash
# List configured servers
codex mcp list

# Show specific server config
codex mcp get grafana

# Start Codex and test
codex
```

Then ask: "List my Grafana dashboards"

## Timeout settings

If Grafana operations take time, increase timeout:

```toml
[mcp_servers.grafana]
command = "mcp-grafana"
args = []
env = { GRAFANA_URL = "http://localhost:3000", GRAFANA_SERVICE_ACCOUNT_TOKEN = "<SERVICE_ACCOUNT_TOKEN>" }
startup_timeout_ms = 20000
tool_timeout_ms = 120000
```

## Read-only mode

Add `--disable-write` to `args` to block every write operation, so the assistant can read from Grafana but not change it:

```toml
[mcp_servers.grafana]
command = "mcp-grafana"
args = ["--disable-write"]
env = { GRAFANA_URL = "http://localhost:3000", GRAFANA_SERVICE_ACCOUNT_TOKEN = "<SERVICE_ACCOUNT_TOKEN>" }
```

## Troubleshooting

Try these fixes for common problems:

**Server not found in Codex:**

- Verify TOML syntax (no trailing commas, use `=` not `:`)
- Check key is `mcp_servers` not `mcp-servers`
- Restart Codex after configuration changes

**Config shared across CLI and IDE:** Codex CLI and VS Code extension share `~/.codex/config.toml`. A syntax error breaks both.

**Common TOML mistakes:**

```toml
# Wrong - JSON-style
env = {"GRAFANA_URL": "http://localhost:3000"}

# Correct - TOML-style
env = { GRAFANA_URL = "http://localhost:3000" }
```

## Next steps

- [Set up](../../set-up/) for other install options.
- [Configure authentication](../../configure/authentication/) for Grafana credentials.
