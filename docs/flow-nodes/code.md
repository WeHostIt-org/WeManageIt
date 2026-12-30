# Code

Code runs a script, and what the script returns becomes the node's items. It has two modes:

- **JavaScript** runs inside Core in moments, on the same engine as expressions, with no network, file system or timers; it can read its items' files and make new ones. Use it to reshape items when the data nodes are not enough.
- **An Action runtime** runs a script in any language Actions support (Python, TypeScript, Go, Bash, PowerShell and the others) in the sandbox, as an execution of its own. Use it when you need a language's libraries, the network, or a server's tools.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Run in (`mode`) | `javascript` (inside Core) or `runtime` (an Action runtime). | `javascript` |
| Run the script (`run`) | JavaScript: `all` runs it once for all items; `each` runs it once for each item, with `$json` the item. | `all` |
| Language (`language`) | Runtime: the script's language. | none |
| Runtime (`runtime`) | Runtime: an Action runtime the language does not name. | none |
| Code (`code`) | Required. The script. | a JavaScript example |
| Timeout (seconds) (`timeout`) | JavaScript: how long the script may run, 1 to 60. | `10` |
| Sandbox Template (`sandbox`) | Runtime: a container [sandbox template](../AGENT-LIBRARY.md#sandbox-templates) of the Agent Library to run in. | none |
| Runtime settings (`settings`) | Runtime: the runtime's settings, as for an Action, such as its server or image. | none |
| Inputs (`inputs`) | Runtime: named values for the script's `main` function. Each can be an expression. | none |

A Code node saved before modes existed, with a language, runs in its runtime.

## JavaScript

The script is the body of a function: write `return` to give the items.

```js
// $input.all() are the input items; return the items to output.
return $input.all().map(item => ({json: {...item.json, checked: true}}));
```

### What Scripts See

| Name | Is |
|---|---|
| `$input.all()`, `.first()`, `.last()`, `.item` | The input items, as `{json, …}`, and the current one. |
| `items`, `item` | The same: every input item, and the current one. |
| `$json` | The current item's JSON: with `all`, the first item's (`{}` when there are none). |
| `$binary` | The current item's files by name, with `.text()`, `.base64()` and `.json()` to read them: with `all`, the first item's. See [Files](#files). |
| `$files.write(name, content, mimeType, encoding)` | Makes a new file and gives its reference. See [Files](#files). |
| `$itemIndex` | The current item's position, from 0. |
| `$("Name")`, `$node["Name"]` | An earlier node's output, as in expressions. `.item` follows pairing from the current item. |
| `$flow`, `$execution`, `$vars` | As in [expressions](../FLOWS.md#expressions). |
| `DateTime`, `Duration` | The date library of expressions, in the Flow's time zone. |
| `$ifEmpty(value, fallback)` | As in expressions. |
| `console.log`, `.info`, `.warn`, `.error`, `.debug` | Write to the run's output, as `<node>: console: …`. |

There is no `require`, `import`, `fetch`, `setTimeout` or file system access. `$secrets` is refused when the Flow is saved: give an [HTTP Request](http-request.md) node a Credential instead. `{{ }}` in a script is plain text, not an expression.

### What Scripts Return

| Return | Items |
|---|---|
| An object | One item, with the object as its JSON. |
| `{json: {...}}`, optionally with `binary` and `pairedItem` | One item, with that JSON and those files. |
| A list of either | One item per entry. |
| `null`, `undefined`, or no `return` | No items. |

`pairedItem` is an input item's position, `{item, input}`, or a list of them. With `each`, items pair with the item the script ran for unless they say otherwise. With `all`, items pair as `pairedItem` says.

To run a JavaScript script once per item, use **Run the script** `each`. With the node's per-item mode instead, each run of the script sees only its own item.

### Files

`$binary` is the current item's files, by name, each `{id, mimeType, fileName, size}`, as `item.binary` is. Its readers take a file's name, `data` when left out:

| Reader | Gives |
|---|---|
| `$binary.text("data")` | The file as text. Bytes that are not valid UTF-8 become `�`. |
| `$binary.json("data")` | The file read as JSON. |
| `$binary.base64("data")` | The file's bytes as base64. |

With `each`, `$binary` is the item the script runs for; with `all`, it is the first item's.

`$files.write(name, content, mimeType, encoding)` stores a new file and gives its reference. `encoding` is `text` (the default) or `base64`; without `mimeType`, the type comes from the name or the first bytes. To put a file on an item, return the item with it under `binary`:

```js
const rows = $binary.json("data");
const csv = "id,total\n" + rows.map(r => r.id + "," + r.total).join("\n");
return {json: {rows: rows.length}, binary: {report: $files.write("report.csv", csv, "text/csv")}};
```

Returned items may carry only files their input items had, or files the script wrote with `$files.write`; any other reference fails the node: *the file "x" is not one of the items' files or one $files.write made*. To keep the input's files, return them: `$input.all().map(i => ({json: {...i.json, checked: true}, binary: i.binary}))`. A plain object returned without `json` is all JSON, so a `binary` field in it is data, not files.

## Action Runtime

The script runs like a script step of an OpenFlow Flow: its `main` function takes **Inputs** and returns its result. What it returns becomes items: an object is one item, a list of objects one item per entry, and anything else one item `{"result": value}`.

Items are not passed to the script by themselves: pass what it needs as an input, such as `{{ $input.all().map(i => i.json) }}`. Items' files are not passed, and the items it gives have none; use [Write File](write-file.md) to hand it a file reference from the workspace's Storage instead. **Inputs** are evaluated for the first item; to run the script once per item, set the node to run per item (`mode: perItem`), with up to `itemParallelism` at a time. The node's own timeout, retries, worker tag and priority apply to its executions. See [Actions](../ACTIONS.md) for runtimes and their settings.

## Examples

JavaScript, `all`, items `[{"n": 1}, {"n": 2}]`:

```js
return {total: $input.all().reduce((s, i) => s + i.json.n, 0)};
```

gives `[{"total": 3}]`.

JavaScript, `each`:

```js
return {double: $json.n * 2, index: $itemIndex};
```

gives `[{"double": 2, "index": 0}, {"double": 4, "index": 1}]`.

Python, in a runtime, with the input `rows` = `{{ $input.all().map(i => i.json) }}`:

```python
def main(rows: list):
    return [{"id": r["id"], "ok": r["n"] > 1} for r in rows]
```

## Limits and Errors

JavaScript scripts:

- run for at most **Timeout**, 10 seconds unless set, at most 60;
- are stopped when Core's memory grows by more than 64 MiB while they run;
- are at most 100,000 characters;
- see at most 16 MiB of data and return at most 16 MiB;
- nest calls at most 1,000 deep, with the same string and array limits as expressions;
- run a few at a time across Core (one per CPU core, at least two), and wait for a turn;
- write at most 100 console lines of 2,000 characters each;
- read files of at most 64 MiB each with `$binary`, and write files with `$files.write` within the limits for one file and one run ([Binary Data](../FLOWS.md#binary-data)).

An error names the script's line, such as *nope (line 1)*. A script that does not compile is a save problem. Returning a number, text, or a list with something other than objects fails the node.

Runtime scripts have the limits of their Action runtime and the node's timeout.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
