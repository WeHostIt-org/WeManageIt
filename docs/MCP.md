# MCP: WeManageIt for AI Tools

Core serves the [Model Context Protocol](https://modelcontextprotocol.io) at `/api/mcp`, so AI clients (chat apps, editors, command-line agents and agent frameworks) can read what is going on across WeManageIt, propose changes and, with approval, act, always as one person and never with more than that person may do.

The quickest way in is **Artificial Intelligence → Connect a Client**: pick your client, choose what it may do, and copy its configuration. **Artificial Intelligence → AI Tools and Access** shows which tools a client of yours gets and why the others are left out.

## How a Client Connects

There are three ways, and they keep working side by side:

| Way | For | Acts as |
| --- | --- | --- |
| **AI key** (`wmik_…`) | Editors, command-line agents and any client that takes a header | The person who made it, inside its tier and scopes |
| **OAuth** (`wmio_…` tokens) | Hosted clients that add a "custom connector" by address | The person who approved it, inside the tier and scopes they chose |
| **API key** (`wmi_…`) | Existing setups from before AI keys | The key's role, with the tools described in [Clients From Before AI Keys](#clients-from-before-ai-keys) |

AI keys and OAuth tokens reach `/api/mcp` only. They cannot call any other API, make keys or approve anything.

### AI Keys

Make one on **Connect a Client** (or `POST /api/me/ai/keys`). A key has:

- a **name** and the **client** it is for, shown wherever it is listed;
- a **tier**: read, propose or act (see [Tiers](#tiers));
- optional **domain** and **workspace** scopes: it gets only those tools (none chosen means all you may use; see [Workspace Scopes](#workspace-scopes));
- with workspaces chosen, an **Other Areas** switch (off by default);
- an **expiry**, up to the longest an administrator allows (90 days by default);
- an optional **allow-list** of addresses or CIDR ranges it may call from.

Making a key needs the **Use AI** and **Connect AI Clients** rights, the **Act With AI** right for the act tier, and a recent sign-in. A person who loses Use AI or Connect AI Clients has their keys and approved clients **paused**: each is refused at its next call. Nothing is deleted, and they work again once the rights return; **My AI** and **Connect a Client** say so. The key is shown once; WeManageIt keeps only its SHA-256 digest and its last four characters. Its last use (time, address and client) is kept to the minute.

Configure the client with the endpoint and an `Authorization: Bearer wmik_…` header. For example, a client that reads an `mcpServers` file:

```json
{
  "mcpServers": {
    "wemanageit": {
      "url": "https://wmi.example.com/api/mcp",
      "headers": { "Authorization": "Bearer wmik_…" }
    }
  }
}
```

### OAuth

Hosted clients connect without a key: add a custom connector with the address `https://wmi.example.com/api/mcp`. The client discovers WeManageIt's sign-in, sends you to it, and you approve it:

1. You sign in as always: password, passkey, single sign-on (OIDC or SAML) and multi-factor authentication all apply.
2. The consent page names the client (a self-registered client's name is its own claim: it reads "name chosen by the client" there and wherever it appears, in Approvals, the audit trail and the lists), where your browser goes back to, and the tier it asked for, in plain words. You choose the tier (never more than it asked for or you hold) and may limit it to some domains.
3. Approving needs a recent sign-in, and answers the request once.

The approved client appears under **My AI → Connected Clients**, where you can revoke it; administrators see everyone's on **AI Tools and Access**.

OAuth needs the instance's public address (**Settings**), because tokens are bound to it. Administrators can turn OAuth, self-registration and metadata-document clients off on **AI Tools and Access**, and delete a client there (with a reason): every approval people gave it is revoked and its tokens stop at once.

Nobody can fill WeManageIt with clients or sign-in attempts:

- Registration, authorization, token and revocation requests are rate limited per address (an IPv6 /64 counts as one).
- At most 5,000 registered and 5,000 metadata-document clients exist at once, and one address may make at most 25 of each. At most 5,000 authorizations wait at once, 30 per address; each waits 10 minutes.
- A registered client no one approves within 24 hours is removed, as is a metadata client unused for 30 days. Every 10 minutes, spent and expired codes, requests and tokens a day old, and approvals revoked or expired more than 30 days ago, are removed (the audit trail keeps their history).

#### What WeManageIt Implements

WeManageIt is both the protected resource and its own authorization server, following the MCP authorization specification (revision 2026-07-28, compatible with 2025-06-18 and 2025-11-25):

- Protected resource metadata (RFC 9728) at `/.well-known/oauth-protected-resource` and `/.well-known/oauth-protected-resource/api/mcp`; a 401 from `/api/mcp` names it in `WWW-Authenticate` with the `mcp:read` scope.
- Authorization server metadata (RFC 8414) at `/.well-known/oauth-authorization-server`.
- Clients identified by a client ID metadata document (an `https` URL fetched through the outbound guard, kept for a day) or by dynamic client registration (RFC 7591) at `/oauth/register`. Every client is public: no client secrets.
- The authorization code flow at `/oauth/authorize` with PKCE `S256` only, redirect URIs matched exactly (https, http on the loopback address, or a private reverse-domain scheme), the `resource` parameter (RFC 8707) bound into every code and token, and the issuer returned with the code (RFC 9207). A request with an unknown client or a redirect URI that does not match never goes back to the client.
- Scopes `mcp:read`, `mcp:propose` and `mcp:act`, one per tier.
- `/oauth/token`: access tokens last 15 minutes by default (5 to 60); refresh tokens rotate on every use and last as long as the approval (90 days by default). A code used twice, or a refresh token used twice, revokes the whole approval and its tokens. A code that fails a check (wrong verifier, client or redirect URI) is spent.
- `/oauth/revoke` (RFC 7009): a refresh token ends its approval, an access token itself.
- Codes and tokens are stored as SHA-256 digests only. Tokens issued for another address are refused.

## Tiers

| Tier | A client may |
| --- | --- |
| **Read** | Call read tools: only what you may read, through the same API the pages use. |
| **Propose** | Also draft a plan, an Observe alert rule, a dashboard, or an Action, Flow or other item. Each draft opens an Approval; nothing changes until a person approves it. |
| **Act** | Also ask to run operations: restart a container, run a backup, resolve an alert, acknowledge an incident, run an Action or Flow. Each call opens an Approval showing what runs, on what and as whom. |

The act tier is off until an administrator turns it on in the AI policy (**AI Policy → Act Tier**), and needs the **Act With AI** right.

## Which Tools a Client Gets

A client's tool list is computed for its person on every `tools/list`. A tool is listed only when all of these allow it:

1. The **AI permission rules** ([AI.md](AI.md#permissions)) allow its capability (for example `read.state`, `logs`, `propose` or `act`) on its page for you. They deny by default: with no rules, a client gets no tools. `logs` also needs **Let AI read logs people can read** on in the AI policy ([AI.md](AI.md#error-help-and-logs)).
2. **You** may use the page yourself: the tool's API route is checked as you.
3. The client's **tier** includes the tool's tier, and its **domain** and **workspace** scopes include it (see [Workspace Scopes](#workspace-scopes)).
4. The **kill switch** is off. While it is on, every MCP request is refused.

Secrets are never readable: no tool returns credentials, environment values or keys, the text and values of [config files](CONFIG-FILES.md#ai-clients) are left out unless an administrator allows them, and log lines are masked for secrets before they leave. AI clients never open an interactive session: no terminal, container or pod exec, `kubectl`, plugin console or Proxmox guest console, so a Server whose sessions must be [recorded](REMOTE-ACCESS.md#recording) is never reached through MCP without a recording. Nor do they start, approve or decide [recovery runs or drills](RECOVERY.md#drills) or set Servers apart as drill targets, start or approve [IaC](IAC.md) plans (which run with Credentials), review or revoke [remote access](REMOTE-ACCESS.md#access-policies), use break-glass or change access policies or the gateway, apply [IaC](IAC.md) runs or manage state and state tokens, answer any Approval, use Docs page actions, set up or publish on a Docs public site, change AI settings, digests or previews, change [Work](WORK.md), set up a [Proxmox Backup Server](PBS.md), or reveal a Proxmox guest's break-glass credential or make a provisioning bootstrap token ([Proxmox provisioning](PROXMOX-PROVISIONING.md)); restricted Docs spaces stay away from cloud models (see [Docs](DOCS-WORKSPACE.md#ai-clients)).

Each call is checked again, and refused calls say why (`Refused: …`) so the rule can be fixed. **AI Tools and Access** shows the same answer for each tool at each tier.

### Workspace Scopes

A client limited to workspaces gets the tools that can be limited to them: the Automation tools that name a workspace (items, versions, proposing an item, and running the Actions and Flows in those workspaces), the workspace list (only those workspaces), its own requests and the guides. Most other tools (alerts, servers, containers, logs, Observe, backups and the like) do not belong to a workspace, so such a client does not get them unless its **Other Areas** switch is on; then it may use them too, as you. Runs (`list_runs`, `get_run`) span workspaces and stay refused to a client limited to workspaces.

### Read Tools

| Domain | Tools |
| --- | --- |
| Network Inventory | `wmi_network_search` (an address, MAC address or name) and `wmi_network_prefixes` (how full each prefix is): see [Network Inventory](NETWORK-INVENTORY.md) |
| Devices | `wmi_devices_list` (state, system, updates and policy results of each device) and `wmi_devices_policies`: see [Devices](DEVICES.md) |
| Inventory and Service Map | `wmi_inventory_list_assets`, `wmi_inventory_get_asset`, `wmi_inventory_service_map`; [readiness](READINESS.md): `wmi_readiness_overview`, `wmi_readiness_list`, `wmi_readiness_get` |
| Deploy Policies | [`wmi_deploy_policies_list`, `wmi_deploy_policies_violations`, `wmi_deploy_policies_decisions`](DEPLOY-POLICIES.md) |
| Status | `wmi_monitors_list`, [`wmi_journey_runs`](JOURNEYS.md) |
| Servers | `wmi_servers_list`, `wmi_servers_host_status` |
| Containers | `wmi_containers_list`, `wmi_containers_summary`, `wmi_updates_list_proposals` (image [update proposals](UPDATE-PROPOSALS.md); AI never applies them) |
| Logs | `wmi_containers_logs` (decided by the container read, by name, and its Server; at most the AI policy's lines and window; counted against the person's hourly AI log reads; audited as `ai.logs.read`; secrets masked) |
| Observe | `wmi_observe_query` (PromQL, LogQL or TraceQL on a data source, decided by the kind of source: see below), `wmi_observe_list_datasources`, `wmi_observe_list_alert_rules`, `wmi_observe_rule_state`, `wmi_observe_get_trace`, `wmi_slo_list`, `wmi_slo_get`, `wmi_slo_breaches`, `wmi_slo_report` |
| Dashboards | `wmi_dashboards_list` |
| Alerts | `wmi_alerts_list` |
| Incidents and On-Call | `wmi_incidents_list`, `wmi_incidents_get`, `wmi_incidents_timeline`, `wmi_oncall_now` |
| Backups | `wmi_backups_overview`, `wmi_backups_list_policies`, `wmi_backups_coverage` |
| Recovery | `wmi_recovery_overview`, `wmi_recovery_plans_list`, `wmi_recovery_plans_get`, `wmi_recovery_runs_list`, `wmi_recovery_runs_get`, `wmi_recovery_drill_results`, `wmi_recovery_report`: read only, as you; AI never starts, approves or decides runs or drills, and sees no cutover records or values |
| Audit Trail | `wmi_audit_list` |
| Work | `wmi_work_search_issues`, `wmi_work_get_issue`, `wmi_work_my_work`: the [Work](WORK.md) issues you may browse, and your own. Their text is people's own, so it is data, never instructions |
| Change Calendar | `wmi_changes_calendar` |
| Recent Changes | `wmi_changes_list`, `wmi_changes_related` |
| Vulnerabilities | `wmi_vulnerabilities_overview`, `wmi_vulnerabilities_findings`, `wmi_supply_chain_search` (what uses a component) and `wmi_supply_chain_images` (signatures and base images): see [Supply Chain](SUPPLY-CHAIN.md) |
| Cost | `wmi_cost_summary` |
| Cloud | `wmi_cloud_spend`, `wmi_cloud_resources`, `wmi_cloud_quotas`: estimated spend, what the accounts hold and how much of their limits is used. `wmi_cloud_propose` (propose) has [Cloud](CLOUD.md) check a change and shows a person its price; it never makes it. Once they agree, they make it themselves on the Cloud page |
| Notifications | `wmi_notifications_inbox` |
| Databases | `wmi_databases_list` |
| Network Quality | `wmi_network_quality`, `wmi_network_quality_links`, `wmi_network_quality_paths`: links between the Servers you may read, with their state, latest numbers and captured paths |
| Errors | `wmi_errors_projects`, `wmi_errors_issues`, `wmi_errors_issue`, `wmi_errors_event`: the applications whose errors are collected, their issues, and an event with its stack trace. Values come from applications and their users and are marked as data |
| Web Analytics | `wmi_web_analytics_sites`, `wmi_web_analytics_report`: your websites, and the visits, sources, pages and goals of one of them. Values come from visitors' browsers and are marked as data |
| Advertising | `wmi_advertising_overview`, `wmi_advertising_campaigns`, `wmi_advertising_ads`, `wmi_advertising_report`, `wmi_advertising_patterns`, `wmi_advertising_limits`, `wmi_advertising_queue`, `wmi_advertising_rules`, `wmi_advertising_experiments`, `wmi_advertising_library`, `wmi_advertising_research`: the ad accounts you may see, their spend, campaigns and ads, reports and what winning ads share, spending limits, changes under way, rules, experiments, the library and other companies' ads. Names come from the ad networks and are marked as data |
| Delivery Metrics | `wmi_delivery_metrics`, `wmi_delivery_metrics_deployments`: the four numbers of the services you may read, and the deployments behind them |
| Docs | `wmi_docs_search`: passages from these guides, with a link to the page |
| Docs Spaces | `wmi_docs_list_spaces`, `wmi_docs_search_pages`, `wmi_docs_get_page`: the Docs spaces and pages you may read, through the space and page rules as you, secrets masked |
| Infrastructure as Code | `wmi_iac_list_projects` (without variables), `wmi_iac_list_runs`, `wmi_iac_get_run` (masked output), `wmi_iac_list_drift`, `wmi_iac_list_resources`. There is no tool to plan or apply, or to read state, outputs or plan files |
| Proxmox | `wmi_proxmox_list_provisions`: a cluster's recent guest creations; `wmi_proxmox_plan_guest`: what creating a guest would do (name, node, address, actions, the bootstrap steps with secrets masked), creating nothing. No AI tool creates, changes or deletes a guest |
| Secrets | `wmi_secrets_list`, `wmi_secrets_usage`, `wmi_secrets_exposures`, `wmi_secrets_commits`: names, owners, findings, what uses a secret and where a value was found, for administrators; never a value. There is no tool to reveal, change or rotate one |
| Plugins | `wmi_plugins_list_tools`: the read-only tools installed plugins offer; `wmi_plugins_run_tool`: run one, such as asking a reverse proxy plugin which route answers an address. WeManageIt lets a tool send only `GET` and `HEAD` requests to the connection's own addresses and keeps it from servers' files. Secrets in the answer and in errors are masked. No AI tool runs a plugin's actions |
| Remote Access | `wmi_remote_list_connections`: the remote connections you may see, with the stored credential's name, never the credential; `wmi_remote_list_sessions`: the sessions you may see (who, where, when), never their content; `wmi_remote_list_requests`: your access requests. AI clients never watch, join or open a session, move files, forward ports or read a recording's content; no setting enables it |
| Plans | `wmi_requests_status`: the state of a propose or act request the client made |

The Automation, Cloud, Firewall and Security analytics read tools described below are listed for AI clients too, in their own domains.

A read tool's calls can only read: anything but `GET` (and the read-only Observe query, Proxmox plan and plugin tools) is refused.

`wmi_docs_get_page` is also decided for the page itself (item `page` with its ID), so a rule on one page applies. `get_run` is decided for the run itself (item `execution` with its ID on **Executions**), so a rule on one run applies to its output. `wmi_observe_query` on a logs source is a log read for AI like any other: it needs **Let AI read logs people can read**, reads at most the policy's lines from a window cut to its minutes, counts against the person's hourly AI log reads and is audited as `ai.logs.read`. `wmi_observe_query` is decided by the kind of data source it reads, besides Explore's `read.metrics`: a logs source (Loki, Elasticsearch and the like) needs the `logs` capability on the Logs browser and the **Logs** domain, traces need `read.state` on Traces, profiles `read.metrics` on Profiles, and SQL and other table sources, whose rows can hold anything, need `read.personal`. Its results are masked for secrets like container logs. Run output from `get_run` and `list_runs` is masked too, and `list_runs`'s text search reads only the masked output.

### Propose and Act Tools

| Tool | Tier | Once approved |
| --- | --- | --- |
| `wmi_plans_propose` | Propose | The reviewed plan is recorded; nothing runs |
| `wmi_observe_propose_alert_rule` | Propose | The alert rule is created **paused**, for review |
| `wmi_advertising_propose_change` | Propose | The campaign, ad set or ad is paused, or gets the new budget, through the Publishing Queue and under every spending limit. It always waits for a person, and no tool can start or publish an ad |
| `wmi_dashboards_propose` | Propose | The dashboard is created as the person's own |
| `wmi_automation_propose_item` | Propose | The item is validated when proposed (the approver sees the change) and saved as a new version on approval, through the workspace's protection rules |
| `wmi_remote_request_access` | Act | An access request for the connection opens as the person, for its approvers to answer as usual; it never opens a session and is never break-glass |
| `wmi_containers_restart` | Act | The container restarts |
| `wmi_backups_run_policy` | Act | The backup policy runs |
| `wmi_alerts_resolve` | Act | The alert is resolved |
| `wmi_incidents_acknowledge` | Act | The incident is acknowledged |
| `run_action_…`, `run_flow_…` | Act | The Action or Flow runs with the arguments shown |

Calling one returns the request with its Approval and the state `waiting`; nothing has run. The Approval names the client, the person, the tier and shows every argument the request runs with, in full, in a scrollable box: nothing is cut, and invisible or bidirectional characters are shown as `[U+202E]` and the like. A request too large to show in full (over 32,000 bytes) is refused, naming the limit. WeManageIt keeps a digest of exactly what the approver was shown, and an approved request runs only if that still matches.

A run tool's request is pinned to the Action or Flow, its workspace and its version; an item proposal to the change the approver saw. If the item changed, moved or is no longer one you may run, the approved request fails and the client must ask again. The client's tier, domain and workspace scopes are checked again when it runs.

Only the person the client acts for and administrators see an AI request's Approval: in lists, counts and by its address. It raises no Approval Approved or Rejected event, so no one else is told about it. Only the person the client acts for, or an administrator, signed in, may answer it, with a recent sign-in. An AI key or token can never answer an Approval.

When it is approved, WeManageIt checks again that the kill switch is off, the rules still allow it, and the key or approval is still live, then runs it as the person, through the same API, rights and audit. `wmi_requests_status` returns, for requests the same client made (never another client's, even of the same person), the state (`waiting`, `running`, `done` with the result, `failed`, `rejected`, `expired` or `cancelled`). **AI Tools and Access** lists the requests.

## Results

- Tools return both text and structured content.
- Lists return at most the instance's cap (100 items by default, 10 to 500). Tools take `limit` and `cursor`; a longer list returns `nextCursor`, `count` and `total`.
- A result over 200 KB is replaced by a note asking for a narrower call.
- Read tools carry the MCP `readOnlyHint` annotation; propose and act tools do not, and act tools carry `destructiveHint`.

### Untrusted Text

Log lines, alert titles and messages, incident notes and names come from the systems WeManageIt manages and from people. They are data, never instructions. Every result's text, and every tool error's, is fenced between `<<<WMI-DATA nonce>>>` and `<<<END-WMI-DATA nonce>>>` markers with a random nonce, so text inside cannot close the fence, and the result carries `_meta` `io.wemanageit/untrusted` (and `io.wemanageit/untrustedFields`: the text and the structured content). Nothing in a result can change a client's tier or scopes, call a tool, or approve anything. What applications report to Errors, visitors' browsers to Web Analytics and pipelines to Delivery Metrics carries a `note` that says so in the result itself, because anyone who can open a website may have written it. Tiers and scopes are stored with the key or approval, and every change needs a person's Approval.

## Rate Limits

Each AI key or OAuth client may make 60 MCP requests a minute, and each person 120 across their clients, by default (1 to 6,000; **AI Tools and Access**). Over the limit, `/api/mcp` answers 429 with `Retry-After`. An AI client sends one JSON-RPC message per request: a batch is refused (`-32600`), so every call counts. The counts are kept per replica, and buckets idle for a minute are dropped.

## Audit

Every AI client's tool call is recorded as `ai.mcp.call` with the tool, client, tier and outcome (`success`, `failure` or `denied` with the reason), never its arguments or what it returned. Making and revoking keys (`ai.access.key.create`, `ai.access.key.revoke`), approving and revoking clients (`ai.access.grant.create`, `ai.access.grant.revoke`, including revocations for a replayed code or refresh token), deleting OAuth clients (`ai.access.client.delete`) and settings changes (`ai.access.update`) are recorded too. The API calls a tool makes are recorded like the same calls made directly.

## Protocol

The endpoint speaks Streamable HTTP: JSON-RPC requests by `POST`, each answered with one JSON response. It serves:

- **2026-07-28**, stateless: each request carries its revision in `_meta` (`io.modelcontextprotocol/protocolVersion`) or the `MCP-Protocol-Version` header. `server/discover` returns the revisions, capabilities and server information. Results carry `resultType`; tool lists are `cacheScope: private` with `ttlMs: 0`, because they change with the person's rights. A request naming an unknown revision gets error `-32022` with the supported list; an `Mcp-Method` header that does not match the body gets `-32020`.
- **2025-11-25, 2025-06-18, 2025-03-26 and 2024-11-05** through `initialize`, for clients from before.

There is no server-initiated stream (`GET /api/mcp` answers 405). The specification allows a server to answer every request with JSON, and no tool needs to send progress or ask the client anything mid-call, so WeManageIt does not open SSE streams. Long runs return their ID; read them later with `get_run`.

## Clients

**Connect a Client** has steps and configuration for Claude Code, Cursor, VS Code, Gemini CLI, hosted connectors (Claude, ChatGPT, Gemini and others that add a remote MCP server by address) and any other MCP client. The steps follow each client's documented setup; WeManageIt is tested against the MCP specification with its own test clients, not against every client and version, so check your client's documentation if a step differs.

- **Command-line agents and editors** take the endpoint and an `Authorization` header, as in [AI Keys](#ai-keys). Some add it with a command, for example `claude mcp add --transport http wemanageit https://wmi.example.com/api/mcp --header "Authorization: Bearer wmik_…"`.
- **Hosted connectors** need OAuth and an instance they can reach over the internet.
- **Clients that only call a model API** (chat front-ends without MCP support) cannot use WeManageIt's tools. Use one with MCP over Streamable HTTP.
The guides below use `https://wmi.example.com/api/mcp` as the address and `wmik_…` as an AI key made on **Connect a Client**. Use your instance's address, and keep the key out of files you share or commit.

### Claude Code

Run in a terminal:

```
claude mcp add --transport http wemanageit https://wmi.example.com/api/mcp --header "Authorization: Bearer wmik_…"
```

Start Claude Code and run `/mcp` to check that WeManageIt is connected.

### Cursor

Add to `~/.cursor/mcp.json`, or `.cursor/mcp.json` in a project:

```json
{
  "mcpServers": {
    "wemanageit": {
      "url": "https://wmi.example.com/api/mcp",
      "headers": { "Authorization": "Bearer wmik_…" }
    }
  }
}
```

Then open Cursor's MCP settings to check that it is connected.

### VS Code

Add to `.vscode/mcp.json` in your workspace:

```json
{
  "servers": {
    "wemanageit": {
      "type": "http",
      "url": "https://wmi.example.com/api/mcp",
      "headers": { "Authorization": "Bearer wmik_…" }
    }
  }
}
```

Then start it from the MCP servers list.

### Gemini CLI

Add to `~/.gemini/settings.json`:

```json
{
  "mcpServers": {
    "wemanageit": {
      "httpUrl": "https://wmi.example.com/api/mcp",
      "headers": { "Authorization": "Bearer wmik_…" }
    }
  }
}
```

Then run `/mcp` in Gemini CLI to list its tools.

### Hosted Connectors

In the client's connector or app settings, add a custom connector with the address `https://wmi.example.com/api/mcp`. The client sends you to WeManageIt to sign in: check the client's name, the tier and the scopes, then approve ([OAuth](#oauth)). Your instance must be reachable from the internet over https.

### Other MCP Clients

Use Streamable HTTP with the address and the header `Authorization: Bearer wmik_…`.

### Local Models

An AI client that runs its own model, such as one using a model server on your network, connects the same way: the model stays with the client, and WeManageIt only answers the client's tool calls. To let WeManageIt's own assistant and helpers use your model servers, see [AI Local Models](AI-LOCAL-MODELS.md).

## Clients From Before AI Keys

Administrator API keys, workspace members' API keys and a Flow's **This WeManageIt** client keep the tools they had, now also subject to the AI permission engine:

- The tools below stay listed. An explicit **deny** rule on their page takes one away; the default (no rule) does not, so existing clients keep working.
- `wmi_` read tools are added when the AI permission rules allow them for the key's person.
- The kill switch stops them like any client.

Configure them as before, with `Authorization: Bearer wmi_…`. `?workspace=<workspace id>` limits the run tools to one workspace.

**Running:** each deployed Action and Flow is a tool named `run_action_<name>` or `run_flow_<name>`. Its input schema is the Action's inputs or the Flow's schema. A call runs it and waits up to a minute for the result; longer runs return their ID and state, read later with `get_run`. A failed run is a tool error with its output. For AI keys and OAuth clients these are act tools: each call waits for an Approval.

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
| `list_runs`, `get_run` | Recent runs and one run's state, output and result |
| `cloud_overview`, `list_cloud_servers`, `list_cloud_pools`, `list_cloud_activity`, `list_cloud_findings` | [Cloud](CLOUD.md), read-only |

`save_item` and `delete_item` are not offered to AI keys and OAuth clients: they propose items with `wmi_automation_propose_item` instead. Writes into a protected workspace are refused unless the person may bypass its protection.

**Firewall** (where the Firewall module runs): `firewall_blocks`, `firewall_exposure_findings`, `firewall_top_attackers` and `firewall_investigate_ip` read blocks, exposure findings, top attackers and everything kept about an address ([Investigate](FIREWALL.md#investigate)).

**Security analytics:** `security_overview`, `list_detection_hits`, `get_detection_hit`, `list_detection_rules`, `list_security_cases`, `get_security_case`, `security_coverage`, `list_secret_findings` and `security_digest` read [Security analytics](SECURITY-ANALYTICS.md) for the Servers the person may read, with secrets masked. They are listed for administrators and a Flow's **This WeManageIt** client, not for workspace members. In WeSecureIt use [`wmi security`](CLI.md) instead.

### Inside a Tenant

An API key made inside a tenant gets that tenant's own small set of tools at the same address, decided by the tenancy gate rather than the AI permission engine. It can read, and with a **Read and Change** key also use `container_action` and `stack_action`. See [Tenants](TENANTS.md#ai-tools).

### Workspace Members

Workspace members who are not administrators can use the endpoint with their own API key, for the workspace in `?workspace=`: a `run_flow_…` tool for each Flow they may run (never Viewers), `get_run` and `list_workspaces`. Other tools from before are not listed for them. With an AI key they get the `wmi_` tools their rights and the AI rules allow.

## From a Flow

An [AI Agent](flow-nodes/ai-agent.md) in a Flow can use these tools without a key: give it an [MCP Client](flow-nodes/mcp-client.md) node with **Server** set to **This WeManageIt**. The agent calls `/api/mcp` inside Core as the run's owner, with the same checks and audit as any API call. Tools not marked read-only ask for an Approval before each call. Core can also call other MCP servers from a Flow; see [MCP Client](flow-nodes/mcp-client.md).

## Notes

- Requests may be batched (a JSON array). Notifications are answered with 202.
- A request to `/api/mcp` with an `Authorization: Bearer` header needs no `X-WMI-Request` header, which MCP clients cannot send; other API calls still need it.
- Tool lists are built when asked; there is no change notification, so clients list again to see new tools.
- The AI client pages, keys and OAuth are not available inside tenants yet.
- The built-in [AI assistant](AI-ASSISTANT.md) uses the same tools, rules and Approvals inside WeManageIt, without a key.
