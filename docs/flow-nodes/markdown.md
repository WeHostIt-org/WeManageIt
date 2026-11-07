# Markdown

Markdown turns Markdown into HTML, or HTML into Markdown. Use it to send a report written in Markdown as an HTML email, or to turn an HTML page or email into Markdown for a ticket, a chat message or an AI node.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Mode (`mode`) | `toHtml` (Markdown to HTML) or `toMarkdown` (HTML to Markdown). | `toHtml` |
| Markdown or HTML (`text`) | The text to turn, usually an expression such as `{{ $json.body }}`. | `{{ $json.data }}` |
| Put the result in (`outputField`) | The field for the result; a dotted path sets a nested field. | `data` |
| Keep raw HTML (`allowHtml`) | With `toHtml`: pass HTML written inside the Markdown through. Off leaves it out, which is safe for text from people you do not trust. | off |
| Line breaks as `<br>` (`hardBreaks`) | With `toHtml`: every line break in a paragraph becomes `<br>`. | off |

## What It Understands

- **Markdown to HTML** follows CommonMark with GitHub's extensions: tables, strikethrough (`~~`), task lists (`- [x]`) and bare links.
- **HTML to Markdown** writes headings, paragraphs, bold, italic, strikethrough, inline code, code blocks (with their `language-` class), links, images, nested and numbered lists, quotes, rules and tables (the first row is the header). Scripts, styles and the head are left out; other elements give their text. Characters Markdown would read as markup, such as `*` and `_`, are escaped.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: each input item with the result added, paired with it.

## Example

With **Markdown or HTML** `{{ $json.report }}`, **Put the result in** `html`, and the item `{"report": "# Patch report\n\n**3** hosts patched."}`, the item gains `"html": "<h1>Patch report</h1>\n<p><strong>3</strong> hosts patched.</p>\n"`.

## Limits and Errors

- The text must be a string; a number or an object fails the node.
- Each output item is at most 1 MiB, and a node outputs at most 10,000 items.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
