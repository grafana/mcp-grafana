---
title: Windsurf
menuTitle: Windsurf
description: Set up the Grafana MCP server for Windsurf.
keywords:
  - Windsurf
  - Codeium
  - MCP
  - client
weight: 7
aliases:
  - /docs/grafana-cloud/machine-learning/mcp/clients/windsurf/
---

# Windsurf

This guide helps you set up the `mcp-grafana` server for Windsurf.

## Before you begin

- Windsurf IDE installed
- Grafana 9.0 or later with a service account token
- `mcp-grafana` binary in your PATH

## Configuration

Configuration file location:

| OS          | Path                                              |
| :---------- | :------------------------------------------------ |
| macOS/Linux | `~/.codeium/windsurf/mcp_config.json`             |
| Windows     | `%USERPROFILE%\.codeium\windsurf\mcp_config.json` |

### Add using the UI

To add the server from the Windsurf settings:

1. Open the command palette with Cmd+Shift+P and run **Open Windsurf Settings**.
2. Scroll to Cascade section
3. Click **Add Server** or **View raw config**

### Manual configuration

Create or edit `~/.codeium/windsurf/mcp_config.json`:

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

### Docker configuration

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

To check that Windsurf can use the server:

1. Click the refresh button after adding the server
2. Open Cascade view
3. Click the hammer icon (MCP servers)
4. Check that **grafana** shows a green status
5. Ask: "List my Grafana dashboards"

## Tool limit

Windsurf limits total MCP tools to 100. If you hit the limit:

1. Go to **Windsurf Settings** > **Manage plugins**.
2. Disable unused servers
3. Toggle off individual tools you don't need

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

**Server not connecting:**

- Press refresh button in Cascade settings
- Check JSON syntax
- Verify binary exists: `which mcp-grafana`

**SSE transport (remote server):**

If you need HTTP-based connection instead of stdio:

```bash
mcp-grafana --transport streamable-http --address localhost:8000
```

Then configure with `serverUrl`:

```json
{
  "mcpServers": {
    "grafana": {
      "serverUrl": "http://localhost:8000/mcp"
    }
  }
}
```

## Next steps

- [Set up](../../set-up/) for other install options.
- [Configure authentication](../../configure/authentication/) for Grafana credentials.
