# Chat

Chat starts a run for each message of a chat: on its own page at `/chat/<path>` on Core's address, or in a widget on another site. The item is the message and the session it belongs to, ready for an [AI Agent](ai-agent.md), whose reply streams back as it is written.

The node owns an [HTTP Route](../HTTP-ROUTES.md#routes-owned-by-flows) on the `/chat` surface: saving the Flow creates or updates it, and deleting the Flow, or the node, removes it.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Path (`path`) | Required. The chat's address below `/chat`, such as `/ops-assistant`. Letters, digits, `.`, `_`, `~` and `-`. `/widget.js` and paths ending in `/messages` are taken. | none |
| Title (`title`) | The chat's heading, up to 100 characters. | `Ask WeManageIt` |
| Welcome message (`welcome`) | Markdown shown first, up to 2,000 characters. | `Hello. What can I help you with?` |
| Placeholder (`placeholder`) | The message box's hint, up to 100 characters. | `Type a message` |
| Who may chat (`auth`) | `user`: signed-in users, who chat as themselves and need run access to the Flow. `none`: anyone with the link and the chat's public token, who chat as the Flow's owner. | `user` |
| Allowed origins (`allowedOrigins`) | With `none`: the sites that may embed the widget, such as `https://status.example.com`, separated by commas; at most 20. Empty allows only Core's own chat page. | none |

## Input and Output

- **Inputs:** none.
- **Outputs:** `main`, with one item: `chatInput` (the message, up to 32 KiB) and `sessionId`. In a signed-in chat, `sessionId` is prefixed with the user's ID, so each person's conversations are their own, and the item has `user` (`id`, `username`).

## Who a Run Acts As

- **Signed-in chats** run as the person chatting, who needs run access to the Flow. Their tools can do only what that person can.
- **Public chats** run as whoever last saved the Flow, as Webhook and Form runs do.

## Public Token

Once the Flow is saved, the node's **Chat** section in Node Details shows the chat's address with **Copy Address**, and, for a public chat, the token and an embed snippet with **Copy Snippet**.

A public chat needs a token before anyone can use it. **Make Token** in Node Details shows a `pub_…` token once; Core keeps only its digest. **Rotate Token** makes a new one, and the old one stops working at once. Only people who can edit the Flow make or rotate tokens. Rotating is audited as `flow.chat.token.rotate`.

The hosted page takes the token in its link, `/chat/<path>?token=pub_…`, and moves it out of the address bar. The widget takes it as `data-token`.

## The Widget

```html
<script src="https://wmi.example.com/chat/widget.js" data-chat="/ops-assistant" data-token="pub_…" defer></script>
```

The script adds a chat button and panel to the page, inside a shadow root, so the site's styles and the widget's never meet. It follows the visitor's light or dark mode and keeps its session ID in the browser's local storage. Optional attributes: `data-title` (a heading instead of the chat's title), `data-position="left"` and `data-open` (start open). Add the site to **Allowed origins**; requests from other sites are refused.

## Addresses

| Address | Does |
|---|---|
| `/chat/<path>` | The chat's page, served by the web app. |
| `GET /hooks/chat/<path>` | The chat for its page or widget: `title`, `welcome`, `placeholder`, `public` and `signIn`. |
| `POST /chat/<path>/messages` | Sends `{"message": "...", "sessionId": "..."}` and streams the reply as server-sent events. |
| `GET /chat/widget.js` | The widget's script. |

A public chat's requests send the token as the `X-Chat-Token` header (or `?token=`); without it they are answered 404.

### Events

| Event | Data |
|---|---|
| `token` | `{"text"}`: more of the reply. |
| `tool` | `{"tool", "state"}`: a tool call `start`ing, `done` or failed (`error`). Never its input or output. |
| `approval` | `{"tool"}`: a tool call waits for approval. Signed-in chats also get `approvalId`. |
| `done` | `{"output"}`: the whole reply, last. |
| `error` | `{"error"}`: last. Public chats get a short message, never the run's error. |

The reply is what a [Respond to Webhook](respond-to-webhook.md) node sends, if one does, else the run's result: an agent's `output`, or the first item's `text`, `message` or `reply` field. A chat stream carries only these events, never the run's output or step records.

## Test Chat

In the Builder, **Test Chat** opens a chat with the saved Flow beside the canvas ([Test Events and Test Chat](../FLOWS.md#test-events-and-test-chat)). Messages go to `POST /api/flows/{id}/nodes/{node}/test-chat` as you, whatever the node's **Who can chat** says, and need run access to the Flow. The stream is the one above, with a first `run` event, `{"jobId"}`, naming the test run each message starts. Test messages count toward their own limits, per Flow and person.

## Limits

- 32 KiB per message.
- Per route, 120 messages a minute and 10 at once; per address, 30 a minute and 3 at once; per session, 12 a minute and one at a time. Over a limit is answered 429 with `Retry-After`.
- A stream ends after 300 seconds with an `error` event; the run carries on.

[Flow Nodes](README.md)
