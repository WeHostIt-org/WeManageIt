# AI Assistant

The assistant is a chat built into WeManageIt. Ask it about what you see: why an alert fired, which containers restarted today, what a Flow does. It reads with your rights, through the same tools and permission rules as AI clients ([MCP](MCP.md)), and anything it would change waits for your approval.

You need the Use AI right. Open it from **Artificial Intelligence, Assistant**, or from the floating button once an administrator turns the button on.

## Chatting

Write a message and press **Send** (Enter sends, Shift+Enter adds a line). The reply appears as it is written. **Stop** ends it at once; the reply also keeps going if you close the panel or move to another page, and ends if you leave WeManageIt.

Each reply shows the model, whether it ran locally or in the cloud, and how many values were masked before sending. A reply that was stopped, or failed, says so.

The same conversation shows in the floating panel and on the Assistant page. **New Conversation** starts another; your conversations are listed on the Assistant page, newest first.

### Providers

The provider list shows only the providers you may use now. A local provider is chosen first. A cloud provider is offered only when the AI policy enables it for you; **Why Some Providers Are Not Offered** names the policy for each one that is not. See [Local And Cloud](AI.md#local-and-cloud).

### Sharing The Page

With **Share This Page** on, the assistant is told which page you are on and, where the page has one, the item it shows. It is shared as data: text on a page cannot give the assistant instructions. Turn it off for one message, or set your default in **My Settings**.

## What The Assistant May Do

What the assistant may read and do follows the [AI permission rules](AI.md#permissions), decided for you on each call:

- It is only available on pages where a rule allows **Available**. The floating panel shows a line such as "Can read, cannot change here".
- It reads only what the rules allow and you can read yourself. Secrets are never readable.
- **Propose Changes** lets it draft a change, such as a plan. The draft is a request that waits for your approval.
- **Act With Approval** lets it ask to run an operation, as you. It needs the act tier turned on in the AI policy, the Act with AI right and a rule that allows acting on the page. Every operation is one request with its own Approval, which shows what runs, on what and as whom.

The assistant cannot answer an Approval, change its rights or turn any safety setting on or off. Requests appear in the conversation with their state; **Open Approvals** takes you to [Approvals](APPROVALS.md) to approve or reject them. A reply that is stopped or fails cancels the requests it opened that still wait, so nothing it asked for runs unseen. Clearing a conversation does the same.

### Untrusted Data

Everything the assistant reads from WeManageIt and the systems it manages (alerts, logs, names, the page you share) is data. It is fenced off from the assistant's instructions, and nothing in it can add a tool, change the tier or approve anything: the rules and the tools are decided by WeManageIt for each call, not by the model.

### Links And Images In Replies

Replies are shown as plain text with simple formatting; they cannot add HTML to the page. Links to WeManageIt pages work as links. Links to other sites are shown with their full address, and open only when you choose them. Images are never loaded: the reply shows their description and address instead, so an image cannot carry data to another site.

## Redaction

Before text leaves for a cloud provider, the [redaction rules](AI.md#redaction) mask secrets, tokens, IP addresses, host names, email addresses and the administrator's patterns. Host names, addresses, emails and pattern matches become placeholders such as `host-1.example.invalid` or `ip-2`, the same for the same value through the whole conversation. The assistant's reply, and the arguments of the tools it calls, are turned back into the real values inside WeManageIt. Secrets and tokens become `[secret-1]` or `[token-1]` and are never sent or turned back.

Redaction runs on the whole text before anything is cut to size, so a value is never half masked, and a placeholder split across the pieces of a streamed reply is still turned back.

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
| Redact For Local Providers Too | Off | Apply the redaction rules to local providers |

A reason is recorded with each change. If someone else saved the settings since you opened them, saving is refused; reload and try again.

### Limits

Beside people's own limits ([Usage](AI.md#usage)), administrators set monthly limits on the assistant's use for a group's members together, or for the whole instance: a cap in US dollars and a token budget. A call that would pass one is refused with the limit named. Flows are not counted here; they have their own limits.

### Test Redaction

Paste sample text, choose a provider, and see what it would receive. Nothing is sent.

## Tenants

The assistant is part of the main instance. It is not opened inside tenants.

## Audit

Each turn is recorded as `ai.call` with the provider, model, local or cloud, tokens, cost, the tools used and how many values were masked. Each tool call is recorded as `ai.mcp.call` with the client "WeManageIt assistant". Settings changes (`ai.assistant.update`), limits (`ai.limits.update`), exports (`ai.assistant.export`) and clears (`ai.assistant.clear`) are recorded too. Entries never hold your messages, the replies or tool results.

## API

The routes are listed in [Artificial Intelligence](AI.md#api). Sending a message (`POST /api/ai/assistant/conversations/{id}/messages`) answers with server-sent events: `turn`, `text`, `tool`, `request`, `notice`, `error` and `done`. The full schemas are in the [OpenAPI document](openapi.json).

## Not Included Yet

- Error help and container log explanations from the assistant come in a later phase.
- The desktop client does not have the assistant yet.
