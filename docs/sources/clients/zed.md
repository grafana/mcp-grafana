---
title: Zed
menuTitle: Zed
description: Set up the Grafana MCP server for the Zed editor.
keywords:
  - Zed
  - MCP
  - client
weight: 8
aliases:
  - /docs/grafana-cloud/machine-learning/mcp/clients/zed/
---

# Zed

This guide helps you set up the `mcp-grafana` server for the Zed editor.

## Before you begin

- Zed editor installed
- Grafana 9.0 or later with a service account token
- `mcp-grafana` binary in your PATH

## Configuration

Zed uses `context_servers` in `settings.json`, not `mcpServers`.

### Add using the UI

To add the server from the Agent Panel:

1. Open Agent Panel (Cmd+Shift+A)
2. Click Settings (gear icon)
3. Click **Add Custom Server**
4. Fill in command and args

### Manual configuration

Open Zed settings (Cmd+,) and add:

```json
{
  "context_servers": {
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

**Note:** Zed uses `context_servers`, not `mcpServers`.

## Docker configuration

To run the server in Docker, use this configuration. The `-t stdio` argument overrides the image's default SSE transport:

```json
{
  "context_servers": {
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
  "context_servers": {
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

To check that Zed can use the server:

1. Open Agent Panel settings
2. Check the indicator next to **grafana**. Green means the server is active. For any other color, hover over the indicator to read the status.
3. Open Agent Panel chat
4. Ask: "List my Grafana dashboards"

To help the model pick the right tools, mention "grafana" in your prompt.

## Tool permissions

By default, Zed asks permission for each tool call. To auto-allow:

```json
{
  "agent": {
    "always_allow_tool_actions": true
  }
}
```

Use with caution – this enables all MCP tools without confirmation.

## Read-only mode

Add `--disable-write` to `args` to block every write operation, so the assistant can read from Grafana but not change it:

```json
{
  "context_servers": {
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

**Server not starting:**

- Check the Zed logs: open the command palette with Cmd+Shift+P and run **zed: open logs**.
- Verify binary path: `which mcp-grafana`
- Restart Zed after configuration changes

**Tools not appearing:**

- Zed supports both stdio and HTTP transports
- For remote servers, use native URL syntax or `mcp-remote` shim

**Remote server (native URL syntax):**

Zed supports direct URL connections for remote MCP servers:

```json
{
  "context_servers": {
    "grafana": {
      "url": "http://localhost:8000/sse",
      "headers": {}
    }
  }
}
```

First start the server:

```bash
mcp-grafana --transport sse --address localhost:8000
```

**Remote server (mcp-remote fallback):**

Alternative using `mcp-remote` shim:

```json
{
  "context_servers": {
    "grafana": {
      "command": "npx",
      "args": ["mcp-remote", "http://localhost:8000/sse"]
    }
  }
}
```

## Next steps

- [Set up](../../set-up/) for other install options.
- [Configure authentication](../../configure/authentication/) for Grafana credentials.
