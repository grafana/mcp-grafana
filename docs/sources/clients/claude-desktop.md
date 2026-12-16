---
title: Claude Desktop
menuTitle: Claude Desktop
description: Set up the Grafana MCP server for Claude Desktop.
keywords:
  - Claude Desktop
  - MCP
  - client
weight: 1
aliases:
  - /docs/grafana-cloud/machine-learning/mcp/clients/claude-desktop/
---

# Claude Desktop

This guide helps you set up the `mcp-grafana` server for Claude Desktop.

## Before you begin

- Claude Desktop installed
- Grafana 9.0 or later with a service account token
- `mcp-grafana` binary in your PATH

## Installation

Install the server with one of these methods.

### Install the desktop extension (.mcpb)

Download `mcp-grafana_<version>.mcpb` from [GitHub Releases](https://github.com/grafana/mcp-grafana/releases) and open it with Claude Desktop. The bundle carries the server binary for every supported platform, and Claude Desktop prompts you for your Grafana URL and credentials, so you don't need to edit any configuration file. Skip the rest of this page if you install this way.

Bundles aren't code-signed, and the copy listed in Claude Desktop's extension directory may lag behind the latest release.

### Install with Go

If you have a Go toolchain, build and install the binary:

```bash
GOBIN="$HOME/go/bin" go install github.com/grafana/mcp-grafana/cmd/mcp-grafana@latest
```

### Download the binary

Get the latest release from [GitHub Releases](https://github.com/grafana/mcp-grafana/releases) and add to your PATH.

### Use Docker

No installation needed – use Docker in the configuration below.

## Configuration

Edit your Claude Desktop configuration file:

| OS      | Path                                                              |
| :------ | :---------------------------------------------------------------- |
| macOS   | `~/Library/Application Support/Claude/claude_desktop_config.json` |
| Windows | `%APPDATA%\Claude\claude_desktop_config.json`                     |
| Linux   | `~/.config/Claude/claude_desktop_config.json`                     |

### Binary configuration

If you installed the binary, add this block:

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

If you get `ENOENT`, use the full path:

```json
{
  "mcpServers": {
    "grafana": {
      "command": "/Users/yourname/go/bin/mcp-grafana",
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

Add `--debug` to args for verbose logging:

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

To check that Claude Desktop can use the server:

1. Fully quit Claude Desktop (Cmd+Q on macOS)
2. Restart Claude Desktop
3. Open a new conversation
4. Ask: "List my Grafana dashboards"

If it works, you'll see dashboard names. If not, check logs at `~/Library/Logs/Claude/mcp*.log` (macOS).

## Read-only mode

Prevent accidental modifications:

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

## TLS client certificates

For Grafana instances requiring mTLS:

```json
{
  "mcpServers": {
    "grafana": {
      "command": "mcp-grafana",
      "args": [
        "--tls-cert-file",
        "/path/to/client.crt",
        "--tls-key-file",
        "/path/to/client.key",
        "--tls-ca-file",
        "/path/to/ca.crt"
      ],
      "env": {
        "GRAFANA_URL": "https://secure-grafana.example.com",
        "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<SERVICE_ACCOUNT_TOKEN>"
      }
    }
  }
}
```

## Next steps

- [Set up](../../set-up/) for other install options (uvx, Helm).
- [Configure authentication](../../configure/authentication/) for Grafana credentials.
