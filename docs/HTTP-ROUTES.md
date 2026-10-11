# HTTP routes and webhooks

**HTTP routes** (Automation) gives Actions and Flows their own URLs, and serves static files. Each Action and Flow also has a webhook endpoint, and every execution can be followed as a stream of server-sent events.

## Routes

A route answers a method and path below `/r` on Core's address: `POST /r/orders/:id` matches `/r/orders/42` with `id` = `42`. A method and path belong to one route; fixed segments win over parameters.

- **Runs** an Action or a Flow of the route's workspace, as the route's owner (the administrator who saved it last).
- **Response:**
  - *async*: 202 with `jobId` (and `workflowRunId` or `flowRunId`) right away;
  - *sync*: waits up to the route's timeout (1–300 seconds) and answers with the result as JSON, or 202 when it takes longer; 500 with `error` when the run fails. With **The result sets the response**, a result of `{status, headers, body}` becomes the HTTP response (a string body is sent as text);
  - *stream*: server-sent events, as below.
- **Arguments:**
  - by default the query, the path parameters and a JSON object body are merged, in that order; a body that is not an object is passed as `body`;
  - **the whole request, as one argument** passes `{method, path, params, query, headers, body}` (without `Authorization`, cookies and signatures) under a name of your choice;
  - **a preprocessor Action** receives that request as `request` and returns the arguments.

  Arguments are checked against the target's inputs: a bad request gets 400 with what is wrong.
- **Authentication:**
  - *none*;
  - *webhook token*: a token scoped to the route, sent as `Authorization: Bearer` or `?token=`;
  - *HMAC signature*: the hex HMAC-SHA256 of the body with the route's secret, in `X-WMI-Signature` or GitHub's `X-Hub-Signature-256` (with or without `sha256=`);
  - *signed-in user or API key*.
- Bodies are limited to 1 MiB. Each request starts its own run, so requests can overlap.

The page shows a `curl` example for each route.

### Static files

A static route serves uploaded files below its path (`GET /r/docs/…`): up to 500 files and 10 MiB, uploaded as files or a whole folder. A folder serves its `index.html`. Files are served with `Content-Security-Policy: sandbox`, so pages cannot act as the person signed in to WeManageIt.

## Webhook endpoints of Actions and Flows

- `POST /hooks/actions/{id}` and `POST /hooks/flows/{id}` start a run with the JSON body as arguments and answer 202 with the run.
- `…/wait` waits up to 300 seconds and answers with the result.
- They need a webhook token with the item's scope (`action:<id>`, `flow:<id>`) or `*`, and run as the token's creator, while an administrator. Arguments are checked against the inputs.

## Webhook tokens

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

Routes and tokens are administrator-only; saves, secrets, uploads and tokens are audited.

## Not included

- Custom domains, CORS and rate limits per route.
- Static files from S3 or a Git repository.
- Routes for Procedures.
