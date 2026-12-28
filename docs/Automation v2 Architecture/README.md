# Automation v2 Architecture: Flows v2 and the Builder

This folder holds the research, architecture and build plan for Automation v2 (`README.md`) and a low-fidelity Builder mock (`builder-mock.html`). Kyle's decisions are in section 9.

Written 2026-11-02. Status: **approved by Kyle on 2026-11-02** (Flows v2 on React Flow, with the build plan and MRs in section 5). **Built:** MRs 1–18 are merged on `claude/av2-integration`. [As built](#as-built) maps each MR to its user documentation.

Sources:
- n8n's public docs (docs.n8n.io, current "build / administer / deploy / connect" layout) and n8n.io/pricing, read on 2026-11-02.
- A read-only map of this repository's `main` and `integration/next-steps` branches.

File references are `path:line` and may be a line or two off.

**One gap.** n8n's Sustainable Use License page (`docs.n8n.io/sustainable-use-license/`) returned 404, so the licence notes in section 6 come from general knowledge of that licence. Check them against the `LICENSE.md` in n8n's repository before anything is published.

---

## 1. Summary

WeManageIt already has most of an n8n engine. What it lacks is the n8n *experience*.

**What it already has:**
- **Flows:** OpenFlow-based, with branches, loops, sub-Flows, per-step retry, mocks, timeouts and cache.
- **Approvals and suspend/resume.**
- **Triggers:** about 15 event Trigger kinds, plus webhooks, HTTP routes and Schedules.
- **Runtimes:** about 20, all sandboxed.
- **Durable execution** on a Postgres job queue, with remote workers.
- **Plugins** that can contribute Flow steps and event sources.
- **Secrets and audit:** a secrets vault, an audit hash chain, and an MCP server.

**What it lacks:**
1. a free-form, drag-and-connect **canvas**. Today's Flow editor is a top-down list of cards with "+" buttons;
2. a large library of **ready-made integration nodes** with typed forms, so users fill in fields rather than write code;
3. **item-based data** with drag-to-map fields and a live input/output view per node;
4. **generic credentials**, including a generic OAuth2 type;
5. **AI agent nodes**;
6. the polish around these: run a single node, pin data, a templates gallery, and Forms and Chat triggers.

**Recommendation:** don't build a separate product. Turn **Flows** into the workflow builder ("Flows v2"):
- add a canvas built on **React Flow (xyflow)**, with a graph (DAG) execution model next to today's OpenFlow model;
- add a **node catalogue** of built-in and plugin nodes with typed forms;
- add **item-based data** with per-node input and output;
- add an **Agent node** on the Claude API, whose tools are Actions, Flows, plugin steps and MCP servers.

This keeps everything WeManageIt does that n8n doesn't (Servers, Stacks, agents, Approvals, change calendar, audit) inside the same builder. That is the main way to stand out: an n8n-class builder that can also deploy Stacks, patch Servers and open Incidents.

**Size:** an MVP is roughly 9 MRs, about 10–14 weeks of focused work. Full parity on the core builder, not the 400+ third-party integrations, is about 3 more phases.

---

## 2. n8n feature inventory

Edition labels:
- **CE:** Community, free, self-hosted.
- **RC:** Registered Community, free with email registration.
- **Biz:** Business, paid, self-hosted.
- **Ent:** Enterprise.
- **Cloud:** n8n's hosted plans: Starter, Pro and Enterprise.

Some tier details in n8n's own docs and pricing page disagree; those are marked "(conflict)".

### 2.1 Editor and canvas

| Feature | What it does | Tier |
|---|---|---|
| Free-form canvas | Nodes placed anywhere; pan with Space, Ctrl or middle mouse; zoom with +, - and 0, and 1 to fit | All |
| Drag to connect | Drag from an output handle to an input handle; a node can have several inputs and outputs; drop a connection on empty canvas to add a node | All |
| Nodes panel | `N` or "+" opens a searchable node list (triggers, actions, AI, flow, core); Enter inserts | All |
| Command bar | Ctrl/Cmd+K: add nodes, save, test, tidy up, publish, duplicate, import and export, navigation | All |
| Sticky notes and groups | Shift+S adds a note; Ctrl+G groups nodes, Alt+G expands groups | All |
| Keyboard editing | Copy, paste and cut (as JSON), F2 rename, D deactivate, arrows move selection, undo and redo | All |
| Node details view | Double-click a node: input on the left, settings in the middle, output on the right, each shown as Schema, Table or JSON | All |
| Drag-to-map | Drag a field from the input panel into a parameter; an expression is written for you | All |
| Expressions | `{{ }}` JavaScript with `$json`, `$('Node').item`, `$now` and helpers; `=` switches a field to expression mode; `$` autocompletes | All |
| Run one node or a partial run | Execute up to a node, re-running only nodes that changed since last time ("dirty nodes") | All |
| Pin and mock data | Freeze a node's output (`P`) for development; edit it as JSON; copy it from past executions | All |
| Debug in editor | Load a past execution's data into the editor | RC, Biz, Ent, Cloud |
| Node settings | Retry on fail, continue on fail or send errors to an error output, always output data, execute once (named in the docs, details not confirmed) | All |
| Tidy up | Auto-layout the canvas | All |

### 2.2 Triggers

These come from n8n's docs sitemap and may be incomplete:

| Group | Triggers |
|---|---|
| Core | Manual, Schedule (cron), Webhook (with a test URL and a production URL), Form, Chat, Error Trigger, Execute Workflow Trigger (for sub-workflows), Workflow / Activation Trigger, n8n Trigger, Evaluation Trigger |
| Built-in apps | Email (IMAP), Local File, RSS, SSE |
| AI | MCP Server Trigger |
| App triggers | Hundreds: webhook-based or polling. A polling run counts only when it finds new data |

All of these are in every edition.

### 2.3 Core nodes

- **Flow control:** If, Switch, Merge, Loop Over Items (Split In Batches), Filter, Limit, Wait (also "send and wait"), Stop and Error, No Op, Execute Workflow (sub-workflow).
- **Data:**
  - Edit Fields (Set), Aggregate, Split Out, Sort, Remove Duplicates, Rename Keys, Summarize, Compare Datasets;
  - Date & Time, Crypto, JWT, TOTP, XML, HTML, Markdown;
  - Convert to File, Extract from File, Compression, Edit Image, Data Table (built-in tabular storage).
- **I/O:** HTTP Request (any REST or GraphQL API, using any credential), GraphQL, FTP, SSH, Git, LDAP, Send Email, Read/Write File, RSS Read, Respond to Webhook, Form, Chat, n8n API.
- **Code:** a Code node in JavaScript (Node.js) or Python (native via task runners; Pyodide was removed in 2.0), run once for all items or once per item. It has no filesystem or HTTP access. On self-hosted, npm and Python imports must be allow-listed.
- **AI:**
  - AI Agent, plus chains and sub-nodes: chat models (OpenAI, Anthropic, Google and others), memory, tools, vector stores, embeddings, text splitters, retrievers, output parsers;
  - Guardrails, MCP Client, AI Transform;
  - human approval of tool calls, streaming responses, evaluations.

All of these are in every edition.

### 2.4 Data model

- **Items:** data passes between nodes as an array of **items**, each `{ json, binary? }`. Most nodes run once per item.
- **Paired items** ("item linking") track which input item produced which output, so `$('Earlier node').item` resolves correctly.
- **Binary data** can be stored in memory, on the filesystem or in the database (all editions), or in S3 or Azure (paid).

### 2.5 Integrations and node building

- **Catalogue:** n8n ships hundreds of first-party integration nodes (the exact count wasn't confirmed in the pages read), all on every tier.
- **Building nodes:** in TypeScript, in a *declarative* style (a JSON description of routes) or a *programmatic* style (an `execute()` function), using a starter repo, a linter and npm publishing.
- **Community nodes:** installed from npm (self-hosted), with a blocklist and a risk warning. n8n can also verify a node so it can be used on Cloud.

### 2.6 Credentials

- **Store:** an encrypted credential store, with key rotation.
- **Types:** hundreds of credential types, including generic ones: API key, Basic, Header, OAuth1, OAuth2 and custom.
- **Sharing:** credentials can be shared on Biz, Ent and Cloud; CE has owner-only access.
- **Overrides:** credentials can be pre-configured through environment variables.
- **Enterprise only:** external secret stores and end-user credentials.

### 2.7 Executions and scale

- **History:** per workflow and for all workflows, with filters. Search by data is Cloud Pro and up. Executions are pruned by count, size and age.
- **Retries:** automatic retries (on Cloud; on self-hosted, per-node retry settings).
- **Error workflows:** a workflow that runs when another one fails.
- **Queue mode:** the main instance handles triggers and webhooks; Redis (BullMQ) feeds workers (`--concurrency`, default 10); separate webhook processors are optional. It is in CE according to the docs but listed as Cloud Enterprise on the pricing page (conflict).
- **Multi-main HA:** self-hosted Enterprise only.
- **Cloud limits:** concurrency 5, 20/50 or 200+; maximum run time 5 or 40 minutes.

### 2.8 Collaboration and governance

| Feature | Tier |
|---|---|
| Projects, folders and sharing | Folders RC and up; projects and sharing Biz, Ent and Cloud (limits per tier) |
| Roles: Owner, Admin, Member and Chat user; project Admin, Editor and Viewer | Project roles RC and up; Editor Cloud Pro+; Viewer Ent |
| Custom roles | Ent |
| SSO (SAML, OIDC) and LDAP | Biz, Ent; Cloud Ent |
| 2FA, and enforcing it | 2FA in all editions; enforcing it Ent |
| Audit log, log streaming (syslog, webhook, Sentry), execution data redaction | Ent |
| Variables | Paid self-hosted; Cloud Pro+ |
| Environments plus Git source control, workflow diff | Biz, Ent; Cloud Ent |
| Workflow history (versions), named versions, review (diff, comments, approve) | All, with retention by tier (Cloud 1, 5 or 365+ days) |
| Templates gallery and custom template library | All; custom library self-hosted |
| Insights (time saved, failures) | Tiered: banner only, 7, 30 or 365 days |

### 2.9 APIs and surfaces

- **Public REST API** (OpenAPI, with idempotency keys), not on the trial; an `n8n` CLI; an n8n API node.
- **Forms and Chat:**
  - hosted forms;
  - hosted and embeddable chat;
  - "send and wait" for human-in-the-loop steps.
- **MCP:**
  - an MCP Server Trigger, which exposes workflows as tools;
  - an MCP Client node;
  - instance-level MCP.
- **AI Workflow Builder / Assistant:** builds workflows from a prompt; preview, credit-metered.

### 2.10 Hosting, licensing and pricing

- **Hosting:** self-hosted with Docker, Compose, npm, Kubernetes and others, or n8n Cloud (Frankfurt). A licence key unlocks paid self-hosted features, and paid instances ping a licence server daily.
- **Cloud pricing (annual billing):**

  | Plan | Price | Executions per month |
  |---|---|---|
  | Starter | €20/month | 2.5k |
  | Pro | €50/month | 10k |
  | Business (self-hosted) | €667/month | 40k |
  | Enterprise | custom | custom |

  n8n charges per execution, however complex the workflow.
- **Licence:** "fair-code", under the Sustainable Use License (section 6).

---

## 3. What WeManageIt has today

| n8n feature | WeManageIt | Where |
|---|---|---|
| Free-form canvas, drag to connect | **Missing.** The Flow editor is custom DOM/CSS, a top-down list with lanes for loops and branches. "+" between steps, Move Up/Down, only notes drag. No React Flow or dagre; `elkjs` is used only for the service map | `web/src/modules/flows/FlowGraph.tsx:124`, `styles.css:4333` |
| Node details with input and output | **Partial.** A step inspector with a Monaco editor and a schema editor; run results per step, but no side-by-side input and output tables | `flows/StepEditor.tsx`, `Flows.tsx` |
| Drag-to-map, expressions | **Partial.** JavaScript expressions through goja (`flow_input`, `results`, `previous_result`), with a 1 s timeout. No drag-to-map, no `$json`-style item helpers, no autocomplete from live data | `internal/modules/flows/expr.go:17-56` |
| Pin and mock data | **Have.** `mock` per step in test runs | `flows/model.go:42` |
| Run one node or a partial run | **Partial.** Restart from a top-level step, but no "execute this node only" | `flows/restart.go` |
| Sticky notes, groups | **Have** | `FlowGraph.tsx:449-497`, `model.go` (`notes`, `groups`) |
| Import and export | **Have** for OpenFlow YAML/JSON and Windmill. No n8n import | `Flows.tsx:1197,1284`, `actions/windmill.go` |
| Triggers: manual, cron, webhook | **Have.** Schedules (cron, once, missed policy, gate or poll Action), `/hooks/flows/{id}[/wait]`, HTTP routes (sync, async, SSE; auth none, token, HMAC or user), Git webhooks | `schedules/`, `routes/routes.go:63-202`, `webhooks/` |
| App and event triggers | **Have, many.** Email (SMTP, IMAP), websocket, Postgres replication, MQTT, Kafka, NATS, AMQP, SQS, Pub/Sub, Event Grid, Nextcloud, Google Drive and Calendar, plus plugin event sources (poll or HMAC webhook) | `triggers/triggers.go:41-58`, `plugins/events.go` |
| Form and Chat triggers | **Partial.** Approval forms exist, but no public Form or Chat trigger | `approvals/` |
| Error trigger, error workflow | **Have.** `failure_module` per Flow, a workspace error handler, `continue_on_error` per step; Schedules have error and recovery handlers | `model.go`, `workspaces/errorhandler.go:16` |
| If, Switch | **Have.** `branchone` (first match) and `branchall` (parallel) | `model.go:240` |
| Merge | **Missing** as a node. Branches rejoin only structurally at the end of a branch block; there is no join of two independent paths and no merge modes (append, by key, combine) | n/a |
| Loop | **Have.** `forloopflow` (parallelism up to 16), `whileloopflow` (up to 1000 runs) | `engine.go:715` |
| Wait | **Have.** `sleep` (up to 6 h); `suspend` with an Approval (up to 30 days); durable resume | `resume.go:218-311` |
| Sub-workflow | **Have.** `flow` step | `model.go:240` |
| Code node | **Have, stronger than n8n.** About 20 runtimes (Deno, Python, Go, Rust, Bash, PowerShell, SQL, Ansible, Playwright…) in bubblewrap or gVisor sandboxes, with network allow-lists | `actions/runtimes.go:39-198`, `internal/sandbox/sandbox.go` |
| HTTP Request node | **Missing** as a typed node (it can be written as a script step) | n/a |
| Data nodes (Set, Aggregate, Sort, Filter…) | **Missing.** These need code or expressions today | n/a |
| Integration nodes | **Partial.** No built-in node library. Plugins can contribute `flowSteps` with typed inputs and outputs (API 4+), but few do | `pluginkit/api4.go:83-101`, `plugins/flowsteps.go` |
| Item data model, binary data | **Missing.** Each step returns one JSON value (up to 1 MiB), with no items or binary passing | `engine.go:327` |
| Credentials | **Partial, strong at the base.** AES-GCM vault, Shared Values (masked in output), typed Connection Resources with per-workspace keys and rotation, external backends (Vault, Azure KV, AWS SM), OpenBao on the branch. **No generic OAuth2 credential type and no credential-type catalogue** | `platform/secrets.go`, `connresources/`, `secretref/` |
| AI agent, LLM, vector store, memory | **Missing in Flows.** Anthropic is used for vulnerability drafts and websites extraction; an Ollama add-on exists | `vulnerabilities/ai.go:187`, `websites/extraction.go` |
| MCP | **Have, as a server.** `/api/mcp` runs Actions and Flows and edits items. No MCP client node | `mcp/mcp.go:240-259` |
| Executions history, retry | **Have.** Jobs history, run inspector, SSE streams, retention and pruning, per-step retry. No automatic job-level retry, and no search by data | `jobs/`, `web/src/modules/jobs/` |
| Queue mode, workers | **Have.** A Postgres queue with `SKIP LOCKED` and a leader dispatcher; remote worker groups with tags and autoscaling; Valkey wake-ups on the branch. Global concurrency default 2; **only one run of a saved Flow at a time** | `jobs/worker.go:64-291`, `jobs/store.go:192`, `workers/` |
| Projects, sharing, RBAC | **Have, richer.** Workspaces, folders, groups, roles (owner, admin, developer, operator, viewer), resource permissions, separation of duties. But **Flows are administrator-only to edit** | `auth/permissions.go`, `workspaces/` |
| SSO, 2FA, audit, log streaming | **Have, included.** OIDC, SAML, SCIM, MFA, step-up; audit hash chain with syslog or SIEM forwarding | `auth/`, `audit/audit.go` |
| Variables, environments, Git | **Have.** Shared Values; `delivery` (Git sync, forks, promotion with protection rules, CI tests); `wmi sync` | `delivery/`, `cli/` |
| Versions and review | **Have.** Flow versions, Action drafts and deploys, reviewed-code guard | `actions/reviewed.go` |
| Templates gallery | **Missing** | n/a |
| Insights | **Missing** for Flows (Observe covers infrastructure) | n/a |
| Public API, CLI | **Have.** OpenAPI 3.1 (about 1475 operations), TS clients, `wmi` CLI | `api/spec.go`, `cmd/wmi` |
| Approvals, human in the loop | **Have, stronger.** Forms, groups, no self-approval, signed links, 30-day waits | `approvals/approvals.go` |
| Live updates | **Have.** `useLive` over SSE and Postgres NOTIFY | `web/src/lib/live.ts:197` |
| Collaborative editing | **Partial.** Actions have Yjs co-editing; Flows don't | `actions/collaborate.ts` |

**Scorecard:**
- **Have:** ~55% (engine, triggers, governance).
- **Partial:** ~25% (editor, credentials, integrations).
- **Missing:** ~20%. The missing part is the visible half: canvas, item data, nodes, AI, OAuth.

---

## 4. Proposal

### 4.1 Product shape: Flows v2, not a new product

Extend **Flows** and keep the name, with **Builder** as the canvas view. One automation object means:
- Schedules, Triggers, Routes, Runbooks, MCP and the change calendar keep working with it;
- RBAC, audit, delivery and Git promotion already cover it.

The existing list editor stays as an "Outline" view of the same Flow. It is useful on phones and for reviews.

**Why not a separate product:**
- It would duplicate the job queue, credentials, RBAC and audit.
- It would split the plugin ecosystem in two.
- Users would have to choose between Flows and the new thing.

### 4.2 Canvas UI library: React Flow (xyflow)

| Option | Licence | Fit for WeManageIt (React 19, Vite) | Notes |
|---|---|---|---|
| **React Flow / @xyflow/react 12** | MIT (a paid Pro tier offers only examples and support) | **Best fit.** Native React; custom nodes are React components; handles, edges, minimap, controls, selection, keyboard, sub-flows and groups, and it scales to thousands of nodes | Widely used for n8n-like builders. Auto-layout through `elkjs`, which is already a dependency |
| Vue Flow | MIT | Vue only | What n8n uses; wrong framework |
| Rete.js 2 | MIT | Framework-agnostic, with React render plugins | Its strengths are dataflow engines and node-editor plumbing. Smaller community; more glue work |
| JointJS / Rappid | MPL plus a commercial edition | Heavy and diagram-oriented | The commercial parts cost money |
| Custom (extend `FlowGraph.tsx`) | n/a | Full control | Months of work for pan and zoom, hit-testing, edge routing, accessibility |
| LiteGraph / Drawflow | MIT | Canvas-based or minimal | Poor accessibility and theming |

**Pick: @xyflow/react 12**, laid out with `elkjs` (reuse `web/src/components/graph/layout.ts`). Nodes are WeManageIt components themed with Graphite tokens. Accessibility comes from React Flow's keyboard navigation and focusable nodes, plus an Outline view.

### 4.3 Execution model: a graph engine beside OpenFlow

Today's engine runs **OpenFlow**, a nested sequence. A free-form canvas needs a **DAG**: any output to any input, joins where branches meet, and several triggers.

- Add a **graph** definition kind to Flows: nodes, edges with source and target handles, and positions. A small **graph executor** in `internal/modules/flows` (`graph.go`) runs it:
  - topological, event-driven scheduling: a node runs when its required inputs have arrived; a Merge waits for all its inputs, or for the first one, depending on its mode;
  - every node execution is recorded with its input items, output items, duration and error;
  - the coordinator stays the existing `flow.run` job, with resume and durability as today;
  - script, Action and sub-Flow nodes are still child jobs; data and core nodes run in-process in Core.
- **OpenFlow is unchanged.** Existing Flows convert to graphs one-way, on demand ("Open in Builder"), and keep running on the current engine until converted. Graphs export to JSON; OpenFlow export stays for OpenFlow Flows.
- **Durability:** the run state is held per node rather than per step index, using the same save-on-ticker and resume-after-Approval paths (`engine.go:250-270`, `resume.go`). Wait and Approval nodes end the coordinator and resume later, as now.
- **Items:** see 4.4.
- **Concurrency:**
  - lift the "one active run per saved Flow" rule for graph Flows, with a per-Flow concurrency limit (default 10; serialised when set to 1), using `job_leases`;
  - raise the dispatcher's `flow.run` slots, which are configurable;
  - use Valkey wake-ups (on the branch) so worker groups pick up child jobs at once instead of on the next poll.
- **Scale target (MVP):**
  - 50 concurrent graph runs per Core with the default worker setup;
  - 200 or more with worker groups;
  - per-node overhead under 10 ms for in-process nodes;
  - 10k items per run, with 1 MiB per item and 64 MiB per run kept in Postgres. Larger payloads go to binary storage (4.4).
- **Code nodes:** reuse the existing sandbox (bubblewrap, gVisor or containers, with network allow-lists). That is stronger than n8n's task runners, and it should be marketed as a differentiator. Quick JavaScript Code nodes run in Deno with the `process` profile.

### 4.4 Data: items, mapping, binary

- **Items:** a node receives and emits `items: [{ json, binary?, pairedItem? }]`, compatible in shape with what people know from n8n. Nodes declare whether they run once per item or once for all items.
- **Expressions:** keep goja JavaScript, but write them as `{{ … }}` inside text fields. Helpers:

  | Helper | What it gives |
  |---|---|
  | `$json` | the current item's JSON |
  | `$input.all()` | all input items |
  | `$node["Name"].item` | the paired item from an earlier node |
  | `$now`, `$today` | the current date and time, using Luxon, which has an MIT licence |
  | `$vars` | Shared Values (non-secret only) |
  | `$secrets` | not available; secrets are never readable from expressions |
  | `$execution`, `$flow` | run and Flow metadata |

  The editor autocompletes from the last run's data. Keep the existing limits: 1 s timeout and capped string sizes.
- **Drag-to-map:** drag a field from the input panel onto a parameter; it writes `{{ $json.customer.email }}`.
- **Binary data:** stored in a content-addressed object store, local or S3 (reuse the backup storage targets), referenced by ID in items and pruned with execution retention.
- **Pin data:** extends today's `mock` to per-node pinned output items. Pinned data applies to test runs only, never to production.
- **Run to here / Run this node:** reuses the pinned or last-run output of upstream nodes and re-runs only nodes whose settings changed (dirty tracking).

### 4.5 Nodes and integrations

- **Built-in core nodes (MVP):**
  - Manual, Schedule, Webhook and Form triggers;
  - If, Switch, Merge, Loop, Filter, Limit, Wait, Stop with Error;
  - Edit Fields, Split Out, Aggregate, Sort, Remove Duplicates, Date & Time, Crypto;
  - HTTP Request (any credential, pagination, retry, response as items), Code, Sub-Flow, Respond to Webhook.
- **WeManageIt nodes, the main differentiator:** these already exist as operations, so they're thin wrappers:
  - Run Action, Run Procedure, Deploy Stack, Pull Images;
  - Run Command on Server, through the agent, under Approvals and the change calendar;
  - Create Incident, Send Alert (any Alerter), Request Approval, Open Runbook, Query Observe, Search Inventory.
- **Plugin nodes:** promote plugin `flowSteps` to full nodes with a manifest node description (fields, credential type, operations, and polling or webhook trigger), declarative where possible (an HTTP route template like n8n's declarative style) and handler-based otherwise. Every existing plugin (OVH, Proxmox, Pangolin, Authentik, Mailcow and others) gains nodes for free. A **"Nodes"** contribution in API 7 adds:
  - icons;
  - grouped operations;
  - `displayOptions`-style conditional fields;
  - list-search dropdowns that call the plugin.
- **Integration catalogue:**
  - build the top 30 SaaS nodes as official plugins: Slack, Teams, Discord, Email, Google Sheets, Drive and Calendar, Microsoft 365, GitHub, GitLab, Jira, Linear, Notion, Airtable, Postgres, MySQL, S3, Stripe, Twilio, Telegram, OpenAI-compatible, Anthropic, HubSpot, Zendesk, Webflow and others;
  - make the HTTP Request node plus generic credentials cover everything else on day one.

### 4.6 Credentials

- Extend **Connection Resources** (`internal/modules/connresources`) into the credential catalogue:
  - **generic types:** API Key (header or query), Bearer, Basic, Custom Headers, OAuth1, **OAuth2** (authorization code with PKCE, client credentials; token refresh in Core; redirect at `/oauth/callback`), mTLS (step-ca on the branch can issue client certificates);
  - **plugin-defined types:** Core-held credentials, already in API 6 (`pluginkit/api6.go:30-62`).
- Secrets stay sealed per workspace (`workspace_keys`), with `$secret:` and `bao://` references allowed. Credentials are never exposed to expressions or Code nodes as plain values. HTTP and plugin nodes inject them at egress, which the plugin runtime already does. A Code node only gets a credential handle that the SDK uses for requests.
- **Sharing:** per workspace, through the existing resource permissions (read and use, or write). Every use is audited.

### 4.7 AI and agents (Claude API)

- **Agent node:** a Claude model (default `claude-sonnet-5-5`; `claude-opus-5-5` for hard reasoning, `claude-haiku-5-5` for cheap classification) with a system prompt, Tool Use and optional structured output (JSON Schema).
  - **Tools** are sub-nodes connected to the agent: any Flow node, any Action, Flow or plugin node, Search Inventory, Query Observe, and **MCP Client** (any MCP server, including WeManageIt's own `/api/mcp`).
  - **Tool calls can require an Approval**, using Approvals and the change calendar, so the agent can't restart production Stacks without someone signing off.
  - **Memory:** a window buffer stored per conversation in Postgres; Valkey optional.
  - **RAG:** pgvector in Core's Postgres (no new service), plus embeddings, text splitter and retriever nodes.
  - **Streaming** to the Chat trigger and to Routes in SSE mode.
- **Other AI nodes:** LLM Call, Classify, Extract to JSON, Summarise. Prompt caching is on for large system prompts and tool definitions.
- **Providers:** Anthropic (Claude API) first-class; OpenAI-compatible and Ollama (an existing add-on) through the same node with a provider credential.
- **Chat trigger:** a hosted chat page and an embeddable widget, using workspace auth or a public token.
- **Evaluations (later):** a dataset of inputs plus checks, run on demand; results in Observe.
- **AI Flow builder (later):** "describe a Flow". Claude writes a graph definition against the node catalogue and `validate_item`, and the Flow opens as a draft for review.

### 4.8 Multi-tenancy, permissions, audit

Workspaces are the tenancy boundary. Roles:

| Role | Can do |
|---|---|
| Developer | edit Flows in their folders |
| Operator | run Flows |
| Viewer | view Flows and runs |

This replaces "Flows are administrator-only" (`docs/FLOWS.md`). Nodes that touch infrastructure (Run Command, Deploy Stack) keep their own resource permissions and Approval rules. Runs act as the trigger's owner or the person who started them, and never above their rights; this follows the existing `actions/scoping.go` and `reviewed.go` guard. Every run, credential use, node edit and Approval goes into the audit hash chain, and nothing needs an enterprise licence.

### 4.9 UI

The low-fidelity mock is [`builder-mock.html`](builder-mock.html) in this folder; open it in a browser. It is WeManageIt's own Graphite style, not n8n's look.

- **Left:** the node panel, searchable, grouped into Triggers, WeManageIt, Core, Data, AI and Integrations.
- **Centre:** the canvas: dot grid, nodes as 220 px cards with an icon, title and subtitle (the operation), and status after a run (✓ items count, ✗). Inputs are on the left and outputs on the right; If and Switch have labelled outputs (True, False, cases), and edges show item counts after a run.
- **Right:** the node panel, with **Input** (Schema, Table and JSON, draggable fields), **Settings** (parameters, credential picker, retry, on error) and **Output** (pinnable).
- **Bottom:** the Executions drawer: run list, live per-node timeline, re-run from a node, "Copy to Editor" (debug in editor).
- **Top bar:** Flow name, Active toggle, **Test Flow**, **Save**, **Publish**, history, and Builder / Outline / JSON views. Everything live-updates through `useLive`.

---

## 5. Build plan: MRs

T-shirt sizes: S is about 3 days, M about 1–2 weeks, L about 3–4 weeks of focused work.

**MVP (Phase 1)**

| # | MR | Size |
|---|---|---|
| 1 | **Graph definition and executor**: `graph` kind, DAG scheduler, Merge, per-node run records, item model, concurrency per Flow, OpenFlow→graph converter | L |
| 2 | **Expressions v2**: `{{ }}` templating, `$json` and related helpers, Luxon, autocomplete data endpoint, limits | M |
| 3 | **Builder canvas**: @xyflow/react, node panel, connect, groups and notes, undo and redo, copy and paste, keyboard shortcuts, ELK tidy-up, Outline view kept | L |
| 4 | **Node details view**: input, settings and output; Schema, Table and JSON; drag-to-map; pin data; Run This Node / Run to Here | M |
| 5 | **Core nodes**: flow control, data nodes, HTTP Request, Code, Sub-Flow, Webhook, Respond to Webhook, Form trigger | L |
| 6 | **WeManageIt nodes**: Actions, Procedures, Stacks, Servers (via agent), Incidents, Alerters, Approvals, Runbooks, Observe and Inventory queries | M |
| 7 | **Credentials v2**: generic types, OAuth2 with refresh, credential picker, injection at egress, audit | M |
| 8 | **Executions v2**: per-node timeline, item inspection, Copy to Editor, search by data, error Flow, auto-retry of failed runs | M |
| 9 | **Permissions**: Developer, Operator and Viewer roles for Flows, owner-scoped runs, docs | S |

**Phase 2: AI and the ecosystem**
- **10:** Agent node, tools, MCP client, memory, Chat trigger and widget, streaming (L).
- **11:** pgvector RAG nodes (M).
- **12:** plugin API 7 "nodes" contribution, a declarative node format, SDK and `wmi plugin` templates (L).
- **13:** the first 15 SaaS integration plugins (L, can run in parallel).

**Phase 3: polish and parity**
- **14:** templates gallery (built-in and workspace library), import from n8n JSON, see section 6 (M).
- **15:** Flow co-editing with Yjs, review and diff of Flow versions on the canvas (M).
- **16:** insights: runs, failures, time saved, on Observe dashboards (S).
- **17:** binary data store (local and S3), file nodes (M).
- **18:** AI Flow builder, and evaluations (M).

---

## 6. Licensing and positioning: what is safe

- **n8n's licence (not retrieved; check before publishing).** n8n's core is under the *Sustainable Use License*. As generally understood, it allows use, modification and redistribution only for internal business use or for non-commercial use, and it doesn't allow offering n8n as a paid hosted service. Its enterprise features (`.ee.` files) are under a separate commercial licence.
- **Consequences:**
  - **Don't copy any n8n source code**, node definitions, credential definitions, expression helper code, icons, node artwork, UI assets, documentation text or templates into WeManageIt.
  - Build clean-room from public behaviour descriptions only.
  - Have the sessions that build this work only from this report and WeManageIt's code.
- **What is fine to do:**
  - the general interaction model: a node canvas, drag to connect, a node panel, an input/settings/output panel, pinned test data, expressions in fields. These are common ideas also used by Node-RED, Make, Zapier, Windmill, Pipedream, Activepieces and Kestra;
  - similar node *concepts* (If, Switch, Merge, HTTP Request).
- **Brand and trade dress:**
  - use WeManageIt's own names, icons (Lucide, which is already used), colours (Graphite) and layout;
  - don't use the n8n name in the product, and don't imitate its exact visual style (node shapes, colour coding);
  - "Import from n8n" is a compatibility feature for a user's own exported workflows. Mention n8n only factually ("import workflows exported from n8n"), and get a quick legal check before shipping it.
- **Positioning:**
  - "Automation that also runs your infrastructure": one builder for SaaS automation *and* Servers, Stacks, patching, Incidents and Approvals;
  - everything n8n gates behind Enterprise (SSO, audit, log streaming, external secrets, Git environments, custom roles, worker scaling) is included;
  - sandboxed code in about 20 languages; self-hosted.
- **The Claude API in the Agent node:** users bring their own Anthropic key (a credential), unless Kyle wants a WeManageIt-managed key with metering. That is an open question.

---

## 7. Risks

1. **Scope.** "All n8n features" includes hundreds of integrations built over 6+ years. Rely on HTTP Request plus generic OAuth2 plus plugins, and ship integrations in waves.
2. **Two engines.** Keeping OpenFlow and graph Flows side by side doubles test effort. Freeze new OpenFlow features once graphs ship, and offer conversion.
3. **Data size in Postgres.** Item data per node can be large. Cap and prune it, offload binaries, and redact sensitive fields in run records (Ent-only in n8n; free here).
4. **Expressions security.** goja runs in Core. Keep the timeouts and caps, never expose secrets, and run Code nodes in the sandbox only.
5. **Permissions creep.** Opening Flows to Developers means infrastructure nodes must enforce their own permissions and Approvals on every run, not just when the Flow is edited.
6. **Licence and trade dress.** See section 6. Clean-room discipline is needed in every session.
7. **Performance of the canvas** with large Flows (500+ nodes): React Flow handles it with virtualisation (`onlyRenderVisibleElements`), plus memoised custom nodes.

---

## 8. Decisions for Kyle

1. **Shape:** extend Flows into "Flows v2" with a Builder canvas (recommended), or a separate product area?
2. **Name:** keep "Flows" and call the canvas "Builder"? (Builder already exists as image-build infrastructure. Rename one of them, or pick another name for the canvas, such as "Flow Designer".)
3. **Engine:** add a graph (DAG) engine beside OpenFlow and convert on demand (recommended), or rework OpenFlow?
4. **Item model:** n8n-style items (recommended, familiar to users), or keep one JSON value per step?
5. **Who may edit Flows:** open editing to workspace Developers with infrastructure nodes gated (recommended), or keep it administrator-only?
6. **AI billing:** users bring their own Anthropic key (recommended), or a WeManageIt-managed key with metering?
7. **Import from n8n JSON:** include it in Phase 3, after a legal check?
8. **First integrations:** which 15 SaaS integrations come first (section 4.5 has a starting list)?
9. **Vector store:** pgvector in Core's Postgres (recommended), or a separate add-on (Qdrant)?
10. **Timing:** start the MVP after the current next-steps batch (the Cost view is last), or interleave it now?

---

## 9. Kyle's decisions (2026-11-02)

Kyle approved the plan: Flows v2 on React Flow (@xyflow/react), with the build plan and MRs in section 5 as written.

| # | Decision |
|---|---|
| 1 | **Flows v2.** Extend Flows; no separate product. |
| 2 | **Names: Flows and Builder.** The object stays "Flows", and the canvas is the "Builder" view (with Outline and JSON next to it). The existing image-build "Builders" (`internal/modules/builders`) keep their name for now. The MR that adds the canvas (MR 3) must make the two easy to tell apart in navigation, Search and docs ("Builder" inside a Flow, "Builders" under CI and image builds), and raise a rename with Kyle if they still clash in the UI. |
| 3 | **Graph (DAG) engine beside OpenFlow**, with conversion on demand. |
| 4 | **n8n-style items** (`[{ json, binary?, pairedItem? }]`). |
| 5 | **Flows editable by workspace Developers**, with infrastructure nodes gated by their own permissions and Approvals on every run. |
| 6 | **Users bring their own AI keys**, and many providers are supported, not only Anthropic. See "AI providers" below. |
| 7 | **Import from n8n JSON: yes**, in Phase 3, after a quick legal check of the wording and of the import format. |
| 8 | **First integrations: chosen by Claude.** See "First 15 integrations" below. |
| 9 | **pgvector** in Core's Postgres. |
| 10 | **Not scheduled yet.** Commit this report and plan to `docs/Automation v2 Architecture/` through an MR; building starts later. |

### AI providers (decision 6)

The AI nodes (Agent, LLM Call, Classify, Extract to JSON, Summarise, Embeddings) take a **provider credential**. Every provider is bring-your-own-key, with keys stored as Credentials v2 and never shown in run data.

- **Anthropic (Claude API).** First-class: Tool Use, prompt caching, structured output and streaming. Default models are `claude-sonnet-5-5` for agents, `claude-opus-5-5` for hard reasoning and `claude-haiku-5-5` for cheap classification.
- **OpenAI.** Chat Completions and Responses APIs, with tools, structured output, embeddings and streaming.
- **xAI (Grok).** Uses its OpenAI-compatible API.
- **DeepSeek.** Uses its OpenAI-compatible API.
- **Google Gemini.** A native adapter.
- **Mistral.** A native adapter, or the OpenAI-compatible one.
- **OpenAI-compatible (generic).** A base URL plus a key. It covers OpenRouter, Groq, Together, Fireworks, LM Studio, vLLM and any other gateway.
- **Ollama.** The existing add-on, for local models.
- **Cursor.** Cursor isn't a general model API like the others. It sells an editor and agents, and its public APIs are for Cursor's own agents and admin. So it comes in as an **integration node**, for example "Start Cursor Background Agent" on a repository, when its API allows that. It is not an Agent-node model provider. This is open question A1.

**Adapter design.** One internal `llm` interface (chat with tools, structured output, embeddings, streaming, token usage) with an adapter per provider family: Anthropic, OpenAI and OpenAI-compatible, Gemini, Mistral, Ollama. The Agent node's tool loop runs in Core on top of this interface, so tools, Approvals on tool calls, memory and the RAG nodes work the same with every provider. Capabilities differ by model, so each model declares what it supports (tools, vision, JSON schema, context size), and the node editor hides options the chosen model can't do.

### First 15 integrations (decision 8)

These were picked for WeManageIt's users, who run infrastructure, with chat and ticketing first. Each is an official plugin providing nodes, using plugin API 7 (MR 12), and they ship in two waves.

| Wave | Integration | Why |
|---|---|---|
| 1 | Slack | Ops chat: post, update, threads, slash-command and interaction triggers |
| 1 | Microsoft Teams | Ops chat for Microsoft shops |
| 1 | Discord | Chat for smaller teams and communities |
| 1 | Telegram | Alerts and bots; widely used for self-hosting |
| 1 | Email (SMTP send, IMAP trigger) | Universal; part of the core node set |
| 1 | GitHub | Issues, PRs, releases, Actions; webhook triggers |
| 1 | GitLab | Same, plus pipelines. Kyle's own Git host |
| 1 | Jira | Change and incident tickets |
| 2 | Google Sheets | The most-used table in automation |
| 2 | Google Drive | Files in and out |
| 2 | Microsoft 365 (Outlook, OneDrive, Excel) | Mail, files and tables for Microsoft shops |
| 2 | Notion | Docs and databases: runbook and status pages |
| 2 | Databases (Postgres, MySQL, MariaDB, MSSQL) | Query and insert as items; reuses Action SQL runtimes and Connection Resources |
| 2 | S3-compatible storage (AWS S3, MinIO, Backblaze B2, Wasabi, OVH Object Storage) | Files and backups; reuses backup storage targets |
| 2 | Cloudflare | DNS, cache purge, WAF rules and Tunnels; common next to WeManageIt |

PagerDuty, Opsgenie, ntfy and the other Alerter kinds are already covered by the **Send Alert** node, which uses every Alerter, so they don't need their own plugins at first. The HTTP Request node with generic OAuth2 covers everything else.

### Open questions left

- **A1. Cursor:** confirm what you mean by Cursor support: driving Cursor's agents from a Flow (an integration node), or using models through Cursor (no public model API for that).
- **A2. Builder naming:** if "Builder" (the canvas) and "Builders" (image builds) still confuse people in the UI after MR 3, rename the image-build area, for example to "Build Runners".
- **A3. AI usage limits:** whether workspaces get per-provider spending caps and token budgets. Recommended, in MR 10.

## As built

What each MR built is in its user documentation. Each page lists what is not included yet.

| MR | Built | User docs |
|---|---|---|
| 1 | Graph engine and executor, OpenFlow conversion | [Flows › How a Graph Flow Runs](../FLOWS.md#how-a-graph-flow-runs) |
| 2 | Expressions v2 | [Flows › Expressions](../FLOWS.md#expressions) |
| 3 | Builder canvas | [Flows › The Flow Builder](../FLOWS.md#the-flow-builder), [Getting Started with Flows](../FLOWS-BUILDER.md) |
| 4 | Node details | [Flows › Node Details](../FLOWS.md#node-details) |
| 5 | Core nodes | [Flow node reference](../flow-nodes/README.md) |
| 6 | WeManageIt nodes | [WeManageIt Nodes](../FLOWS-WMI-NODES.md) |
| 7 | Credentials v2 and OAuth2 | [Credentials](../CREDENTIALS.md) |
| 8 | Executions v2 | [Flows › Executions](../FLOWS.md#executions) |
| 9 | Flow permissions | [Flows › Permissions](../FLOWS.md#permissions) |
| 10 | AI Agent, LLM Call, MCP Client, Chat, AI Usage | [AI in Flows](../FLOWS-AI.md) |
| 11 | pgvector RAG nodes and the move to `pgvector/pgvector` | [Retrieval in Flows](../FLOWS-RAG.md), [Upgrades › Database Updates Before Core Starts](../UPGRADES.md#database-updates-before-core-starts) |
| 12 | Plugin API 7 nodes and SDK | [Plugins › Flow Builder Nodes (API 7)](../PLUGINS.md#flow-builder-nodes-api-7), [CLI](../CLI.md) |
| 13 | Integration plugins; Database, Object Storage and Send Email nodes | [Flow node reference](../flow-nodes/README.md), the plugins' READMEs in wemanageit-plugins |
| 14 | Templates and n8n import | [Getting Started with Flows](../FLOWS-BUILDER.md), [Flows › Import From n8n](../FLOWS.md#import-from-n8n) |
| 15 | Co-editing and version diff | [Flows › Editing Together](../FLOWS.md#editing-together) |
| 16 | Flow insights and the Flow Insights dashboard | [Flow Insights](../FLOW-INSIGHTS.md), [Metrics](../METRICS.md) |
| 17 | Binary data and file nodes | [Flows › Binary Data](../FLOWS.md#binary-data) |
| 18 | Build with AI, Fix with AI, Evaluations | [AI in Flows](../FLOWS-AI.md), [Flow Evaluations](../FLOW-EVALUATIONS.md) |
