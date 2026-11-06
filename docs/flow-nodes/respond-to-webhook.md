# Respond to Webhook

Respond to Webhook answers the request that started the run, from a [Webhook](webhook.md) or [Form](form.md) node, while the run carries on. Use it to answer quickly with a chosen status, headers and body, and do the slower work afterwards.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Respond with (`respondWith`) | `firstItem`: the first input item's JSON. `allItems`: a JSON list of every input item's JSON. `text`: the **Text**. `redirect`: a redirect to **Redirect to**. `noData`: no body. `binary`: the first input item's file. | `firstItem` |
| Text (`text`) | With `text`: the body. | none |
| Redirect to (`redirect`) | With `redirect`: the address for `Location`. | none |
| Binary property (`binaryProperty`) | With `binary`: the first item's file to send, by its name under `binary`. | `data` |
| Send as (`disposition`) | With `binary`: `attachment`, a download, or `inline`, shown in the browser. | `attachment` |
| Status code (`status`) | The status code, 100 to 599. | `200` |
| Headers (`headers`) | Response headers, as name and value rows. | none |

Each parameter can use expressions, evaluated for the first input item, except **Binary property** and **Send as**, which are used as written.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: its input items, unchanged.

The response:

- **firstItem:** the first item's JSON, or `{}` when there are no items.
- **text:** the text, as `text/plain; charset=utf-8` unless a `Content-Type` header is given.
- **redirect:** a `Location` header, with status 302 unless **Status code** is a 3xx code.
- **noData:** no body, with status 204 when **Status code** is 200.
- **binary:** the file's bytes, with the file's type as `Content-Type` and `Content-Disposition` set by **Send as** with the file's name, unless **Headers** sets them. `X-Content-Type-Options: nosniff` is always added.

Without a `Content-Type` header, the response is sent as `application/json`.

Only these headers are kept: `Content-Type`, `Content-Disposition`, `Content-Language`, `Cache-Control`, `Expires`, `Location`, `ETag`, `Last-Modified`, `Vary`, `Retry-After`, and custom `X-` headers other than `X-WMI-` and `X-Accel-` ones. The response is sandboxed like every `/r` response.

### When the Response Is Sent

The caller receives the response only when the request is waiting for one:

- a Webhook node with **Respond** set to `whenFinished` or `respondNode`;
- a Form node with **After submit** set to `respondNode`.

The response goes out as soon as the node runs, and the run carries on. If the wait ends first, the caller gets 202 with the run's ID instead.

A run responds once. A second Respond to Webhook node in the same run does not send anything, and its record says so. In a run not started by a Webhook or Form node, such as a manual run or a Flow run by [Run Flow](run-flow.md), the node has no one to respond to: its items pass through and its record says so.

## Examples

Answer a webhook at once with 201 and a header, then carry on:

| Parameter | Value |
|---|---|
| Respond with | `firstItem` |
| Status code | `201` |
| Headers | `X-Order-Id` = `{{ $json.body.id }}` |

For a Form, send a message for the form page to show. Put an [Edit Fields](edit-fields.md) node before it that sets the field `message` to `Request {{ $json.ticket }} is open; we will email you.` and keeps no other fields, and set **Respond with** to `firstItem`. The response is:

```json
{"message": "Request 1042 is open; we will email you."}
```

The page shows `message`, or goes to `redirect` when the item has an `https` address there.

Send a report as a download: a [Read File](read-file.md) node reads `reports/{{ $json.params.month }}.pdf`, then Respond to Webhook with **Respond with** `binary` answers with the PDF, as `Content-Disposition: attachment; filename=2026-11.pdf`.

## Limits and Errors

- The body is at most 10 MiB; a larger one fails the node.
- A status outside 100 to 599 does not save.
- With `binary`, the file is read into memory and is at most 10 MiB; a larger one fails the node, *a response sends at most 10 MiB*. With no input items, or an item without the file, the node fails too: *there is no item whose file to send*, or *item 0 has no file "data"; its files are report*.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
