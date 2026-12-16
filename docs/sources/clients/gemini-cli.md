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

```bash
# List configured servers
gemini mcp list

# Remove a server
gemini mcp remove grafana
```

## Docker configuration

```json
{
  "mcpServers": {
    "grafana": {
      "command": "docker",
      "args": [
        "run",
        "--rm",
        "-i",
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

## Debug mode

```json
{
  "mcpServers": {
    "grafana": {
      "command": "mcp-grafana",
      "args": ["-debug"],
      "env": {
        "GRAFANA_URL": "http://localhost:3000",
        "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<SERVICE_ACCOUNT_TOKEN>"
      }
    }
  }
}
```

## Verify configuration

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

## Troubleshooting

**Tools not appearing:**

- Run `/mcp` in Gemini CLI to check registered tools
- Verify `settings.json` syntax
- Check binary path: `which mcp-grafana`

**Connection errors:**

- Verify `GRAFANA_URL` is reachable
- Check token permissions in Grafana

## Read-only mode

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

## Next steps

- [Set up](../../set-up/) for other install options.
- [Configure authentication](../../configure/authentication/) for Grafana credentials.
