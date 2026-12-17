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
- **Act With Approval** lets it ask to run an operation, as you. It needs the act tier turned on in the AI policy, the Act with AI right and a rule that allows acting on the page. Every operation is one request with its own Approval, which shows what runs, on what and as whom.

Each tool is decided at its own page, whatever page you ask from: where the assistant is not **Available**, its tools are not offered, and a call to one is refused.

When you approve a request, it runs only after everything is checked again: the kill switch, the act tier, your rights and the rules. If any changed since the request was opened, it fails with the reason, and nothing runs. It runs as your own change would: a [change freeze](CHANGE-CALENDAR.md) that is on refuses it, and a [protected workspace](DELIVERY.md#protection-and-rules) refuses a change made directly in it.

The assistant cannot answer an Approval, change its rights or turn any safety setting on or off. Requests appear in the conversation with their state; **Open Approvals** takes you to [Approvals](APPROVALS.md) to approve or reject them. A reply that is stopped or fails cancels the requests it opened that still wait, so nothing it asked for runs unseen. Clearing a conversation does the same.

### Untrusted Data

Everything the assistant reads from WeManageIt and the systems it manages (alerts, logs, names, the page you share) is data. It is fenced off from the assistant's instructions, and nothing in it can add a tool, change the tier or approve anything: the rules and the tools are decided by WeManageIt for each call, not by the model.

Tools are described to the model by WeManageIt. What an author wrote about an Action or Flow (its name, description and inputs) is passed as fenced data beside a neutral description, never as instructions, and it is masked like any other text. A tool whose name would carry a masked value is sent under a neutral name such as `tool_3`.

### Links And Images In Replies

Replies are shown as plain text with simple formatting; they cannot add HTML to the page. Links to WeManageIt pages work as links. Links to other sites show their host first (international names as punycode, such as `xn--exmple-cua.com`, so a look-alike name shows what it is), then the full address, and open only when you choose them. A link to another site is shown as text, with a note, when it holds masked values (see below) or invisible or direction characters, which are shown as codes such as `<U+202E>`. Images are never loaded: the reply shows their description and address instead, so an image cannot carry data to another site.

## Redaction

Before text leaves for a cloud provider, the [redaction rules](AI.md#redaction) mask secrets, tokens, IP addresses, host names, email addresses and the administrator's patterns. Host names, addresses, emails and pattern matches become placeholders such as `host-1.example.invalid` or `ip-2`, the same for the same value through the whole conversation. The assistant's reply, and the arguments of the tools it calls, are turned back into the real values inside WeManageIt, except inside links to other sites: there placeholders stay as they are, so following a link can never carry a real value away. Secrets and tokens become `[secret-1]` or `[token-1]` and are never sent or turned back.

Tool results are masked field by field: a field whose name says it holds a secret (such as `password`, `DB_PASSWORD`, `dbPassword` or `AWS_SECRET_ACCESS_KEY`) is masked whole, whatever its value looks like. Text that already looks like a placeholder, which only data could hold, is masked as itself, so the reply can never turn it into a real value.

Redaction runs on the whole text before anything is cut to size, so a value is never half masked, and a placeholder split across the pieces of a streamed reply is still turned back. Where two rules match overlapping text, the whole of both is masked.

Local providers get the text as it is unless an administrator turns on **Redact For Local Providers Too**.

## Your Conversations

Conversations are yours alone. They are sealed when stored; administrators cannot read, continue or watch them. They are kept for the days set in the AI policy (90 by default) after their last message, then deleted.

On the Assistant page you can:

- **Export** a conversation as JSON.
- **Clear** a conversation, or **Clear All**: deleted for good, with their waiting requests cancelled.

## My Settings

- **Show The Floating Button**, and **Button Corner** (bottom right or bottom left).
- **Share The Page I Am On By Default**.
- A preferred provider and model.
- **Finish Replies When I Leave** (off): a reply goes on to the end when you close WeManageIt, and is kept for when you come back.
- **Offer Help With AI On Errors** (on): turn it off and the **Help With AI** button no longer shows for you, wherever an administrator turned Error Help on.
- **Pages Without The Button**: choose **Hide On This Page** in the panel to add one, and **Show Again** here to remove it.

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
| Token Budget Per Turn | 60,000 | Tokens one message and its reply may use, tool calls included |
| Tool Calls Per Turn | 10 | Tool calls one reply may make (0 turns tools off) |
| Reply Tokens | 4,000 | The longest one model call may write |
| Replies At Once Per Person | 2 | Replies one person may have written at once (1 to 10) |
| Replies At Once In The Instance | 20 | Replies the instance writes at once (1 to 1,000) |
| Redact For Local Providers Too | Off | Apply the redaction rules to local providers |

A message over a limit on replies at once is refused (HTTP 429): wait for a reply to end, or stop one. Before each call to a model, its input is estimated and counted against the token budget per turn, so a call that would pass it is not sent.

A reason is recorded with each change. If someone else saved the settings since you opened them, saving is refused; reload and try again.

### Limits

Beside people's own limits ([Usage](AI.md#usage)), administrators set monthly limits on the assistant's use for a group's members together, or for the whole instance: a cap in US dollars and a token budget. A call that would pass one is refused with the limit named. Each call holds its estimated tokens and cost against these limits while it runs, so replies written at the same time cannot pass a limit together. Flows are not counted here; they have their own limits.

### Test Redaction

Paste sample text, choose a provider, and see what it would receive. Nothing is sent.

## Error Help And Logs

Two helpers build on the assistant. Both are off until an administrator turns them on in **AI Policy**, under **Error Help And Logs**:

- **Offer Help With AI on errors and failed runs** shows a **Help With AI** button on a failed execution (in its progress window).
- **Let AI read logs people can read** lets AI read container logs: the **Explain With AI** button on a container's **Logs** tab, and the container logs tool for the assistant and for AI clients over MCP. While it is off, no permission rule can allow logs.

Once on, the permission rules decide where: the **Error Help** and **Read Logs** capabilities can be allowed or denied for everyone, a group or one person, on a workspace, a page or one item such as a single container. A container where AI may read logs says **AI can read logs** on its Logs tab.

### What Will Be Shared

Pressing either button sends nothing. WeManageIt first shows **What Will Be Shared**: each part (the error, a short summary of the item, the logs) exactly as the assistant would read it, masked for a cloud provider and cut to the size it reads. Leave out any part, change the question, then choose **Send To Assistant**. The reply is written in a new conversation on the AI Assistant page and is marked as AI generated; any change it suggests still opens a request for your approval.

The parts go with that one message only, as data the assistant may not take instructions from, and are not kept in the conversation. A preview can be sent once, only by you, within 15 minutes; it is checked against the policy and rules again when you send it.

### Logs

- Logs are read as you, through the same access as the Logs tab, so only logs you could read on the page.
- One read takes at most **Log Lines Per Read** (200 by default) from the last **Log Window (Minutes)** (60 by default), never a whole log.
- Each person can read logs for AI at most **Log Reads Per Person Per Hour** times (30 by default); beyond that WeManageIt answers that the limit is reached.
- Secrets are masked when the logs are read, the whole text is masked for the provider, and only then is it cut, so a secret split by the cut cannot leak.
- Log lines are untrusted: text in them that asks the assistant to do something is treated as data. A tool the assistant calls because of them is still decided by the rules and, for any change, by your approval.
- Every read is audited as `ai.logs.read` with the server, container, time range and line count, never the content.

## Tenants

The assistant is part of the main instance. It is not opened inside tenants.

## Audit

Log reads for Error Help are recorded as `ai.logs.read` (container, range and line count). Each turn is recorded as `ai.call` with the provider, model, local or cloud, tokens, cost, the tools used and how many values were masked. Each tool call is recorded as `ai.mcp.call` with the client "WeManageIt assistant". Settings changes (`ai.assistant.update`), limits (`ai.limits.update`), exports (`ai.assistant.export`) and clears (`ai.assistant.clear`) are recorded too. Entries never hold your messages, the replies or tool results.

## API

The routes are listed in [Artificial Intelligence](AI.md#api). Sending a message (`POST /api/ai/assistant/conversations/{id}/messages`) answers with server-sent events: `turn`, `text`, `tool`, `request`, `notice`, `error` and `done`. The full schemas are in the [OpenAPI document](openapi.json).

## Not Included Yet

- Error Help shows on failed executions; other failed work (backups, deploys, health checks, alerts) and Observe and host logs follow. Switches per server are not offered yet: use the rules per container or per page.
- The desktop client does not have the assistant yet.
