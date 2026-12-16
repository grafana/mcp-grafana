---
title: Introduction to the Grafana MCP server
menuTitle: Introduction
description: "Key concepts: Model Context Protocol, tools and capabilities, and authentication with Grafana."
keywords:
  - MCP
  - Model Context Protocol
  - tools
  - RBAC
  - Grafana
weight: 5
aliases:
  - /docs/grafana-cloud/machine-learning/mcp/introduction/
---

# Introduction to the Grafana MCP server

This article outlines what the open source [Grafana MCP server](https://github.com/grafana/mcp-grafana) is, what it can do, and how authentication and permissions work.

For Grafana Cloud's hosted MCP server, refer to [Grafana Cloud MCP server](/docs/grafana-cloud/ai-tools/mcp-servers/cloud-mcp/).

## What you'll achieve

Learn how the server fits into the Model Context Protocol ecosystem, what kinds of tools it exposes, and how Grafana RBAC applies to them.

## Before you begin

You need a Grafana instance (Grafana 9.0 or later) and an MCP-compatible client (for example, Claude Desktop, Cursor, or VS Code with Copilot).

## Model Context Protocol (MCP)

The [Model Context Protocol](https://modelcontextprotocol.io/) (MCP) is a standard way for AI assistants and LLM clients to connect to external systems. The Grafana MCP server implements MCP so your client can talk to Grafana without you writing custom integrations. The server exposes tools that map to actions in Grafana such as querying metrics and logs, searching dashboards, managing alert rules, working with incidents and OnCall, and generating deeplinks. Your AI assistant calls these tools on your behalf when you ask questions or give instructions that involve Grafana.

## Tools and capabilities

The server groups its tools by area:

- **Dashboards:** search, get summary, get panel queries, update, and patch.
- **Folders:** search and create.
- **Data sources:** list and query Prometheus, Loki, InfluxDB, ClickHouse, Snowflake, CloudWatch, AWS X-Ray, Google Cloud Logging, Azure Monitor, Elasticsearch, and Pyroscope.
- **Tempo:** trace search, metrics, trace diff, and attribute exploration.
- **Alerting:** rules and routing.
- **Incidents:** Grafana Incident.
- **OnCall:** schedules and alert groups.
- **Navigation:** deeplinks.
- **Annotations**
- **Snapshots:** list, get, create, and delete.
- **Rendering:** panel or dashboard images.
- **User info:** the current identity and the organizations it can access.

Some tool categories are disabled by default to save context window. To turn them on, refer to [Enable and disable tools](../configure/enable-and-disable-tools/).

For dashboards, use `get_dashboard_summary` and `get_dashboard_property` instead of `get_dashboard_by_uid` when you don't need the full JSON. This keeps context window use down.

## Authentication and RBAC

The server uses a Grafana [service account token](https://grafana.com/docs/grafana/latest/administration/service-accounts/#add-a-token-to-a-service-account-in-grafana) (or username and password) to call the Grafana API. Each tool requires the right Grafana RBAC permissions and scopes. For example, reading dashboards needs `dashboards:read` and a scope like `dashboards:*` or `dashboards:uid:xyz`. Creating or updating dashboards needs `dashboards:create` and `dashboards:write` and appropriate folder scopes. You can assign the built-in Editor role to the service account for broad access, or use fine-grained permissions for least-privilege. Grafana Incident uses basic roles (Viewer for read, Editor for write). For full RBAC details, refer to [Grafana RBAC](https://grafana.com/docs/grafana/latest/administration/roles-and-permissions/access-control/).

## Next steps

- [Clients](../clients/), [Set up](../set-up/), and [Configure](../configure/).
- [MCP tools reference](../reference/mcp-tools-table/) for tools, permissions, scopes, and RBAC guidance.
- [Client configuration examples](../set-up/client-configuration-examples/).
- [Guides](../guides/).
