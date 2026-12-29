# Artificial Intelligence

The Artificial Intelligence workspace is where you decide which language model providers WeManageIt may use, who may use them, with whose key, and what AI may read or do on each page. Flows' AI nodes follow the same rules: see [AI in Flows](FLOWS-AI.md).

Nothing reaches a cloud provider until an administrator allows it. Local providers on your own network are allowed for everyone who holds the Use AI right.

The workspace has these pages:

| Page | Who sees it | What it holds |
|---|---|---|
| Overview | Everyone | Which providers you may use and why, the kill switch state, this month's totals |
| My AI | Everyone | Your own provider keys, the AI clients you connected, your default models, your use and limits this month |
| Assistant | Use AI | The built-in assistant: your conversations, your settings for the floating button, and for administrators the assistant's settings, limits and a redaction test; see [AI Assistant](AI-ASSISTANT.md) |
| Connect a Client | Everyone | Connect an AI client (an editor, a chat app or an agent) with an AI key or OAuth; see [MCP](MCP.md) |
| Tools and Access | Everyone | The MCP tools a client of yours gets at each tier and why others are left out, the requests AI clients made; for administrators everyone's clients, the OAuth clients (to delete one) and how clients may connect |
| Providers | Everyone | Each provider, where it runs and whether you may use it; for managers its policy and shared keys |
| Permissions | Everyone | What AI may do on each workspace and page, and the rules for you, your groups or everyone |
| Policy | Administrators | The kill switch, how Flows are gated, redaction, the act tier, retention, and Error Help and logs for AI |
| Usage | Workspace members and managers | A workspace's AI use, limits and prices; each person's use and personal limits |
| Knowledge | Administrators | The Knowledge store's status, embedder and passages per source, with **Index Again**; its switch is on Policy. See [Knowledge Store](AI-ASSISTANT.md#knowledge-store) |
| Local Models | Administrators | Model servers on your own network (Ollama, vLLM, LM Studio, llama.cpp): health, models, GPU memory, speed; pulling models and deploying Ollama; see [AI Local Models](AI-LOCAL-MODELS.md) |
| Evaluations | Workspace members | Every Evaluation of a workspace's Flows with its last run; for Manage AI holders, evaluations of the assistant and the helpers ([Assistant and Helper Evaluations](AI-EVALUATIONS.md)) |

## Rights

| Right | What it allows |
|---|---|
| Use AI | Use local providers, cloud providers the policy enables for you, your own keys, and the AI calls of Flows you run |
| Manage AI | Read the policy and everyone's usage, save group keys, test shared keys, and set group permission rules (only narrowing for groups you belong to) |
| Act with AI | Let AI run operations for you, always through an Approval (except in [YOLO Mode](YOLO-MODE.md)), where the policy and the rules allow acting |
| Connect AI clients | Connect AI clients to WeManageIt as you: make AI keys and approve OAuth clients ([MCP](MCP.md)) |

Administrators hold all four. The policy itself, the rules for everyone, the key for everyone and the kill switch stay with administrators. Nobody, administrators included, can read or use someone else's own key.

A Manage AI holder who is not an administrator cannot widen what AI may do for a group they belong to: allowing a capability there, or removing a deny, by rule, preset or preview, is refused with the reason. Adding denies is always allowed.

### Tenants

The Artificial Intelligence workspace is part of the main instance; it is not opened inside tenants yet. Tenants' work, such as their Flows' AI nodes, follows the main instance's policy: its kill switch stops them, and they may only use a provider whose policy has **Allow in Tenants** on (off by default). Cloud use for chosen groups does not reach tenants. Usage is still counted per tenant.

## Providers

Each provider has an adapter (the wire format WeManageIt speaks to it), a place where it runs, and a policy.

| Provider | Runs | Adapter |
|---|---|---|
| Anthropic | Cloud | Anthropic Messages |
| OpenAI | Cloud | OpenAI Chat Completions |
| xAI Grok, DeepSeek, Mistral | Cloud | OpenAI Chat Completions |
| Google Gemini | Cloud | Gemini |
| Voyage AI | Cloud | Voyage Embeddings |
| Ollama | Local or cloud, by address | OpenAI Chat Completions |
| OpenAI-compatible server | Local or cloud, by address | OpenAI Chat Completions |

The Providers page shows, for each one, whether you may use it now and, if not, the reason in words: the kill switch is on, cloud use is off, you are not in an allowed group, there is no key, or you lack Use AI.

Managers also see the provider's policy, its global and group keys (state only, never the key), how many people saved their own key, and can test a key or list the provider's models.

### Local And Cloud

A provider is local only when it is Ollama or an OpenAI-compatible server and its address is on your private network: a private or loopback IP, or a name that resolves only to those. Link-local addresses (169.254.0.0/16 and fe80::/10, where cloud metadata services live) are never a provider's. Any other address is cloud, and follows the provider's cloud use setting. Cloud addresses must use HTTPS.

The address is checked again on every connection, against the IP actually dialled: a local provider may only reach private addresses, a cloud provider only public ones, and metadata and link-local addresses are never reached. A Flow's call allowed because its Credential's address is local may also only dial private addresses, so a name that resolves elsewhere by the time of the call is refused. Redirects are not followed.

People without Manage AI see "On your network" instead of a local provider's address.

### Provider Policy

An administrator opens Edit Policy on a provider to set:

- **Cloud Use**: off (the default), everyone with Use AI, or only chosen groups.
- **Keys**: whose key is used, see [Keys](#keys).
- **Address**: for Ollama and OpenAI-compatible servers.
- **Allowed Models**: one per line. Empty allows any model; otherwise a call naming another model is refused.
- **Default Model**: used when a caller names none.
- **Allow in Tenants**: tenants' work may use the provider, see [Tenants](#tenants).

Changes that loosen the policy ask an administrator to sign in again if they have not recently, and an API token can never make them: enabling cloud use or adding groups, enabling a disabled provider, turning off or removing a redaction setting, clearing the allowed models or adding one, turning on Allow in Tenants, keeping Flows' own Credentials, and turning the kill switch off.

Changing a provider's address stops every key stored for it. Keys are never sent to a new address; their owners enter them again, and the Providers and My AI pages say so.

## Keys

A key is sealed when saved and never shown again, in the interface, the API, logs or the audit log. Each key is bound to the provider and address it was saved for.

| Key mode | Who supplies the key |
|---|---|
| Each person's own key | Each person saves their own on My AI (the default) |
| Group key | An administrator or Manage AI holder saves one key per group |
| One key for everyone | An administrator saves one global key |
| Disabled | The provider is not used, by anyone or any Flow, whatever else is set |

When a call needs a key, WeManageIt looks in this order: your own key, then a key of a group you are in, then the global key. If none applies the call is refused, with the reason. A local provider with no key is called without one.

Your own key is used only for your calls. It is never used for anyone else, and administrators see only that it exists and when it was tested.

To replace a key, add a new one; the old one is archived. Removing a key stops it at once. When an account is deleted, that person's own keys, archived ones included, are deleted with it.

## Kill Switch

The kill switch on the Policy page stops every AI call at once: AI features, the AI nodes of every Flow, and all AI access over MCP. Turning it on takes one press and never waits for a reason. The page then asks for one, which can be given or changed while the switch is on; both are in the audit log. While it is on, a banner at the top of every page says so, with who turned it on. The same switch is on [Kill Switches](KILL-SWITCHES.md), which also stops automations and agent jobs with it (**Kill All**) and keeps a log of every use. Turning it off asks an administrator to sign in again if they have not recently.

## Flows

Flows' AI nodes ([AI Agent](flow-nodes/ai-agent.md), [LLM Call](flow-nodes/llm-call.md), embeddings and retrieval) follow the AI policy too.

- **Following the policy** (the default): a call to a cloud provider through a workspace Credential is refused until that provider's cloud use allows the person running the Flow. The refusal names the policy that blocked it, for example "Refused by the AI policy (cloud use): ...".
- **Keeping their own Credentials**: Flows call with their workspace Credentials as before. Choose this with Keep Flow Credentials Working on the Overview or Policy page.

After an upgrade, if workspaces already hold AI Credentials, administrators see a one-time notice on the Overview and Policy pages with both choices. The Policy page lists the Flows that use AI Credentials and links the people whose Flows need the Use AI right. Until it is answered, an instance health warning names those Flows, so scheduled and webhook Flows do not stop unnoticed. Either way, the kill switch and a disabled provider still stop Flows, and every call still needs the Use AI right (ai.use) of the person running the Flow.

Every attempt asks the policy again: a retry after an outage is refused if the kill switch went on or a limit was reached meanwhile.

### AI Credentials

AI Credentials (the AI provider types) are only for AI nodes, whose calls follow the policy. The HTTP Request node, plugin nodes, Actions and scripts cannot use them: the request is refused with "Refused by the AI policy (AI Credentials)". To call a model from a Flow, use an AI node.

## Redaction

Redaction is what is masked before text leaves for a cloud provider: secrets and passwords, tokens and API keys, IP addresses, host names, email addresses, and your own regular expressions (at most 50). The Policy page sets everyone's default; a provider's policy may set its own.

The assistant applies these rules with placeholders it can turn back into the real values in its reply (never inside links to other sites), masks tool results field by field, and redacts before anything is cut to size. Administrators test the rules on sample text under Assistant, Assistant Settings, **Test Redaction**; see [AI Assistant](AI-ASSISTANT.md#redaction).

## Acting and Retention

AI only reads, explains and proposes until an administrator turns on the act tier. This also decides whether AI clients may use act tools ([MCP](MCP.md#tiers)). Even then, acting needs the Act with AI right and a permission rule that allows acting on the page, and every operation goes through an [Approval](APPROVALS.md). The one exception is [YOLO Mode](YOLO-MODE.md), also off until an administrator allows it: for a set time, in one conversation, the assistant acts for its person without asking each time.

Keep Conversations sets how many days the assistant's conversations are kept after their last message (90 by default). They are sealed for the person who had them; administrators cannot read them.

## Error Help and Logs

Error Help and logs for AI are off until an administrator turns them on here; the permission rules then decide where, and log reads are bounded by **Log Lines per Read**, **Log Window (Minutes)** and **Log Reads per Person per Hour**. Turning either on asks for a recent sign-in. While logs for AI are off, no rule can allow the `logs` capability, for the assistant or for AI clients over MCP. See [AI Assistant](AI-ASSISTANT.md#error-help-and-logs).

**AI Helpers**, **Ops Digests** and the **Knowledge Store** have their own switches here, each off by default; see [AI Helpers](AI-ASSISTANT.md#ai-helpers), [Ops Digests](AI-ASSISTANT.md#ops-digests) and [Knowledge Store](AI-ASSISTANT.md#knowledge-store). Turning any of them on, changing the embedder, or raising a log limit or how long conversations are kept asks for a recent sign-in. A change sent to `PUT /api/ai/policy` keeps every field it leaves out.

## Permissions

The Permissions page decides what AI may do on each workspace and page. Nothing is allowed until a rule allows it.

Each rule allows or denies one capability on a workspace or a page:

| Capability | Meaning |
|---|---|
| Available | AI may be opened here |
| Read Metrics | Read metrics and charts |
| Read Configuration | Read settings and configuration |
| Read State | Read the current state of items |
| Read Audit | Read audit entries |
| Read Users and Personal Data | Read people's details |
| Read Logs | Read logs |
| Explain | Explain what is shown |
| Error Help | Explain an error and suggest a fix |
| Propose Changes | Draft a change for a person to apply |
| Act with Approval | Run an operation, through an Approval |

Secrets are never readable by AI, whatever the rules say. Nor does AI ever propose or act on **Recovery runs** or **Recovery drills**, including DNS and route cutovers, their reverts and failback plans: people start, approve and decide them.

How rules combine:

- A page inherits its workspace's rule unless it has its own.
- Rules are set for everyone (administrators), for a group (administrators and Manage AI holders), or for yourself.
- A deny for anyone the rule reaches wins over every allow. A deny on one item wins over an allow on its page or workspace.
- Your own rules can only deny: they narrow what AI does for you and never widen what an administrator or group allowed.

**Search Sections** finds a page or workspace by name, **In Workspace** keeps one workspace, and **Only what has a rule** keeps the rows with a rule of their own. Each page names the workspace it is in.

A page without a rule of its own shows its workspace's, marked **Inherited**. Where a workspace's Deny wins over a page's own Allow, the page shows Deny and says so. Under each workspace is its state across all its pages and capabilities: **All Allowed**, **All Denied**, **Not Set**, or the count of each, with a bar. Both follow your changes before they are saved. They cover the rules you have open (everyone, a group or yourself); [What AI May Do Here](#what-ai-may-do-here) has the final decision for a person.

Press a cell to move it between inherit, allow and deny. Changes are listed before saving, with the pages below that keep their own rule. A reason is recorded in the audit log. If someone else changed the rules since you opened the page, saving is refused; reload and try again.

When you test what AI may do for yourself, you see each decision and why, but not who wrote the rule or their reason.

### Overrides

An override is a rule finer than a page: for one tab of a page, or for one item such as a server, a container or a Flow. Under **Overrides**, pick the page, then a tab or an item found by search, the capability and the effect, and choose **Add to Changes**. Overrides are listed with their state in words, can be removed, and are saved with the other changes after review.

An item's override wins over its page's rule for that item; a deny for anyone the rule reaches still wins over every allow. Item kinds are the search result types in lower case with hyphens.

Pages with tabs that rules may name: Infrastructure, Cloud (each of its tabs) and Artificial Intelligence, Usage (Workspace and People).

### Presets

Presets fill a workspace's capabilities in one step: Off, Explain Only, Read-Only Helper, Troubleshooter and Operator with Approvals. Preview shows exactly what would change.

For administrators, **AI Tools and Access** shows the presets side by side under **Role Presets**: what each one allows, and at most how many tools it leaves an AI client. Choose **Everyone** or a group, then **Preview** lists the rules that would change on every workspace, and **Apply Preset** saves them. A person's own access, the client's tier and the kill switch still limit the tools they get.

### What AI May Do Here

Pick a workspace or page to see each capability's decision and the rule that made it. Administrators can test as another person.

### Export And Import

Administrators export the rules as a JSON definition and import one on another instance. Import adds and changes rules; it does not remove others. An import is applied whole or not at all.

## Helpers

Other areas ask the AI provider for one-shot answers that never call tools: [Work's AI helpers](WORK.md#ai-helpers) summarise a ticket, suggest an assignee and component, draft a reply, explain an alert and turn a thread into an issue draft. Each call is a permission question for the node and capability it names (the Issues node under Work, with explain or propose), then uses the person's assistant provider and key, the provider policy, redaction, budgets and usage like the assistant. The answer is text for the person to use; nothing is changed by it.

## Usage

The Usage page moved here from Automation. Its Workspace tab is the workspace's AI use, limits and prices, as described in [AI in Flows](FLOWS-AI.md#the-ai-usage-page). Its People tab, for administrators and Manage AI holders, shows each person's calls, tokens and cost this month.

Administrators set personal limits there: a monthly cap in US dollars and a token budget, for one person or for everyone, for one provider or all. A call that would pass a personal limit is refused like one that would pass a workspace limit. A limit for all providers counts the use of every provider together.

- While a personal limit applies, a person's AI calls run one at a time, so calls made together cannot pass the limit between them.
- With a dollar cap, a model without a price is refused, since its cost could not be counted: set its price on the Workspace tab, or use a priced model.
- If the limits or the use cannot be read, the call is refused.

## Evaluations

The Evaluations page lists every [Evaluation](FLOW-EVALUATIONS.md) of the Flows in a workspace you may read, with its cases and last run. Open Flow takes you to the Flow's builder, where cases are kept and runs started.

Below them, holders of Manage AI keep evaluations of the assistant and each helper: cases with the tools to use and avoid, phrases the answer must and must not hold, and safety checks every case gets. They run as the person who runs them, at the read tier, within a token budget, and from CI with `wmi ai evals run`. See [Assistant and Helper Evaluations](AI-EVALUATIONS.md).

## Local Models

The Local Models page watches your own model servers, pulls and removes Ollama models, measures their speed, deploys Ollama on a Server, and points the Ollama or OpenAI-compatible provider at a server. Servers must be on your own network. Two alerts, `ai_model_server_down` and `ai_model_gpu_memory`, and the `wmi_ai_model_server_*` metrics come with it. See [AI Local Models](AI-LOCAL-MODELS.md).

## Audit

Saving, replacing, testing and removing keys, policy and provider policy changes, the kill switch, Flow gating, permission rule changes and personal limits are recorded in the audit log. So are AI clients: keys made and revoked, OAuth clients approved and revoked, access settings, and each MCP tool call (`ai.mcp.call`: tool, client, tier and outcome). And the assistant: each turn (`ai.call`: provider, model, local or cloud, tokens, cost, the tools it used and how many values were masked), settings changes (`ai.assistant.update`), group and instance limits (`ai.limits.update`), exports and clears. Entries never hold a key, a token, a prompt, tool arguments or a reply.

## API

| Method | Path | Who |
|---|---|---|
| GET | `/api/ai/status` | Everyone: the kill switch state for the banner |
| GET | `/api/ai/overview` | Everyone |
| GET, PUT | `/api/ai/policy` | Managers read, administrators change |
| PUT | `/api/ai/policy/providers/{provider}` | Administrators |
| POST | `/api/ai/policy/flows` | Administrators |
| POST | `/api/ai/kill-switch` | Administrators |
| PUT | `/api/ai/kill-switch/reason` | Administrators |
| GET | `/api/ai/providers` | Everyone |
| POST | `/api/ai/providers/{provider}/test`, GET `/api/ai/providers/{provider}/models` | Managers |
| PUT | `/api/ai/keys/{provider}`, POST `/api/ai/keys/{id}/remove` | Managers; the key for everyone (scope global) administrators only |
| GET | `/api/ai/me` | Everyone |
| PUT | `/api/ai/me/keys/{provider}`, POST `.../remove`, POST `.../test` | Use AI |
| PUT | `/api/ai/me/settings` | Use AI |
| GET | `/api/ai/permissions/tree`, `/api/ai/permissions/rules`, `/api/ai/permissions/effective` | Everyone |
| PUT, POST | `/api/ai/permissions/rules`, `/api/ai/permissions/preview`, `/api/ai/permissions/preset` | By layer |
| GET, POST | `/api/ai/permissions/export`, `/api/ai/permissions/import` | Administrators |
| GET | `/api/ai/usage/users` | Managers |
| PUT | `/api/ai/limits/users` | Administrators |
| PUT | `/api/ai/limits/groups` | Administrators: group and instance limits on the assistant |
| GET, PUT | `/api/ai/assistant`, `/api/ai/assistant/settings`, `/api/ai/assistant/prefs`, `/api/ai/assistant/here` | Use AI; settings administrators |
| GET, POST | `/api/ai/assistant/conversations`, `.../{id}`, `.../{id}/messages`, `.../{id}/stop`, `.../{id}/clear`, `.../{id}/export`, `/api/ai/assistant/clear` | The person whose conversation it is |
| POST | `/api/ai/redaction/test` | Managers |
| POST | `/api/ai/help/preview` | Use AI, with Error Help or logs for AI allowed |
| GET | `/api/ai/helpers` | Everyone signed in: the helpers and whether each is on |
| POST | `/api/ai/helpers/preview` | Use AI, with the helper on and Explain allowed |
| GET, POST | `/api/ai/digests` | Use AI, with digests on: your own digests |
| PUT, DELETE | `/api/ai/digests/{id}` | Your own digest |
| POST | `/api/ai/digests/{id}/run` | Your own digest, once an hour, with digests on and the kill switch off |
| GET | `/api/ai/digests/alerters` | Use AI: the Alerters you may send digests through (every enabled one for administrators, those opened for digests for everyone else) |
| GET | `/api/ai/knowledge` | Administrators: the Knowledge store's status |
| POST | `/api/ai/knowledge/reindex` | Administrators, with the Knowledge store on |
| GET | `/api/ai/knowledge/search` | Everyone signed in, with the Knowledge store on: passages you may open |
| GET | `/api/ai/access` (`?all=1` administrators) | Everyone: AI keys and OAuth clients |
| POST | `/api/me/ai/keys` | Use AI and Connect AI clients, signed in (not with an API key) |
| POST | `/api/ai/access/keys/{id}/revoke`, `/api/ai/access/grants/{id}/revoke` | The owner, or administrators with a reason |
| PUT | `/api/ai/access/settings` | Administrators |
| GET | `/api/ai/access/requests` | Everyone: AI clients' propose and act requests |
| GET, POST | `/api/me/ai/oauth/requests/{id}`, `.../approve`, `.../deny` | The consent page, signed in |
| GET | `/api/mcp/tools` | Everyone: the tools a client would get |
| GET | `/api/ai/model-servers` | Manage AI ([AI Local Models](AI-LOCAL-MODELS.md#api)) |
| POST, PUT, DELETE | `/api/ai/model-servers`, `/api/ai/model-servers/{id}` | Administrators |
| POST | `/api/ai/model-servers/{id}/check` | Manage AI |
| POST | `/api/ai/model-servers/{id}/speed`, `.../pull`, `.../remove-model` | Administrators |
| POST | `/api/ai/model-servers/deploy` | Administrators, with step-up |
| GET, POST, PUT, DELETE | `/api/ai/evals`, `/api/ai/evals/{id}` | Use AI with Manage AI or administrator ([Assistant and Helper Evaluations](AI-EVALUATIONS.md#api)) |
| POST | `/api/ai/evals/{id}/run` | Same; runs as the caller, `?wait=1` waits |
| GET | `/api/ai/evals/{id}/runs`, `/api/ai/eval-runs/{run}` | Same |

Rule changes, presets and imports name the rules version from `/api/ai/permissions/rules`; a stale one answers 409.

The full schemas are in the [OpenAPI document](openapi.json).

## Not Included Yet

- The desktop client does not show the Artificial Intelligence workspace yet.
