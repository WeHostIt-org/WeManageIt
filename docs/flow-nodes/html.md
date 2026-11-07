# HTML

HTML reads web pages and HTML fragments: it extracts values by CSS selector into fields, turns HTML into plain text, or turns items into an HTML table. Use it to read an appliance's status page that has no API, to clean up HTML email bodies, or to put a table in a report email.

HTML is parsed as a browser would, so broken markup still reads. Nothing in it is run or fetched.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Operation (`operation`) | `extract` (by CSS selector), `toText` (HTML to text) or `toTable` (items to an HTML table). | `extract` |
| HTML from (`source`) | With `extract` and `toText`: `json` (a field) or `binary` (a file of the item). | `json` |
| HTML field (`field`) | The field that holds the HTML, or with `binary` the file's binary property. A dotted path reads a nested field. | `data` |
| Values to extract (`extractions`) | With `extract`: a list of values, each with the fields below. | none |
| Trim and collapse spaces (`trim`) | With `extract`: trim text and attribute values, and collapse runs of spaces. | on |
| Keep the item's other fields (`keepFields`) | With `extract`: keep the input item's fields beside the extracted ones. Off gives items of the extracted fields only. | off |
| Put the text in (`outputField`) | With `toText`: the field for the text. | `text` |
| Leave out (`skipSelectors`) | With `toText`: CSS selectors of elements to leave out. | `script, style, noscript, template, head` |
| Keep link addresses (`keepLinks`) | With `toText`: write links as `text (address)`. | off |
| Columns (`tableFields`) | With `toTable`: the fields to show, in order. Empty uses the first item's fields. | empty |
| Put the table in (`tableField`) | With `toTable`: the field of the one output item that holds the table. | `table` |

Each value to extract has:

| Field | What It Does |
|---|---|
| Field (`key`) | Where the value goes; a dotted path sets a nested field. |
| CSS selector (`selector`) | Which element, such as `table.hosts td:nth-child(2)`, `a[href]` or `#status`. |
| Return (`return`) | `text` (its text), `attribute` (an attribute's value), `html` (its inner HTML), `outerHtml` (the element itself) or `value` (a form control's value: an input's `value`, a textarea's text, or a select's chosen option). |
| Attribute (`attribute`) | With `attribute`: the attribute, such as `href`. |
| Every match, as a list (`all`) | Give every matching element's value as a list. Off gives the first match's value, or `null` when nothing matches. |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`. `extract` and `toText` give one item per input item, paired with it. `toTable` gives one item for all the input items.

`toText` puts block elements on lines of their own, adds a blank line after paragraphs, headings, lists and tables, writes list items as `- item`, and separates table cells with tabs.

`toTable` writes a `<table>` with a `<thead>` of the column names and a row per item. Values are escaped; objects and lists are written as JSON.

## Example

A status page holds `<table class="hosts"><tr><td><a href="/h/1">web-1</a></td><td class="state">up</td></tr>…</table>`. With these values:

| Field | CSS selector | Return | Every match |
|---|---|---|---|
| `names` | `table.hosts td:first-child` | `text` | on |
| `links` | `table.hosts a` | `attribute`, `href` | on |
| `firstState` | `td.state` | `text` | off |

the item is `{"names": ["web-1", "db-1"], "links": ["/h/1", "/h/2"], "firstState": "up"}`.

## Limits and Errors

- A selector that does not parse is a problem when the Flow is saved, and fails the node if it comes from an expression.
- A file read with `binary` is at most 8 MiB.
- Each output item is at most 1 MiB, and a node outputs at most 10,000 items. `toTable` fails with a clear message when the table passes 1 MiB.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
