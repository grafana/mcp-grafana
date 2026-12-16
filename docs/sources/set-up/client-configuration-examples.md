---
title: Client configuration examples
menuTitle: Client configuration examples
description: Copy-paste MCP client configuration for uvx, the binary, Docker, remote servers, debug mode, and client TLS.
keywords:
  - MCP
  - configuration
  - Claude
  - Docker
weight: 5
aliases:
  - /docs/grafana-cloud/machine-learning/mcp/set-up/client-configuration-examples/
---

# Client configuration examples

This page collects MCP client configuration blocks for the open source Grafana MCP server. Most clients use the `mcpServers` format shown here. For client-specific file locations and formats, refer to [Clients](../../clients/).

## What you'll achieve

You can copy a working server block for uvx, the binary, or Docker, connect to a remote server, and add debug mode or client TLS.

## Before you begin

- Install `mcp-grafana` using one of the methods in [Set up](../).
- Create a service account token with the permissions your tools need. Refer to [Authentication](../../configure/authentication/).

## Add the server to your client

Each block runs the server locally over stdio. For Grafana Cloud, set `GRAFANA_URL` to your instance URL, for example, `https://myinstance.grafana.net`.

### uvx

If you have `uv` installed:

```json
{
  "mcpServers": {
    "grafana": {
      "command": "uvx",
      "args": ["mcp-grafana"],
      "env": {
        "GRAFANA_URL": "http://localhost:3000",
        "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<SERVICE_ACCOUNT_TOKEN>"
      }
    }
  }
}
```

### Binary

If `mcp-grafana` is in your `$PATH`:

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

If your client reports `spawn mcp-grafana ENOENT`, set `command` to the full path of the binary.

### Docker

The Docker image defaults to SSE, so pass `-t stdio` to override it, and `-i` to keep stdin open.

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
        "host.docker.internal=host-gateway",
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

Inside the container, `localhost` refers to the container itself, so the example uses `host.docker.internal` to reach Grafana on your machine. Docker Desktop resolves this hostname automatically, and `--add-host` maps it on Linux with Docker Engine. If Grafana runs elsewhere, use its URL and drop the `--add-host` arguments.

## Add optional environment variables

Add these to the `env` block of any example:

- `GRAFANA_USERNAME` and `GRAFANA_PASSWORD`: basic auth instead of a token. Refer to [Authentication](../../configure/authentication/).
- `GRAFANA_ORG_ID`: the numeric organization ID to use. Refer to [Multi-organization and headers](../../configure/multi-organization-and-headers/).
- `GRAFANA_EXTRA_HEADERS`: a JSON object of extra headers to send to Grafana, also covered in [Multi-organization and headers](../../configure/multi-organization-and-headers/).

## Connect to a remote server

If the server already runs with the SSE or streamable-http transport, point your client at its URL instead of starting a process:

- SSE: `http://localhost:8000/sse`
- Streamable HTTP: `http://localhost:8000/mcp`

With [server TLS](../../configure/server-tls-streamable-http/), use `https://` and the server's port, for example, `https://localhost:8443/mcp`. The `/sse` and `/mcp` endpoints aren't interchangeable, so use the client setting your editor documents for each transport. Refer to [Clients](../../clients/) for examples and to [Transports and addresses](../../configure/transports-and-addresses/) for the server side.

## Enable debug mode

Add `--debug` to `args` to log HTTP requests and responses between the server and the Grafana API:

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

With Docker, add `--debug` after `"-t", "stdio"` in `args`.

## Connect to Grafana with client TLS

If Grafana requires mTLS or a custom CA, pass the certificate flags in `args`. For what each flag does, refer to [Client TLS (Grafana connection)](../../configure/client-tls-grafana-connection/).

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

With Docker, mount the certificates and pass the paths inside the container:

```json
{
  "mcpServers": {
    "grafana": {
      "command": "docker",
      "args": [
        "run",
        "--rm",
        "-i",
        "-v",
        "/path/to/certs:/certs:ro",
        "-e",
        "GRAFANA_URL",
        "-e",
        "GRAFANA_SERVICE_ACCOUNT_TOKEN",
        "grafana/mcp-grafana",
        "-t",
        "stdio",
        "--tls-cert-file",
        "/certs/client.crt",
        "--tls-key-file",
        "/certs/client.key",
        "--tls-ca-file",
        "/certs/ca.crt"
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

- [Enable and disable tools](../../configure/enable-and-disable-tools/)
- [Health check endpoint](../../configure/health-check-endpoint/)
- [Troubleshooting](../../troubleshooting/)
