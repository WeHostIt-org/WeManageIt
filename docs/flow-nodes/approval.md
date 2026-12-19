# Wait for Approval

Wait for Approval pauses the run until someone approves, for up to 30 days, then passes its items on with the response. Use it before a change that needs a person's sign-off, such as granting access or deploying to production. Approvals are described in full in [Approvals](../APPROVALS.md).

The node is in the Builder's WeManageIt group; its type is still `core.approval`, so Flows saved with the older Approval node are unchanged. The [infrastructure nodes](../FLOWS-WMI-NODES.md#approvals-on-every-run) ask for their own Approval on every run, so they need no Wait for Approval in front of them.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Title (`title`) | What the approver sees as the request's title. | `Approve <node name>` |
| Description (`description`) | Markdown shown with the request, up to 10,000 characters. | none |
| Form (`form`) | Fields the approver fills in, as a schema in the same form as an Action's inputs. | none |
| Wait (seconds) (`timeout`) | How long to wait for a response, at most 30 days. | `604800` (7 days) |
| Groups who may respond (`groups`) | The groups whose members may respond, as a list or names separated by commas. | none |
| Only signed-in members (`requireAuth`) | Only signed-in members may respond; the link alone is not enough. | off |
| Not whoever started the run (`disallowSelf`) | The person who started the run may not respond. | off |
| Require Recent Sign-In (`requireRecentSignIn`) | The approver must have signed in within the last five minutes, or confirm it's them, before approving. On, only signed-in members may respond, so the resume link cannot answer it. | off |

Each parameter can use expressions, evaluated for the first input item, such as a title of `Grant {{ $json.system }} to {{ $json.name }}`.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: the input items, each with an `approval` field:

```json
{"approval": {"approved": true, "payload": {"note": "OK for a week"}, "approver": "dana", "message": ""}}
```

`payload` holds the fields of **Form**, `approver` who approved, and `message` what they wrote.

While it waits, the run's execution ends and holds nothing. Once the request is answered, the run resumes on a new execution; nodes that finished keep their outputs and do not run again. The run view shows the request while it waits.

In converted OpenFlow Flows, `resume` reads the response's `payload`.

## Example

A [Form](form.md) for access requests, then Wait for Approval with:

- Title: `{{ $json.name }} wants {{ $json.system }}`
- Form: `{"type": "object", "properties": {"days": {"type": "integer", "default": 7}}}`
- Groups who may respond: `security`
- Not whoever started the run: on

After it, the next node reads `{{ $json.approval.payload.days }}` and `{{ $json.approval.approver }}`.

## Limits and Errors

- At most 30 days of waiting.
- A rejection fails the node with *Rejected by <name>*, and the message when there is one. No response in time fails it with *No one responded before the approval expired*; a cancelled request with *The approval was cancelled*. These fail the run unless the node's `onError` setting says otherwise.
- **Form** must be a valid schema, and **Description** at most 10,000 characters.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
