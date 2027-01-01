# Work Issue

Work Issue creates, changes and finds [Work](../WORK.md) issues as the person the run acts as. Their rights in each project decide what it may do, exactly as if they had done it by hand: each change has its history, notifications and audit entry. Use it to open an issue when a check fails, move an issue along when a deploy finishes, or tidy issues on a schedule.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Operation (`operation`) | `create`, `update`, `transition`, `comment`, `link`, `assign`, `get`, `search` or `bulk`. | `create` |
| Issue (`issue`) | The issue's key, such as `OPS-12`, or ID. Not for `create`, `search` or `bulk`. | none |
| Project (`project`) | With `create` (required): the project key. | none |
| Issue type (`type`) | With `create`: the type's name or ID. | `Task` |
| Parent (`parent`) | With `create`: the parent issue's key or ID, for a sub-task. | none |
| Summary (`summary`) | With `create` (required) and `update`. | none |
| Description (`description`) | Markdown, with `create` and `update`. | none |
| Priority (`priority`) | `highest` to `lowest`, with `create`, `update` and `bulk`. | none |
| Assignee (`assignee`) | A person's ID, with `create`, `update`, `assign` and `bulk`; empty with `assign` unassigns. | none |
| Labels (`labels`) | With `create` and `update` (replacing them), and `bulk` (adding them). | none |
| Due (`due`) | With `create` and `update`: a day such as `2027-01-31`, or days from today such as `+14`. | none |
| Transition (`transition`) | With `transition` (required): its name or ID, or the name of the status it leads to. | none |
| Comment (`comment`) | With `comment` (required) and `transition`. Comments are internal. | none |
| Linked issue (`target`) | With `link` (required): the other issue's key or ID. | none |
| Link type (`linkType`) | With `link`: the type's name or ID. | `Relates` |
| WQL (`wql`) | With `search` and `bulk` (required): a [WQL](../WORK.md#wql) query. | none |
| Limit (`limit`) | With `search`: the most issues, up to 200. | `50` |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: the issue as the API returns it, one item per issue with `search`, or `{changed, failed}` with `bulk`.

The node runs once per input item. `update` and `assign` change only what is set, at the issue's current revision.

## Limits and Errors

- What the person may not do, or an issue they may not browse, fails the node with the API's error; a hidden issue reads as not found.
- `bulk` changes at most 200 issues at once and lists the ones the person may not edit.
- Searches, exports and bulk changes count toward the person's own limits a minute.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Work](../WORK.md)