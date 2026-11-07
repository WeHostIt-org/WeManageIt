# Wait

Wait pauses its branch for a time, until a date and time, or until its resume URL is called, for up to 30 days. Then it passes its items on. Use it to space out requests, to send something at a set time, or to wait for another system to call back.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Resume (`resume`) | `interval`: after a time. `until`: at a date and time. `webhook`: when the run's resume URL is called. | `interval` |
| Wait (`amount`) | With `interval`: how long, in **Unit**. | `1` |
| Unit (`unit`) | With `interval`: `seconds`, `minutes`, `hours` or `days`. | `seconds` |
| Until (`until`) | With `until`: an ISO 8601 date and time, such as `{{ $json.sendAt }}`, or Unix milliseconds. Without an offset, it is in the Flow's time zone. | none |
| Time out after (seconds) (`timeout`) | With `webhook`: carry on without a call after this long, at most 30 days. Empty or 0 is 30 days. | 30 days |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: the input items. With `webhook`, each item gets a `resume` field (below).

### How a Run Waits

- A wait of up to 60 seconds holds the run's execution.
- A longer wait suspends the run: its execution ends, holding no slot, and the run resumes on a new execution when the wait is over. Nodes that finished keep their outputs and do not run again.
- An `until` date in the past passes at once.

### Resume URL

With `webhook`, the node waits for a call to the run's resume URL, which expressions read as `{{ $execution.resumeUrl }}`:

```
https://wmi.example.com/hooks/flow-runs/<run id>/resume?token=<resume token>
```

Send the URL to the system that should call back, for example in an [HTTP Request](http-request.md) node before the Wait. A `GET` or `POST` to it resumes the run and answers `{"resumed": true}`. The call's details become each item's `resume` field:

```json
{"resume": {"method": "POST", "query": {"ok": "1"}, "headers": {"content-type": "application/json"}, "body": {"status": "done"}}}
```

- The body is JSON when the content type says so, an object for a form body, and text otherwise.
- `Authorization`, `Cookie`, `Proxy-Authorization`, `X-API-Key` and `X-Auth-Token` headers are masked; `token` is left out of the query.
- When the wait times out, `resume` is `null`.

The URL belongs to the run, not to one node: one call resumes every webhook wait of the run that is waiting at that moment. A call when nothing waits gets 409; a wrong token gets 404.

## Examples

- **Space out requests:** HTTP Request → Wait (`interval`, 2 `seconds`) inside a [Loop Over Items](loop-over-items.md).
- **Send at a time:** Wait (`until`, `{{ $json.sendAt }}`) with `sendAt` = `2026-11-05T09:00:00`, in a Flow whose time zone is `Europe/London`.
- **Call back:** HTTP Request posting `{{ { callback: $execution.resumeUrl, job: $json.id } }}` to a build system, then Wait (`webhook`, time out after `3600`), then an [If](if.md) on `{{ $json.resume.body.status }}`.

## Limits and Errors

- At most 30 days, for every mode. An `interval` from an expression is held to 0 to 30 days; an `until` more than 30 days away fails the node.
- A text **Until** that does not read as a date fails the node.
- A resume call sends at most 1 MiB.
- The resume URL needs Approvals to be available; without it, `$execution.resumeUrl` is empty.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
