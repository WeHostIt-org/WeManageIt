# Webhook

Webhook starts a run for each request to its URL below `/r` on Core's address. The request becomes the run's first item. Use it to let another system start a Flow, and to answer that system with a [Respond to Webhook](respond-to-webhook.md) node or the Flow's result.

The node owns an [HTTP Route](../HTTP-ROUTES.md#routes-owned-by-flows): saving the Flow creates or updates the route, and deleting the Flow, or the node, removes it.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Method (`method`) | `GET`, `POST`, `PUT`, `PATCH`, `DELETE`, or `ANY` for every method. | `POST` |
| Path (`path`) | Required. The path below `/r`, such as `/orders/:id`. A `:name` segment matches any value and becomes `params.name`. Letters, digits, `.`, `_`, `~`, `-` and `:parameters`. | none |
| Authentication (`auth`) | `token`: a webhook token for the route. `signature`: an HMAC signature with the route's secret. `user`: a signed-in user or an API key. `none`: anyone. | `token` |
| Respond (`respond`) | `immediately`: answer at once with the run's ID. `whenFinished`: wait for the result. `respondNode`: wait for a Respond to Webhook node. | `immediately` |
| Response code (`responseCode`) | With `immediately`: the status code, 200 to 299. | `202` |
| Wait (seconds) (`timeout`) | With `whenFinished` or `respondNode`: how long the request waits, 1 to 300. | `60` |

Authentication works as for other HTTP Routes ([HTTP Routes](../HTTP-ROUTES.md#routes)):

- **token:** create a webhook token with the scope `route:<id>` (or `*`) on the **HTTP Routes** page, and send it as `Authorization: Bearer <webhook token>` or `?token=<webhook token>`.
- **signature:** choose **Create Secret** on the route's row on the **HTTP Routes** page, then sign each request with the `X-WMI-Timestamp`, `X-WMI-Delivery` and `X-WMI-Signature` headers.
- **user:** the caller signs in or sends an API key. The run still runs as the route's owner (below).

Runs started by the route act as whoever last saved the Flow, who needs run access to it ([Who a Run Acts As](../FLOWS.md#who-a-run-acts-as)).

## Input and Output

- **Inputs:** none.
- **Outputs:** `main`, with one item for the request:

| Field | Is |
|---|---|
| `method` | The request's method. |
| `headers` | The request's headers by lower-case name, without `Authorization`, `Cookie` and `X-WMI-Signature`; `X-Api-Key`, `X-Auth-Token` and `Proxy-Authorization` are masked. |
| `params` | The path's `:parameters`. |
| `query` | The query string, without `token`. A name given more than once is a list. |
| `body` | A JSON body as JSON; a form body (`application/x-www-form-urlencoded` or `multipart/form-data`) as an object of its first values; any other body as text; nothing when empty. |

### Files

Files sent as `multipart/form-data` become the item's files, in the [binary data store](../FLOWS.md#binary-data), named under `binary` by their form field. A second file in the same field is named with `_2`, a third with `_3`, and so on: two files in the field `attachment` are `binary.attachment` and `binary.attachment_2`. Each file keeps its name and type; a file sent as `application/octet-stream`, or without a type, gets one from its name or first bytes. The form's other fields are in `body`.

```sh
curl -X POST "https://wmi.example.com/r/invoices" \
  -H "Authorization: Bearer <webhook token>" \
  -F "customer=acme" -F "invoice=@invoice.pdf"
```

gives an item with `"body": {"customer": "acme"}` and the PDF under `binary.invoice`. An [Extract from File](extract-from-file.md) or [Write File](write-file.md) node with **Binary property** `invoice` takes it from there.

### Responses

- **immediately:** the response code, with `{"flowRunId": "...", "jobId": "..."}`.
- **whenFinished** and **respondNode:** the request waits up to **Wait (seconds)**. If a Respond to Webhook node answers first, its response is sent at once while the run carries on. Otherwise, when the run finishes, the response is its result as JSON, or 500 with `error` when it fails. A run still going at the end of the wait is answered with 202 and its ID.

Both waiting modes accept a Respond to Webhook node's response; `respondNode` says that you mean to send one.

## Test Events

The Builder can listen for one request, so you can build the rest of the Flow on a real item without starting a run. In the node's Settings, **Listen for Test Event** (or **Save and Listen**) does steps 1 and 2, shows the test URL and a cURL line to copy, and pins what arrives on the node ([Test Events and Test Chat](../FLOWS.md#test-events-and-test-chat)). Through the API:

1. Save the Flow, so the node has its route.
2. Start listening: `POST /api/flows/{id}/nodes/{node}/listen`. The node listens for two minutes. `GET` on the same address reads the state: `listening`, `expiresAt`, `testUrl` and the `item` received.
3. Send the request to `/r/test` followed by the node's path, such as `/r/test/orders/42`, with the same method and authentication as the live route.

The first request is kept as the node's item and pinned in the Builder; it starts no run, and is answered with 200. A second request while that item is kept gets 409. Listening needs write access to the Flow, and reading the state read access ([Permissions](../FLOWS.md#permissions)). A test request is at most 1 MiB, and its files are not kept: the pinned item has its fields only.

## Example

A Webhook node with the path `/orders/:id`, the method `POST` and token authentication:

```sh
curl -X POST "https://wmi.example.com/r/orders/42?source=shop" \
  -H "Authorization: Bearer <webhook token>" \
  -H "Content-Type: application/json" \
  -d '{"status": "paid"}'
```

The node's item:

```json
{
  "method": "POST",
  "headers": {"content-type": "application/json", "user-agent": "curl/8.5.0"},
  "params": {"id": "42"},
  "query": {"source": "shop"},
  "body": {"status": "paid"}
}
```

`{{ $json.params.id }}` and `{{ $json.body.status }}` read it in the next node.

## Limits and Errors

- A request body is at most 1 MiB, or 32 MiB as `multipart/form-data`; a larger one gets 413.
- At most 20 files per request; more gets 413, and no run starts.
- Each file counts against the limit for one file ([Binary Data](../FLOWS.md#binary-data)); a larger one gets 400 and starts no run.
- The route has the usual rate limit (120 requests a minute) and concurrency limit (10 at once), per Core replica; over a limit, Core answers 429 with `Retry-After`.
- Saving fails when another route already answers the same method and path below `/r`, or another node of the Flow does. Paths match regardless of case and parameter names, and `ANY` clashes with every method on its path.
- A disabled node's route is turned off.
- When whoever last saved the Flow can no longer run it, requests get 503; saving the Flow again makes the saver its owner.
- Every response is sandboxed, as for all `/r` routes.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
