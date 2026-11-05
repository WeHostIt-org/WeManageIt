# Form

Form serves a web form at `/form/<path>` on Core's address and starts a run for each submission, with the submitted fields as the item. Use it for requests people fill in by hand, such as access requests or change requests.

The node owns an [HTTP Route](../HTTP-ROUTES.md#routes-owned-by-flows) on the `/form` surface: saving the Flow creates or updates it, and deleting the Flow, or the node, removes it.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Path (`path`) | Required. The form's address below `/form`, such as `/access-request`. Letters, digits, `.`, `_`, `~` and `-`; no `:parameters`. | none |
| Title (`title`) | Required. The form's heading, up to 200 characters. | none |
| Description (`description`) | Markdown shown above the fields, up to 10,000 characters. | none |
| Fields (`form`) | Required. The fields, as a schema in the same form as an Action's inputs. | none |
| Button label (`buttonLabel`) | The submit button's text, up to 40 characters. | `Submit` |
| Who may submit (`auth`) | `none`: anyone with the link. `user`: signed-in users only. | `none` |
| After submit (`afterSubmit`) | `message`: show a message. `redirect`: go to an address. `respondNode`: show what a [Respond to Webhook](respond-to-webhook.md) node sends. | `message` |
| Message (`message`) | With `message`: the text shown after submitting, up to 1,000 characters. | `Thank you; your response was sent.` |
| Redirect to (`redirect`) | With `redirect`: an `https` address. | none |

## Input and Output

- **Inputs:** none.
- **Outputs:** `main`, with one item: the submitted fields, checked against **Fields**, and `submittedAt`, the time of the submission in UTC (ISO 8601).

Only the form's own fields are kept; anything else in the submission is dropped. Defaults are filled in, and a submission without a required field, or with a value of the wrong type, is refused with 400 and starts no run.

### Addresses

| Address | Does |
|---|---|
| `/form/<path>` | The form's page, served by the web app. |
| `GET /hooks/forms/<path>` | The form's definition for the page: `title`, `description`, `form`, `buttonLabel`, and `signIn` (true for signed-in users only). |
| `POST /form/<path>` | Submits the form: the fields as a JSON object. |

### After Submitting

- **message:** 200 with `{"message": "...", "flowRunId": "...", "jobId": "..."}`; the page shows the message.
- **redirect:** 200 with `{"redirect": "https://...", ...}`; the page goes to the address.
- **respondNode:** the submission waits up to 60 seconds for a Respond to Webhook node, or for the run's result. The page shows the `message` of a JSON response, or goes to its `redirect` when that is an `https` address; otherwise it shows the default message. A run still going after 60 seconds is answered with 202.

Runs started by the form run as the administrator who last saved the Flow, also when only signed-in users may submit.

## Example

**Fields:**

```json
{
  "type": "object",
  "properties": {
    "name": {"type": "string"},
    "system": {"type": "string", "enum": ["VPN", "Grafana", "Git"]},
    "reason": {"type": "string"}
  },
  "required": ["name", "system"]
}
```

A submission of `{"name": "Ada", "system": "VPN", "reason": "On call", "extra": 1}` gives the item:

```json
{"name": "Ada", "system": "VPN", "reason": "On call", "submittedAt": "2026-11-04T09:15:00Z"}
```

An [Approval](approval.md) node after it can ask the system's owner, with the title `{{ $json.name }} wants {{ $json.system }}`.

## Limits and Errors

- A submission is at most 1 MiB, and is a JSON object.
- The route has the usual rate and concurrency limits; over them, Core answers 429.
- Saving fails when another form already uses the path.
- A disabled node's form is not available (404).
- Test events are for Webhook nodes only; to try a form, open it and submit it.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
