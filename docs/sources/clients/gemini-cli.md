---
title: Gemini CLI
menuTitle: Gemini CLI
description: Set up the Grafana MCP server for the Google Gemini CLI.
keywords:
  - Gemini
  - Google
  - MCP
  - client
weight: 6
aliases:
  - /docs/grafana-cloud/machine-learning/mcp/clients/gemini-cli/
---

# Gemini CLI

This guide helps you set up the `mcp-grafana` server for the Google Gemini CLI.

## Before you begin

- Gemini CLI installed (`npm install -g @google/gemini-cli`)
- Grafana 9.0 or later with a service account token
- `mcp-grafana` binary in your PATH

## Configuration

Gemini CLI stores MCP configuration in `~/.gemini/settings.json`.

### Manual configuration

Create or edit `~/.gemini/settings.json`:

```json
{
  "mcpServers": {
    "grafana": {
      "command": "mcp-grafana",
      "args": [],
      "env": {
        "GRAFANA_URL": "http://localhost:3000",
        "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<SERVICE_ACCOUNT_TOKEN>"
      }
    }
  }
}
```

### CLI commands

Manage configured servers with the `gemini mcp` commands:

```bash
# List configured servers
gemini mcp list

# Remove a server
gemini mcp remove grafana
```

## Docker configuration

To run the server in Docker, use this configuration. The `-t stdio` argument overrides the image's default SSE transport:

```json
{
  "mcpServers": {
    "grafana": {
      "command": "docker",
      "args": [
        "run",
        "--rm",
        "-i",
        "--add-host",
        "host.docker.internal:host-gateway",
        "-e",
        "GRAFANA_URL",
        "-e",
        "GRAFANA_SERVICE_ACCOUNT_TOKEN",
        "grafana/mcp-grafana",
        "-t",
        "stdio"
      ],
      "env": {
        "GRAFANA_URL": "http://host.docker.internal:3000",
        "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<SERVICE_ACCOUNT_TOKEN>"
      }
    }
  }
}
```

The `--add-host` arguments map `host.docker.internal` to your machine on Linux with Docker Engine. Drop them if you use Docker Desktop or connect to a remote Grafana instance.

## Debug mode

Add `--debug` to `args` to log HTTP requests and responses between the server and Grafana:

```json
{
  "mcpServers": {
    "grafana": {
      "command": "mcp-grafana",
      "args": ["--debug"],
      "env": {
        "GRAFANA_URL": "http://localhost:3000",
        "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<SERVICE_ACCOUNT_TOKEN>"
      }
    }
  }
}
```

## Verify configuration

To check that Gemini CLI can use the server:

1. Start Gemini CLI:
   ```bash
   gemini
   ```
2. Run `/mcp` to see available tools
3. Ask: "List my Grafana dashboards"

## SSE transport (remote server)

For HTTP-based connection:

1. Start `mcp-grafana` as an HTTP server:

   ```bash
   export GRAFANA_URL="http://localhost:3000"
   export GRAFANA_SERVICE_ACCOUNT_TOKEN="<SERVICE_ACCOUNT_TOKEN>"
   mcp-grafana --transport sse --address localhost:8000
   ```

2. Configure in `settings.json`:
   ```json
   {
     "mcpServers": {
       "grafana": {
         "httpUrl": "http://localhost:8000/sse"
       }
     }
   }
   ```

## Read-only mode

Add `--disable-write` to `args` to block every write operation, so the assistant can read from Grafana but not change it:

```json
{
  "mcpServers": {
    "grafana": {
      "command": "mcp-grafana",
      "args": ["--disable-write"],
      "env": {
        "GRAFANA_URL": "http://localhost:3000",
        "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<SERVICE_ACCOUNT_TOKEN>"
      }
    }
  }
}
```

## Troubleshooting

Try these fixes for common problems:

**Tools not appearing:**

- Run `/mcp` in Gemini CLI to check registered tools
- Verify `settings.json` syntax
- Check binary path: `which mcp-grafana`

**Connection errors:**

- Verify `GRAFANA_URL` is reachable
- Check token permissions in Grafana

## Next steps

- [Set up](../../set-up/) for other install options.
- [Configure authentication](../../configure/authentication/) for Grafana credentials.
