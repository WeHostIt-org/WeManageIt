# MCP: WeManageIt for AI Tools

Core serves the [Model Context Protocol](https://modelcontextprotocol.io) at `/api/mcp`, so AI clients such as Claude, editors and agent frameworks can run your Actions and Flows and develop workspace items. It speaks MCP 2025-06-18 over Streamable HTTP: JSON-RPC requests by POST, each answered with JSON. There is no server-initiated stream.

## Connecting

Create an API key (**Security & Access → Security → API Keys**) for the client, ideally a dedicated administrator account, and configure an HTTP MCP server:

```json
{
  "mcpServers": {
    "wemanageit": {
      "type": "http",
      "url": "https://manage.example.org/api/mcp?workspace=<workspace id>",
      "headers": { "Authorization": "Bearer wmi_…" }
    }
  }
}
```

`?workspace=` limits the run tools to one workspace; without it, every workspace's Actions and Flows are tools. The client acts with the key's role and is held to the same rules as people: production protection, versions and tests.

## Tools

**Running:** each deployed Action and Flow is a tool named `run_action_<name>` or `run_flow_<name>`. Its input schema is the Action's inputs or the Flow's schema, and its description is the item's description. A call runs it and waits up to a minute for the result. Longer runs return their ID and state; read them later with `get_run`. A failed run is a tool error with its output.

**Managing items:**

| Tool | Does |
| --- | --- |
| `list_workspaces` | Workspaces with their IDs |
| `list_items` | A workspace's items, optionally of one kind |
| `get_item` | An item's definition, in the [definitions format](DELIVERY.md#definitions) |
| `validate_item` | What saving a definition would change, without saving |
| `save_item` | Creates or updates an item and deploys it as a new version (with a message) |
| `delete_item` | Deletes an item |
| `list_versions` | An item's versions and messages |
| `list_runs`, `get_run` | Recent runs (by state or text in their output) and one run's state, output and result |
| `cloud_overview`, `list_cloud_servers`, `list_cloud_pools`, `list_cloud_activity`, `list_cloud_findings` | [Cloud](CLOUD.md), read-only: the kill switch and connections, servers (optionally by kind), pools, changes and housekeeping findings. Nothing in Cloud can be changed through MCP. |

Writes into a protected workspace are refused unless the key's user may bypass its protection. Saved items get their tests run like any deployment.

**Firewall** (where the Firewall module runs, as in the full app and WeSecureIt): read-only tools that answer with the key's user's access, through the same API the page uses. None changes anything.

| Tool | Does |
| --- | --- |
| `firewall_blocks` | Blocked addresses across sources, optionally in a range |
| `firewall_exposure_findings` | Exposure findings, optionally of one status |
| `firewall_top_attackers` | The addresses refused or blocked most in the last 1, 24 or 168 hours |
| `firewall_investigate_ip` | Everything kept about an address or range; see [Investigate](FIREWALL.md#investigate) |

### Security analytics

These tools only read [Security analytics](SECURITY-ANALYTICS.md). Each is marked read-only and calls the same API route
the pages use, as the client, so it returns what they may read: hits, Cases and findings of the Servers they can read,
with secrets masked and addresses truncated as stored. None changes, triages or closes anything.

| Tool | Returns |
| --- | --- |
| `security_overview` | Rule counts, hits in 24 hours by severity, open hits, top rules and the latest hits |
| `list_detection_hits` | Hits, newest first; filter by `rule`, `severity`, `server`, `status`, with `limit` and `before` for paging |
| `get_detection_hit` | One hit with its sample records |
| `list_detection_rules` | Rules with their state, techniques, hits and last error (audit-trail rules for administrators only) |
| `list_security_cases` | Cases the client can open; filter by `status`, `severity` and words (`q`) |
| `get_security_case` | One Case by number or ID |
| `security_coverage` | ATT&CK techniques per tactic and the rules covering them |
| `list_secret_findings` | Secret findings with the line masked; filter by `status`, `kind` and `server` |
| `security_digest` | The security digest over 7 or 30 days |

They are listed for administrators and for a Flow's **This WeManageIt** client (checked as the run's owner), not for
workspace members. The MCP endpoint is part of the full WeManageIt; in WeSecureIt use [`wmi security`](CLI.md) instead.

## From a Flow

An [AI Agent](flow-nodes/ai-agent.md) in a Flow can use these tools without an API key: give it an [MCP Client](flow-nodes/mcp-client.md) node with **Server** set to **This WeManageIt**. The agent calls `/api/mcp` inside Core as the run's owner, with the same checks and audit as any API call. The endpoint lets a Flow run's own calls through, so the owner need not be an administrator, but every tool call is checked as the owner and reaches only what they may. Tools not marked read-only (running an Action or Flow, `save_item`, `delete_item`) ask for an Approval before each call.

Core can also call other MCP servers from a Flow; see [MCP Client](flow-nodes/mcp-client.md).

## Workspace Members

Workspace members who are not administrators can use the endpoint with their own API key, for the workspace in `?workspace=`:

- a `run_flow_…` tool for each Flow they may run (Operators, Developers and workspace admins; never Viewers), checked as them like a **Run**;
- `get_run`, for the state and result of a Flow run they may read;
- `list_workspaces`.

Other tools are not listed for them, and calling one answers as an unknown tool. People in no workspace get 403.

## Notes

- Requests may be batched (a JSON array). Notifications are answered with 202.
- The endpoint takes an administrator key for every tool, or a workspace member's key for the member tools (below).
- Tool lists are built when asked (`tools/list`); there is no change notification, so clients list again to see new Actions.
