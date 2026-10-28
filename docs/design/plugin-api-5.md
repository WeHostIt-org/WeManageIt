# Plugin API 5: richer forms and large directories

> **Status:** Built (v1.17.2, merged in !104). User docs: [Richer forms and large directories (API 5)](../PLUGINS.md#richer-forms-and-large-directories-api-5).

Status: implemented. The reference is [PLUGINS.md](../PLUGINS.md#richer-forms-and-large-directories-api-5); this records
the design.

Plugin API 4 ([design](plugin-api-4.md)) lets a plugin integrate a whole business system. Building the NetBird and
authentik plugins on it showed what those integrations still work around: groups typed as comma-separated names, edit
dialogs that open blank, one policy rule per form, secrets shown in form sections because table actions could only show
a message, and directories capped at a thousand rows. API 5 adds what they asked for. It builds on API 4 and changes
nothing for plugins written for API 1 to 4. Core's `API` is 5; Cores implementing API 4 or older leave API 5 catalog
entries out.

Plugins still never run code in the browser: every new input and result is drawn by Core from the manifest or from what
a handler returns.

## What came first: `optionsFrom` everywhere

API 3 documents `optionsFrom`, but only contributed panels gave `FieldInputs` an options loader. On a plugin's own page
the select stayed empty and disabled. That was a bug in API 3 and 4, fixed in its own commit: every section of a page
or a row's detail provides the loader through a context, with the connection and the detail's bound values, and a row
action's dialog adds the row values its `bind` names. It applies to every API version.

## Manifest additions (`"api": 5`)

Where the two plugins proposed different names for the same thing, one was kept:

| Proposed | Kept | Why |
| --- | --- | --- |
| `select` + `multiple`, or a `multiselect` type | `select` + `multiple: true` | One type with its options, `optionsFrom` and `search`. |
| action `values` or `defaults`, form `values` | `values` on both | A map on an action (field to row key), a read handler on a form. |
| field `when` or `showWhen` | `when` | It matches an action's `when`: shown only while the named values match. |
| table `paging: "server"`, or a source returning `next` | both: `paging: "server"`; the source returns `{ rows, total?, next? }` | `next` gives **Load more**, `total` gives pages. |

### Fields

These work in action dialogs, form sections, detail forms and, where noted, table filters and Flow step inputs. The
connection keeps the API 4 types, since its values are saved as text.

| Field | Does |
| --- | --- |
| `select` + `multiple: true` | Several values, drawn as a list of checkboxes; the handler gets `string[]` and `default` takes an array. In filters and Flow step inputs too. |
| `select` + `search: true` | With `optionsFrom`: Core calls the handler with `{ query }` as the person types (debounced), for lists too long to load at once. |
| `optionsArgs` | Fixed input for the `optionsFrom` handler, to narrow it, such as flows of one designation. |
| `when` | `{ "<field id>": "<value>" \| ["<value>", …] }`: shown only while each named field (earlier in the same list) has one of the values. Hidden fields are not sent and not required. |
| type `list` | A repeatable group: `fields` (1–20, no `list` or `file` inside), `min` and `max` (up to 100). The handler gets `object[]`. Not in filters. |
| type `code` | `language`: `python`, `yaml`, `json`, `javascript`, `shell`, `sql` or `text`. A monospace editor with line numbers, no spellcheck or wrapping, and Enter keeping the line's indentation (Tab still moves focus, so it is never a keyboard trap); `json` is checked before submit. The handler gets the text. |
| type `file` | `accept` and `maxBytes` (up to and by default 1 MiB). The handler gets `{ name, type, size, base64 }`. In action dialogs and forms only. |

### Tables, actions and forms

| Field | Does |
| --- | --- |
| table `paging: "server"`, `pageSize` | The source gets `page` (from 1), `pageSize` (10–500, default 50) and, after a **Load more**, `cursor`, and returns `{ rows, total?, next? }`. `next` → **Load more**; `total` → Previous and Next with "Page 2 of 7"; neither → Next while a page is full. |
| table `search: "server"` | The search box sends `query` to the source (debounced), and starts again at page 1, instead of filtering loaded rows. |
| column `format: "link"` | An `https://` address, or `{ href, label }`, opened in a new tab with `rel="noopener noreferrer"`; a `#…` link stays in WeManageIt. Other values show as text. |
| action `values` | `{ "<field id>": "<row key>" }`: a row action's fields start at the row's values. |
| action `then` | `refresh` (the default for writes), `open` (the returned `{ blocks }` in a dialog; closing it refreshes the table), `replace` (as `open`, since a table is not a dialog) or `none`. |
| form `values` | A read handler, called with the form's input (a detail's bound values), returning `{ <field id>: value }` to start from. Read again after each write. |
| form `danger`, `confirm` | Drawn and confirmed as a danger action. |
| page `capabilities` | A read handler returning `{ <flag>: boolean }` for the chosen connection. |
| tab and section `requires` | `"<flag>"` or `"!<flag>"`: shown only when the connection's capabilities match. |
| event `alert.levelFrom`, `alert.map` | The alert level from the event's data: `map` turns a data value into `info`, `warning`, `critical` or `none` (no alert); `level` is the fallback, `warning` without it. |

### Results

Every manifest table action and form section now shows what block actions show:

| Result | Shown |
| --- | --- |
| `{ message }` | A notice, as before. |
| `{ text }` | A dialog with Copy and Download. |
| `{ blocks, title? }` | A dialog of blocks, with `then: "open"` on an action; always for a form. |
| `{ secret: { label, value } }` | A dialog shown once, with Copy. |
| `{ file }` | A download, as in API 4. |

A typed **New …** flow is a toolbar action whose dialog picks the type and whose read handler returns that type's form
as blocks, with `then: "open"`: submitting the form closes the dialog and refreshes the table.

### Runtime additions that need no manifest field

- A tab-level refresh: a form, a view's action or a write action on a tab refreshes the tab's other sections, as API 4
  did inside a detail.
- Deep links: `#plugin/<id>/<tab>?detail=<key>` opens the row whose `key` matches in the tab's first table with a
  `detail`. A `link` block or a link column can point there.

## Decisions

- **One `select`.** A multi-select is a select that takes several values, so options, `optionsFrom`, `search` and `when`
  behave the same. It is drawn as checkboxes in a scrolling box, not a native `<select multiple>`, which needs Ctrl to
  pick a second value and hides how many are chosen.
- **`when` refers backwards.** A field's `when` names fields earlier in the same list (or the same list item), so the
  dependency is visible in the manifest and cannot loop. Booleans compare as `"true"` and `"false"`; a multi-select
  matches when any chosen value does.
- **Hidden means absent.** A field hidden by `when` is neither sent nor required, so a handler can tell "not asked" from
  "left blank".
- **No nested lists.** A list item is one level of fields. Deeper structures stay in `code` fields with `json`.
- **Files go through the call.** A file field is read in the browser and sent as base64 in the handler's input, inside
  the call's 2 MiB request limit, so it is limited to 1 MiB. Core does not store it. Flow steps take no files: a Flow
  input is JSON a person typed or a step returned.
- **Paging is the source's.** Core keeps no rows between pages. The source chooses page numbers or cursors; Core sends
  back what it returned. Search on the server starts again at page 1 and drops the cursor.
- **Capabilities fail open.** Capabilities are read once per connection when the page opens and again after the
  connection is saved. If the handler fails, every tab and section shows, with a notice, since each still explains a
  missing feature in its own error, as in API 4.
- **Secrets are shown, not kept.** Core checks a `secret` result (a label up to 80 characters, a value up to 16 KiB) and
  records the call in Activity as `plugin.call` with "secret shown: <label>", without the value, even from a read
  handler. The browser keeps the value only while its dialog is open.
- **Alert levels stay declared.** `levelFrom` reads a level from the event, but `map` and `level` are in the manifest,
  so the review can say which levels an event may raise. A level outside `info`, `warning` and `critical` falls back.
- **Flow step inputs are checked.** A multi-select input takes a list (or comma-separated text) of its options; a list
  input takes objects, each checked against the list's fields; a code input takes text.

## Security review

| Capability | Who can turn it on | Review | Audit |
| --- | --- | --- | --- |
| Secret results | Any handler | — | `plugin.call` with "secret shown: <label>" |
| File fields | The manifest, and the person choosing a file | — | as other calls |
| Alert levels from data | The manifest | "raises alerts: … (level from <key>)" | `plugin.event` outcome |
| Capabilities | The manifest | — | none (a read) |

Nothing here widens egress, host functions, permissions or what reaches the browser: a capability or option handler is
an ordinary read handler, and secrets in connections still never reach the browser.

## Not included

- Nested lists, and files in Flow steps.
- A rich code editor with syntax highlighting.
- Sorting tables on the server.

## Example

`web/tests/fixtures/plugin-api5` ("Fixture Mesh", category `dns`) uses every feature. It keeps its data in `ctx.store`,
so `internal/modules/plugins` `TestAPI5`, `web/tests/plugins-api5.mjs` and previews need no service.
