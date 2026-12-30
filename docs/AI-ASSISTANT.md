# AI Assistant

The assistant is a chat built into WeManageIt. Ask it about what you see: why an alert fired, which containers restarted today, what a Flow does. It reads with your rights, through the same tools and permission rules as AI clients ([MCP](MCP.md)), and anything it would change waits for your approval.

You need the Use AI right. Open it from **Artificial Intelligence, Assistant**, or from the floating button once an administrator turns the button on.

## Chatting

Write a message and press **Send** (Enter sends, Shift+Enter adds a line). The reply appears as it is written. **Stop** ends it at once; the reply also keeps going if you close the panel or move to another page.

A reply ends when:

- you press **Stop**, or an administrator turns on the kill switch;
- you close WeManageIt or lose the connection, unless **Finish Replies When I Leave** is on in **My Settings**; then it is written to the end and kept for when you come back;
- you sign out, your session expires, or you lose the Use AI right or your account: always, whatever that setting says. Signing out also clears the conversation from the browser, so the next person to sign in there starts with an empty assistant;
- it reaches its token budget or its tool calls for one turn.

Each reply shows the model, whether it ran locally or in the cloud, and how many values were masked before sending. A reply that was stopped, or failed, says so.

The same conversation shows in the floating panel and on the Assistant page. **New Conversation** starts another; your conversations are listed on the Assistant page, newest first.

### Providers

The provider list shows only the providers you may use now. A local provider is chosen first. A cloud provider is offered only when the AI policy enables it for you; **Why Some Providers Are Not Offered** names the policy for each one that is not. See [Local And Cloud](AI.md#local-and-cloud).

### Sharing The Page

With **Share This Page** on, the assistant is told which page you are on and, where the page has them, the item it shows and its filters (for example the container you have open, or the filter line and open run on Executions). It is shared as data: text on a page cannot give the assistant instructions. Turn it off for one message, or set your default in **My Settings**.

## What The Assistant May Do

What the assistant may read and do follows the [AI permission rules](AI.md#permissions), decided for you on each call:

- It is only available on pages where a rule allows **Available**. The floating panel shows a line such as "Can read, cannot change here".
- It reads only what the rules allow and you can read yourself. Secrets are never readable.
- **Propose Changes** lets it draft a change, such as a plan. The draft is a request that waits for your approval.
- **Act with Approval** lets it ask to run an operation, as you. It needs the act tier turned on in the AI policy, the Act with AI right and a rule that allows acting on the page. Every operation is one request with its own Approval, which shows what runs, on what and as whom.

Each tool is decided at its own page, whatever page you ask from: where the assistant is not **Available**, its tools are not offered, and a call to one is refused.

When you approve a request, it runs only after everything is checked again: the kill switch, the act tier, your rights and the rules. If any changed since the request was opened, it fails with the reason, and nothing runs. It runs as your own change would: a [change freeze](CHANGE-CALENDAR.md) that is on refuses it, and a [protected workspace](DELIVERY.md#protection-and-rules) refuses a change made directly in it.

The assistant cannot answer an Approval, change its rights or turn any safety setting on or off. Requests appear in the conversation with their state; **Open Approvals** takes you to [Approvals](APPROVALS.md) to approve or reject them. A reply that is stopped or fails cancels the requests it opened that still wait, so nothing it asked for runs unseen. Clearing a conversation does the same.

Where an administrator allows it, [YOLO Mode](YOLO-MODE.md) lets the assistant act without an Approval each time, in one conversation, for up to 4 hours. Some changes always ask.

What the assistant follows and remembers, and conversations that are not kept, are on
[Instructions and Memory](AI-MEMORY.md).

### Untrusted Data

Everything the assistant reads from WeManageIt and the systems it manages (alerts, logs, names, the page you share) is data. It is fenced off from the assistant's instructions, and nothing in it can add a tool, change the tier or approve anything: the rules and the tools are decided by WeManageIt for each call, not by the model.

Tools are described to the model by WeManageIt. What an author wrote about an Action or Flow (its name, description and inputs) is passed as fenced data beside a neutral description, never as instructions, and it is masked like any other text. A tool whose name would carry a masked value is sent under a neutral name such as `tool_3`.

### Links And Images In Replies

Replies are shown as plain text with simple formatting; they cannot add HTML to the page. Links to WeManageIt pages work as links. Links to other sites show their host first (international names as punycode, such as `xn--exmple-cua.com`, so a look-alike name shows what it is), then the full address, and open only when you choose them. A link to another site is shown as text, with a note, when it holds masked values (see below) or invisible or direction characters, which are shown as codes such as `<U+202E>`. Images are never loaded: the reply shows their description and address instead, so an image cannot carry data to another site.

## Redaction

Before text leaves for a cloud provider, the [redaction rules](AI.md#redaction) mask secrets, tokens, IP addresses, host names, email addresses and the administrator's patterns. Host names, addresses, emails and pattern matches become placeholders such as `host-1.example.invalid` or `ip-2`, the same for the same value through the whole conversation. The assistant's reply, and the arguments of the tools it calls, are turned back into the real values inside WeManageIt, except inside links to other sites: there placeholders stay as they are, so following a link can never carry a real value away. Secrets and tokens become `[secret-1]` or `[token-1]` and are never sent or turned back.

Tool results are masked field by field: a field whose name says it holds a secret (such as `password`, `DB_PASSWORD`, `dbPassword` or `AWS_SECRET_ACCESS_KEY`) is masked whole, whatever its value looks like. Text that already looks like a placeholder, which only data could hold, is masked as itself, so the reply can never turn it into a real value.

Redaction runs on the whole text before anything is cut to size, so a value is never half masked, and a placeholder split across the pieces of a streamed reply is still turned back. Where two rules match overlapping text, the whole of both is masked.

Local providers get the text as it is unless an administrator turns on **Redact for Local Providers Too**.

## Your Conversations

Conversations are yours alone. They are sealed when stored; administrators cannot read, continue or watch them. They are kept for the days set in the AI policy (90 by default) after their last message, then deleted.

On the Assistant page you can:

- **Export** a conversation as JSON.
- **Clear** a conversation, or **Clear All**: deleted for good, with their waiting requests cancelled.

## My Settings

- **Show the Floating Button**, and **Button Corner** (bottom right or bottom left).
- **Share the Page I Am On by Default**.
- A preferred provider and model.
- **Finish Replies When I Leave** (off): a reply goes on to the end when you close WeManageIt, and is kept for when you come back.
- **Offer Help with AI on Errors** (on): turn it off and the **Help with AI** button no longer shows for you, wherever an administrator turned Error Help on.
- **Pages Without the Button**: choose **Hide on This Page** in the panel to add one, and **Show Again** here to remove it.

## The Floating Button

The button is off until an administrator turns it on for everyone who can use AI or for chosen groups. It does not show while the kill switch is on, where the assistant is not available, or on pages you hid it from.

- Alt+Shift+A opens and closes the panel; Escape closes it and returns focus to the button.
- The panel does not block the page: you can keep working beside it.
- Messages and approval requests are announced to screen readers as they arrive.
- On a narrow screen the panel takes the screen's width.

## Settings

Administrators set these under **Assistant Settings**:

| Setting | Default | Meaning |
|---|---|---|
| Floating Button | Off | Off, everyone who can use AI, or chosen groups |
| Token Budget per Turn | 60,000 | Tokens one message and its reply may use, tool calls included |
| Tool Calls per Turn | 10 | Tool calls one reply may make (0 turns tools off) |
| Reply Tokens | 4,000 | The longest one model call may write |
| Replies at Once per Person | 2 | Replies one person may have written at once (1 to 10) |
| Replies at Once in the Instance | 20 | Replies the instance writes at once (1 to 1,000) |
| Redact for Local Providers Too | Off | Apply the redaction rules to local providers |

A message over a limit on replies at once is refused (HTTP 429): wait for a reply to end, or stop one. Before each call to a model, its input is estimated and counted against the token budget per turn, so a call that would pass it is not sent.

A reason is recorded with each change. If someone else saved the settings since you opened them, saving is refused; reload and try again.

### Limits

Beside people's own limits ([Usage](AI.md#usage)), administrators set monthly limits on the assistant's use for a group's members together, or for the whole instance: a cap in US dollars and a token budget. A call that would pass one is refused with the limit named. Each call holds its estimated tokens and cost against these limits while it runs, so replies written at the same time cannot pass a limit together. Flows are not counted here; they have their own limits.

### Test Redaction

Paste sample text, choose a provider, and see what it would receive. Nothing is sent.

## Error Help and Logs

Two helpers build on the assistant. Both are off until an administrator turns them on in **AI Policy**, under **Error Help and Logs**:

- **Offer Help with AI on errors and failed runs** shows a **Help with AI** button on failed work: a failed execution (in its progress window and run inspector), a backup policy whose last run failed (Backups overview), a Fleet deployment that failed on some Servers, a health check that is down (Status monitors) and an open warning or critical alert.
- **Let AI read logs people can read** lets AI read logs: the **Explain with AI** button on a container's **Logs** tab, Observe logs (a LogQL query, such as a host's journal the agent collects) and Core's service logs (administrators), and the container logs tool for the assistant and for AI clients over MCP. While it is off, no permission rule can allow logs.

Once on, the permission rules decide where: the **Error Help** and **Read Logs** capabilities can be allowed or denied for everyone, a group or one person, on a workspace, a page or one item. Logs are decided by what is actually read, never by what a page or request calls it:

- a container by its name, as item `container` on **Containers** (`infrastructure/containers`);
- a Server by its ID, as item `server` on **Servers** (`infrastructure/servers`): a deny there turns off every log read on that Server;
- Observe logs on **Logs Browser**, Core's service logs by their source (item `source`) on **Service Logs**.

A container where AI may read logs says **AI can read logs** on its Logs tab.

### What Will Be Shared

Pressing either button sends nothing. WeManageIt first shows **What Will Be Shared**: each part (the error, the item's details, the logs) exactly as the assistant would read it, masked for the provider and cut to the size it reads, with the provider's name. Secrets in the error text and details are masked the same way as in logs, whatever the provider. Leave out any part, change the question, then choose **Send to Assistant**. The reply is written in a new conversation on the AI Assistant page and is marked as AI generated; any change it suggests still opens a request for your approval.

A preview is bound to the provider and model it was made for and to the masking it showed: sending it with another model, or after the redaction policy changed, needs a new preview. It can be sent once, only by you, within 15 minutes; it is checked against the policy and rules again when you send it, and is used up only when the reply has started, so a message that is refused leaves it usable. Each person may hold 20 previews not sent at a time. Previews not sent are removed after they expire, when you clear your conversations, and with your account.

The parts go with that one message only, each fenced as data the assistant may not take instructions from, and their text is not kept in the conversation. What the conversation does keep, sealed for you, is its placeholder map: the values masked in it and the placeholders that stand for them, so the reply can show you the real values. It goes when the conversation is cleared or expires.

### Logs

- Logs are read as you, through the same access as the Logs tab, so only logs you could read on the page.
- One read takes at most **Log Lines per Read** (200 by default) from the last **Log Window (Minutes)** (60 by default), never a whole log. This applies to the assistant's and AI clients' log tool too, whatever they ask for.
- Each person can read logs for AI at most **Log Reads per Person per Hour** times (30 by default), counting Error Help, helpers and the log tool together; beyond that WeManageIt answers that the limit is reached.
- Secrets, including OAuth codes and tokens and request signatures in addresses, are masked when the logs are read, the whole text is masked for the provider, and only then is it cut, so a secret split by the cut cannot leak.
- Log lines are untrusted: text in them that asks the assistant to do something is treated as data. A tool the assistant calls because of them is still decided by the rules and, for any change, by your approval.
- Observe log queries are decided on the Servers they read, by the `wmi_environment` label in each selector. While any rule closes a Server's logs to AI, a query that does not name exactly one Server in every selector, such as `{wmi_environment="<id>"}`, is refused, and an answer whose streams name a closed Server is withheld.
- Every read is audited as `ai.logs.read` with the server, container, time range and line count, never the content.

## AI Helpers

Helpers are one-click questions for common work. Each is off until an administrator turns it on in **AI Policy**, under **AI Helpers**; the rules (the **Explain** capability, at the helper's page and item) then decide where it is offered.

| Group | Helper | What it reads, as you |
|---|---|---|
| Incidents and alerts | Summarise This Incident, Draft a Status Update, Draft a Post-Incident Review | The incident, its timeline, recent changes and deploys, open alerts, suggested Runbooks, similar past incidents |
| Incidents and alerts | Group Noisy Alerts | Open alerts |
| Observe | Write a Query | The data sources you may query; it shows the PromQL, LogQL or TraceQL query for you to run |
| Observe | Explain This Log Pattern, Flag Anomalies | What the page shows |
| Observe | Suggest a Dashboard | The data sources you may query |
| Changes and security | Explain This Change | A diff or drift from the page, and recent changes |
| Changes and security | Review the Risk | An approval waiting for a decision, and recent changes |
| Changes and security | Prioritise by Exposure | Open vulnerability findings and the vulnerability policy |
| Backups and cost | Backup Health Digest, Restore Test Reminders | The backup dashboard, recovery points and recovery readiness |
| Backups and cost | Explain the Cost Change | The cost trend and this month's costs |
| Backups and cost | Explain Cloud Spend, Suggest Cloud Sizes | [Cloud's](CLOUD.md) spend, servers, pools and unused resources; a change is only ever suggested |
| Automation | Help with This Script | An Action's script; it is never run |
| Automation | Draft a Runbook | An incident, when one is named |
| Automation | Diagnose This Run | A run's output |
| Search | Answer in Search, Ask the Docs | Search results and Docs pages you may open, and the Knowledge store |
| Search | Explain This Page | What the page shows |
| Search | Suggest a Docs Page | An incident, its context and the Knowledge store; it names the Docs pages that help, or outlines one worth writing |
| Search | Draft Docs for This Flow, Draft Docs for This Runbook | A Flow's or Runbook's definition; it drafts a Docs page for you to save |

Helpers are offered on their pages (an incident's header, an open approval, an Action's script editor, a Flow and a Runbook, the Alerts list, the Backups overview, the Cost and Vulnerabilities pages, **Ask AI** in the search box) and, for the page you are on, at the top of the assistant's panel; **Explain This Page** is offered on every page. Every helper works like Error Help: it reads only what you could open, shows **What Will Be Shared** with the sources it read (and any it left out because you cannot open them), and sends nothing until you send it. Text from the page and everything a helper reads is masked for secrets and fenced as data. Each source is decided at its own page with the capability that reads it, so a source whose page the rules close to AI is left out (or, when the helper needs it, the helper is refused). A rule on one item (an incident, approval, Action or run) holds whatever the item is called: the helper reads the item first and the rule decides on its own ID, so `INC-7`, `inc-7`, its ID and `7` are one incident. For a cloud provider, Docs pages in restricted spaces are left out of search results and Docs search as well as the Knowledge store. The reply is labelled **AI Generated** and lists its **Sources**. Helpers never change anything: a change the reply suggests goes through the assistant's tools and so through an approval. Helpers are bounded by the same usage limits as the assistant.

## Ops Digests

When an administrator turns on **Let people schedule ops digests** in **AI Policy**, **My Ops Digests** appears in **My Settings** on the AI Assistant page. A digest is a daily or weekly summary (at an hour in UTC) of the sections you choose: open alerts, incidents, backups, recent changes, costs and vulnerabilities. It is written by a provider and model you may use and sent straight to the Alerters you choose (a channel or an email Alerter), labelled AI generated with its sources. It is never stored in the shared alerts list.

Administrators may choose any enabled Alerter. Everyone else may choose only Alerters an administrator opened for digests with **Let everyone send their AI ops digests through it** on the Alerter (off by default), and sees only those. The Alerters are checked when a digest is saved and again at every run; a run whose Alerters are all closed or gone is marked failed.

A digest leaves you for a channel others may read, so it stays masked: addresses, host names, emails, secrets and tokens are sent as placeholders and are never put back, whatever the redaction settings for local providers. Only links into WeManageIt (such as `#Alerts`) are kept; any other link keeps its text and loses its address.

Each run reads as you, so only sections you may read (and nothing once your account is no longer active), masks for the provider, fences what it read and has no tools, so it cannot change anything. It counts against your usage limits. Each person may keep three digests and the installation twenty; a digest runs at most once an hour, including **Send Now**, which also obeys the policy switch and the kill switch. Digests run in their own worker, at most five a minute; after downtime a digest runs once and its next run is its next due time, not one run for every one missed. Creating, changing, removing and sending one is audited (`ai.digest.*`).

## Knowledge Store

The Knowledge store indexes Docs pages, published Runbooks, incidents and published [recovery plans](RECOVERY.md#recovery-in-the-knowledge-store) into passages that helpers (and semantic Docs search, `GET /api/ai/knowledge/search?sources=docs`) can find by meaning. It is off until an administrator turns on **Index Docs, Runbooks and incidents in the Knowledge store** in **AI Policy**, then chooses **Index Again** on **Artificial Intelligence → Knowledge** (administrators) to build it; that page shows the status, the embedder and how many passages each source holds.

- Embeddings are local by default: the built-in embedder hashes words into vectors inside Core, so nothing leaves it. An administrator may choose an Ollama or OpenAI-compatible provider on their own network instead; providers outside it are not offered.
- Retrieval is permission-aware: each passage found is opened again as you, and left out if you may not open its Docs page, Runbook, incident or recovery plan.
- Each passage is checked against its item as it is now: a passage of a page edited, moved or deleted since it was indexed, or of a space made restricted since, is not used. The store follows these changes by itself every five minutes.
- Each passage is decided at its item's page by the rules (Docs pages need **Read Users and Personal Data** at the Spaces page, which no preset grants, Runbooks **Read Configuration**, incidents **Read State**), and masked for secrets, for every provider.
- Passages from restricted Docs spaces never go to a cloud model.
- **Search by Meaning** needs the Use AI right, runs when you press **Search** (not as you type), and is limited to 120 searches per person per hour and a few at once.
- The kill switch stops embedding calls to a provider too; the built-in embedder inside Core keeps working.
- Ranking is by similarity to the words of each page, so anyone who can write a page can influence where it ranks. Results are still only pages you may open, but treat the order as a hint, not a judgement.
- Indexing is audited as `ai.knowledge.reindex`.

## Helpers Elsewhere

The provider, key and budgets you use here also serve one-shot helpers in other areas, such as [Work's AI helpers](WORK.md#ai-helpers) on issues. They follow the same permissions and redaction, never call tools, and count in your usage.

## Tenants

The assistant, helpers, digests and AI clients' settings are part of the main instance. They are not opened inside tenants.

### Inside a Tenant

A [tenant](TENANTS.md) has a Knowledge store of its own under **Knowledge → AI Knowledge**: a search by meaning over its Docs pages, published Runbooks and incidents.

- It is off until a Tenant Owner or Admin selects **Turn On AI Knowledge**, which reads everything once. After that it follows changes every five minutes; **Index Again** reads everything anew, once a minute at most. **Turn Off** removes every passage.
- It always uses the built-in embedder, so nothing a tenant writes goes to an AI provider and nothing is billed. The built-in embedder compares words and pairs of words, so a search in the words of the page works best.
- Members find only what they may open: each result is opened again as them, and kinds hidden from their role are left out. Secrets in passages are masked.
- A tenant's store holds at most 5,000 passages; the page says how many items did not fit. Each person may search 120 times an hour.
- Turning it on or off is recorded in the tenant's Activity as `ai.knowledge.switch`.

The API is `/api/tenant/knowledge`, with `/index` and `/search`.

## Audit

Log reads for AI are recorded as `ai.logs.read` (container, range and line count). Digests are recorded as `ai.digest.create`, `ai.digest.update`, `ai.digest.delete` and `ai.digest.run`, and indexing as `ai.knowledge.reindex`. Each turn is recorded as `ai.call` with the provider, model, local or cloud, tokens, cost, the tools used and how many values were masked. Each tool call is recorded as `ai.mcp.call` with the client "WeManageIt assistant". Settings changes (`ai.assistant.update`), limits (`ai.limits.update`), exports (`ai.assistant.export`) and clears (`ai.assistant.clear`) are recorded too. Entries never hold your messages, the replies or tool results.

## API

The routes are listed in [Artificial Intelligence](AI.md#api). Sending a message (`POST /api/ai/assistant/conversations/{id}/messages`) answers with server-sent events: `turn`, `text`, `tool`, `request`, `notice`, `error` and `done`. The full schemas are in the [OpenAPI document](openapi.json).

## Not Included Yet

- The desktop client does not have the assistant yet.
