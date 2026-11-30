# HTTP Routes and Webhooks

**Automation → HTTP Routes** gives Actions and Flows their own URLs, and serves static files. Each Action and Flow also has a webhook endpoint, and every execution can be followed as a stream of server-sent events.

## Routes

A route answers a method and path below `/r` on Core's address: `POST /r/orders/:id` matches `/r/orders/42` with `id` = `42`. A method and path belong to one route; fixed segments win over parameters.

- **Runs** an Action or a Flow of the route's workspace, as the route's owner (whoever saved it last), raised for that one Action or Flow when they are not an administrator. If the owner can no longer run it, the route answers 503 and the audit log records `flow.run.blocked` (or `route.run.blocked`); saving the route again makes the saver its owner. Routes for signed-in users run as the caller instead, who needs run access to the Action or Flow (and its preprocessor).
- **Response:**
  - *async*: 202 with `jobId` (and `workflowRunId` or `flowRunId`) right away;
  - *sync*: waits up to the route's timeout (1–300 seconds) and answers with the result as JSON, or 202 when it takes longer; 500 with `error` when the run fails. With **The result sets the response**, a result of `{status, headers, body}` becomes the HTTP response (a string body is sent as text). Only `Content-Type`, `Content-Disposition`, `Content-Language`, `Cache-Control`, `Expires`, `Location`, `ETag`, `Last-Modified`, `Vary`, `Retry-After` and custom `X-` headers are kept, and every response stays sandboxed (below);
  - *stream*: server-sent events, as below.
- **Arguments:**
  - by default the query, the path parameters and an object body are merged, in that order: a JSON object, or a form's fields (`application/x-www-form-urlencoded`, the first value of each). A body that is not an object is passed as `body`;
  - **the whole request, as one argument** passes `{method, path, params, query, headers, body}` (without `Authorization`, cookies and signatures) under a name of your choice;
  - **a preprocessor Action** receives that request as `request` and returns the arguments.

  Arguments are checked against the target's inputs: a bad request gets 400 with what is wrong.
- **Authentication:**
  - *none*;
  - *webhook token*: a token scoped to the route, sent as `Authorization: Bearer` or `?token=`;
  - *HMAC signature*: `X-WMI-Timestamp` (unix seconds, within 5 minutes), `X-WMI-Delivery` (an ID unique to the delivery, 1–128 of `A-Z a-z 0-9 . _ : -`) and `X-WMI-Signature: sha256=` the hex HMAC-SHA256, with the route's secret, of `timestamp.delivery.METHOD.path?query.body`, where `path?query` is the request URI as sent (`/r/orders/7?page=2`). Each delivery is accepted once (409 after). Routes signed before this scheme keep a **legacy body signature** mode, flagged insecure: an HMAC of the body alone, in `X-WMI-Signature` or GitHub's `X-Hub-Signature-256`, which can be replayed and leaves the query and path unsigned;
  - *signed-in user or API key*.
- *No authentication* with a sync or stream response lets anyone run the target and read its result; the editor warns about it.
- Each route has a rate limit (requests a minute, 120 by default) and a concurrency limit (requests at once, 10 by default), per Core replica; 0 is no limit. Over a limit, Core answers 429 with `Retry-After`.
- Bodies are limited to 1 MiB (413 above it), apart from file uploads to Flows' Webhook and Form nodes (below). Each request starts its own run, so requests can overlap.
- Every `/r` and `/hooks` response is sandboxed: `Content-Security-Policy: sandbox allow-scripts allow-forms allow-popups; …; form-action 'none'` (no `allow-same-origin`), `X-Content-Type-Options: nosniff` and `X-Frame-Options: SAMEORIGIN`. Pages run in an opaque origin, so they cannot read Core's cookies, call `/api` as the visitor, or register service workers.

The page shows a `curl` example for each route.

### Static Files

A static route serves uploaded files below its path (`GET /r/docs/…`): up to 500 files and 10 MiB, uploaded as files or a whole folder. A folder serves its `index.html`. Files are served with `Content-Security-Policy: sandbox` (forms may post only to Core: `form-action 'self'`), so pages cannot act as the person signed in to WeManageIt.

## Routes Owned by Flows

A graph Flow's [Webhook](flow-nodes/webhook.md), [Form](flow-nodes/form.md) and [Chat](flow-nodes/chat-trigger.md) nodes each own a route. The Flow manages them:

- **Synced on save:** saving the Flow creates a route for each new node, updates the routes of changed nodes (keeping their IDs, tokens and secrets), and removes the routes of nodes that are gone. A disabled node's route is turned off. A path that another route already answers is a save problem that names the node.
- **Read-only on the Routes page:** **HTTP Routes** lists them as *Flow: node*, marked as managed by the Flow, without **Edit** or **Delete**; the API refuses changes with 409. Change them in the node. A signed route's secret is still created and rotated on the Routes page, and webhook tokens with `route:<id>` still apply.
- **Surfaces:** a Webhook node's route is below `/r`, like any route. A Form node's route is below `/form`: the page is `/form/<path>`, its definition is `GET /hooks/forms/<path>`, and submissions are `POST /form/<path>`. A Chat node's route is below `/chat`: the page is `/chat/<path>`, its description is `GET /hooks/chat/<path>`, and messages are `POST /chat/<path>/messages`, answered as a stream of the reply. A public chat's token is kept on its route and survives saves.
- **Test events:** while the Builder listens on a Webhook node (`POST /api/flows/{id}/nodes/{node}/listen`, for two minutes, with write access to the Flow), the first request to `/r/test/<path>` is kept as the node's test item and starts no run.
- **File uploads:** a request sent as `multipart/form-data` may be up to 32 MiB, with up to 20 files; over either, Core answers 413 and starts no run. The files go to the Flow's [binary data store](FLOWS.md#binary-data) and become the run's first item's files, named by form field (a Webhook keeps every file, a second in the same field as `<field>_2`; a Form keeps the first file of each file field). The form's other fields are the body, as an object of their first values. Routes to Actions and other Flows get a `multipart/form-data` body as text, as before. Other requests, and test events, are limited to 1 MiB.
- **Removed with the Flow:** deleting the Flow removes its routes. A Flow restored from the trash serves them again once it is saved, as new routes with new IDs, so tokens scoped to the old routes and their secrets no longer apply.
- **Resume URLs:** a run with a [Wait](flow-nodes/wait.md) node waiting for a call is resumed by `GET` or `POST /hooks/flow-runs/{job}/resume?token=<resume token>`, its `$execution.resumeUrl`. It needs no route: the token belongs to the run. The call sends at most 1 MiB; a wrong token gets 404, and a run that is not waiting 409.

Requests run the Flow from the node, as whoever last saved the Flow, who needs run access to it ([Who a Run Acts As](FLOWS.md#who-a-run-acts-as)); when that person has lost it, the route answers 503 until the Flow is saved again. A signed-in chat runs as the person chatting. A route answers at once, with the run's result, or with what a [Respond to Webhook](flow-nodes/respond-to-webhook.md) node sends while the run carries on.

## Webhook Endpoints of Actions and Flows

- `POST /hooks/actions/{id}` and `POST /hooks/flows/{id}` start a run with the JSON body as arguments and answer 202 with the run.
- `…/wait` waits up to 300 seconds and answers with the result.
- They need a webhook token with the item's scope (`action:<id>`, `flow:<id>`) or `*`, and run as the token's creator (the account, by ID, not its username), while an administrator. Arguments are checked against the inputs.

## Webhook Tokens

Tokens belong to a workspace and list their scopes: `route:<id>`, `action:<id>`, `flow:<id>`, or `*` for every route and endpoint of the workspace. They can expire. The token is shown once; the list shows when each was last used. Revoking takes effect at once.

## Streaming

`GET /api/jobs/{id}/events` (any execution), `GET /api/flow-runs/{job}/events` (a Flow run) and stream routes send server-sent events until the run ends:

| Event | Data |
|---|---|
| `output` | `{"text"}`: new output |
| `event` | a structured event: any output line `WMI_EVENT {json}`, for example `{"type": "token", "text": "Hel"}` or `{"type": "tool", "name": "search"}` from an AI agent script |
| `step` | a Flow step's record, whenever its state changes |
| `result` | `{"state", "result", "error"}`, last |

Streams close after 30 minutes; the run continues.

## API

| Route | Does |
|---|---|
| `GET/POST /api/http-routes`, `GET/PUT/DELETE /api/http-routes/{id}` | Routes, versioned; `workspace` filters. |
| `POST /api/http-routes/{id}/secret` | A new signing secret, returned once. |
| `GET/PUT /api/http-routes/{id}/files` | A static route's files (`{files: [{path, contentType, content}]}`, base64). |
| `GET/POST /api/webhook-tokens`, `DELETE /api/webhook-tokens/{id}` | Tokens; the value is returned once. |
| `GET /api/jobs/{id}/events`, `GET /api/flow-runs/{job}/events` | Event streams. |

Saves, secrets, uploads and tokens are audited.

### Who Can Add Routes

- **Everyone in a workspace** sees its routes (`GET /api/http-routes`, `GET /api/http-routes/{id}` and its files). **HTTP Routes** shows in the sidebar for them, read-only below Developer.
- **Workspace Developers and admins** create, change, delete and create secrets for routes of their workspace that run the Flows and Actions they can edit, with preprocessors they can run. The route then runs as them.
- **Administrators only:** static-file routes and their files, and webhook tokens.

 A Flow run's event stream follows the Flow's [permissions](FLOWS.md#permissions): read access to the Flow can follow its runs.

## Not Included

- Custom domains, CORS, and a separate origin for `/r`.
- Static files from S3 or a Git repository.
- Routes for Procedures.

## Desktop app

The desktop app shows HTTP Routes as the web does: New Route, Edit, New Token and creating or rotating a signing secret are native, the secret or token shown once. Deleting a route, revoking a token and uploading a static route's files open the browser.
