# Artificial Intelligence

The Artificial Intelligence workspace is where you decide which language model providers WeManageIt may use, who may use them, with whose key, and what AI may read or do on each page. Flows' AI nodes follow the same rules: see [AI in Flows](FLOWS-AI.md).

Nothing reaches a cloud provider until an administrator allows it. Local providers on your own network are allowed for everyone who holds the Use AI right.

The workspace has these pages:

| Page | Who sees it | What it holds |
|---|---|---|
| Overview | Everyone | Which providers you may use and why, the kill switch state, this month's totals |
| My AI | Everyone | Your own provider keys, your default models, your use and limits this month |
| Providers | Everyone | Each provider, where it runs and whether you may use it; for managers its policy and shared keys |
| Permissions | Everyone | What AI may do on each workspace and page, and the rules for you, your groups or everyone |
| Policy | Administrators | The kill switch, how Flows are gated, redaction, the act tier and retention |
| Usage | Workspace members and managers | A workspace's AI use, limits and prices; each person's use and personal limits |
| Evaluations | Workspace members | Every Evaluation of a workspace's Flows with its last run |

## Rights

| Right | What it allows |
|---|---|
| Use AI | Use local providers, cloud providers the policy enables for you, your own keys, and the AI calls of Flows you run |
| Manage AI | Read the policy and everyone's usage, save and test global and group keys, and set group permission rules |
| Act with AI | Let AI run operations for you, always through an Approval, where the policy and the rules allow acting |

Administrators hold all three. The policy itself, the rules for everyone and the kill switch stay with administrators. Nobody, administrators included, can read or use someone else's own key.

The Artificial Intelligence workspace is part of the main instance; it is not opened inside tenants yet.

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

A provider is local only when it is Ollama or an OpenAI-compatible server and its address is on your private network: a private, loopback or link-local IP, or a name that resolves only to those. Any other address is cloud, and follows the provider's cloud use setting. Cloud addresses must use HTTPS.

The address is checked again on every connection, against the IP actually dialled: a local provider may only reach private addresses, a cloud provider only public ones, and cloud metadata addresses are never reached. Redirects are not followed.

### Provider Policy

An administrator opens Edit Policy on a provider to set:

- **Cloud Use**: off (the default), everyone with Use AI, or only chosen groups.
- **Keys**: whose key is used, see [Keys](#keys).
- **Address**: for Ollama and OpenAI-compatible servers.
- **Allowed Models**: one per line. Empty allows any model; otherwise a call naming another model is refused.
- **Default Model**: used when a caller names none.

Changing a provider's address stops every key stored for it. Keys are never sent to a new address; their owners enter them again, and the Providers and My AI pages say so.

## Keys

A key is sealed when saved and never shown again, in the interface, the API, logs or the audit log. Each key is bound to the provider and address it was saved for.

| Key mode | Who supplies the key |
|---|---|
| Each person's own key | Each person saves their own on My AI (the default) |
| Group key | A manager saves one key per group |
| One key for everyone | A manager saves one global key |
| Disabled | The provider is not used |

When a call needs a key, WeManageIt looks in this order: your own key, then a key of a group you are in, then the global key. If none applies the call is refused, with the reason. A local provider with no key is called without one.

Your own key is used only for your calls. It is never used for anyone else, and administrators see only that it exists and when it was tested.

To replace a key, add a new one; the old one is archived. Removing a key stops it at once.

## Kill Switch

The kill switch on the Policy page stops every AI call at once: AI features, the AI nodes of every Flow, and all AI access over MCP. Turning it on asks for a reason, which everyone sees on the AI pages. Turning it off asks an administrator to sign in again if they have not recently.

## Flows

Flows' AI nodes ([AI Agent](flow-nodes/ai-agent.md), [LLM Call](flow-nodes/llm-call.md), embeddings and retrieval) follow the AI policy too.

- **Following the policy** (the default): a call to a cloud provider through a workspace Credential is refused until that provider's cloud use allows the person running the Flow. The refusal names the policy that blocked it, for example "Refused by the AI policy (cloud use): ...".
- **Keeping their own Credentials**: Flows call with their workspace Credentials as before. Choose this with Keep Flow Credentials Working on the Overview or Policy page.

After an upgrade, if workspaces already hold AI Credentials, administrators see a one-time notice on the Overview and Policy pages with both choices. Either way, the kill switch still stops Flows, and every call still needs the Use AI right of the person running the Flow.

## Redaction

Redaction is what is masked before text leaves for a cloud provider: secrets and passwords, tokens and API keys, IP addresses, host names, email addresses, and your own regular expressions (at most 50). The Policy page sets everyone's default; a provider's policy may set its own.

## Acting And Retention

AI only reads, explains and proposes until an administrator turns on the act tier. Even then, acting needs the Act with AI right and a permission rule that allows acting on the page, and every operation goes through an [Approval](APPROVALS.md).

Keep Conversations sets how many days AI conversations are kept.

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
| Act With Approval | Run an operation, through an Approval |

Secrets are never readable by AI, whatever the rules say.

How rules combine:

- A page inherits its workspace's rule unless it has its own.
- Rules are set for everyone (administrators), for a group (administrators and Manage AI holders), or for yourself.
- A deny for anyone the rule reaches wins over every allow. A deny on one item wins over an allow on its page or workspace.
- Your own rules can only deny: they narrow what AI does for you and never widen what an administrator or group allowed.

Press a cell to move it between inherit, allow and deny. Changes are listed before saving, with the pages below that keep their own rule. A reason is recorded in the audit log.

### Presets

Presets fill a workspace's capabilities in one step: Off, Explain Only, Read-Only Helper, Troubleshooter and Operator With Approvals. Preview shows exactly what would change.

### What AI May Do Here

Pick a workspace or page to see each capability's decision and the rule that made it. Administrators can test as another person.

### Export And Import

Administrators export the rules as a JSON definition and import one on another instance. Import adds and changes rules; it does not remove others.

## Usage

The Usage page moved here from Automation. Its Workspace tab is the workspace's AI use, limits and prices, as described in [AI in Flows](FLOWS-AI.md#the-ai-usage-page). Its People tab, for administrators and Manage AI holders, shows each person's calls, tokens and cost this month.

Administrators set personal limits there: a monthly cap in US dollars and a token budget, for one person or for everyone, for one provider or all. A call that would pass a personal limit is refused like one that would pass a workspace limit.

## Evaluations

The Evaluations page lists every [Evaluation](FLOW-EVALUATIONS.md) of the Flows in a workspace you may read, with its cases and last run. Open Flow takes you to the Flow's builder, where cases are kept and runs started.

## Audit

Saving, replacing, testing and removing keys, policy and provider policy changes, the kill switch, Flow gating, permission rule changes and personal limits are recorded in the audit log. Entries never hold a key, a prompt or a reply.

## API

| Method | Path | Who |
|---|---|---|
| GET | `/api/ai/overview` | Everyone |
| GET, PUT | `/api/ai/policy` | Managers read, administrators change |
| PUT | `/api/ai/policy/providers/{provider}` | Administrators |
| POST | `/api/ai/policy/flows` | Administrators |
| POST | `/api/ai/kill-switch` | Administrators |
| GET | `/api/ai/providers` | Everyone |
| POST | `/api/ai/providers/{provider}/test`, GET `/api/ai/providers/{provider}/models` | Managers |
| PUT | `/api/ai/keys/{provider}`, POST `/api/ai/keys/{id}/remove` | Managers |
| GET | `/api/ai/me` | Everyone |
| PUT | `/api/ai/me/keys/{provider}`, POST `.../remove`, POST `.../test` | Use AI |
| PUT | `/api/ai/me/settings` | Use AI |
| GET | `/api/ai/permissions/tree`, `/api/ai/permissions/rules`, `/api/ai/permissions/effective` | Everyone |
| PUT, POST | `/api/ai/permissions/rules`, `/api/ai/permissions/preview`, `/api/ai/permissions/preset` | By layer |
| GET, POST | `/api/ai/permissions/export`, `/api/ai/permissions/import` | Administrators |
| GET | `/api/ai/usage/users` | Managers |
| PUT | `/api/ai/limits/users` | Administrators |

The full schemas are in the [OpenAPI document](openapi.json).

## Not Included Yet

- The AI assistant panel on each page, connectors and AI over MCP tools come in later phases.
- The desktop client does not show the Artificial Intelligence workspace yet.
- Permission rules for single items and page tabs are supported by the engine but not yet offered on the page.
