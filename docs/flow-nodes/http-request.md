# HTTP Request

HTTP Request calls an HTTP API, REST or GraphQL, and turns the response into items. It can add a Credential's secret to the request, page through results, send requests in batches and retry when the server is busy. Use it for any API that has no node of its own.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Method (`method`) | `GET`, `POST`, `PUT`, `PATCH`, `DELETE`, `HEAD` or `OPTIONS`. | `GET` |
| URL (`url`) | Required. An `http` or `https` address, such as `https://api.example.com/orders/{{ $json.id }}`. | none |
| Authentication (`authentication`) | `none`, or `credential`: the node's **Credential** adds its secret. | `none` |
| Credential (slot `credential`) | With `credential`: the Credential to use. | none |
| Query parameters (`query`) | Name and value rows added to the URL's query. | none |
| Headers (`headers`) | Name and value rows. | none |
| Body (`bodyType`) | For `POST`, `PUT`, `PATCH` and `DELETE`: `none`, `json`, `form`, `multipart`, `raw`, or `binary` (one of the item's files as the body). | `none` |
| JSON (`json`) | With `json`: JSON text, or an expression giving a value, such as `{{ $json }}`. | none |
| Fields (`bodyFields`) | With `form` and `multipart`: name and value rows. | none |
| Body (`raw`) | With `raw`: the body text. | none |
| Content type (`contentType`) | With `raw`: the body's content type. | `text/plain` |
| Binary property (`binaryProperty`) | With `binary` and `multipart`: the item's file to send, by its name under `binary`. | `data` |
| File field (`fileField`) | With `multipart`: the form field the file goes in, such as `file`. Empty sends no file. | none |
| Response format (`responseFormat`) | `auto`, `json`, `text`, or `binary` (keep the response as a file). | `auto` |
| File property (`responseProperty`) | With `auto` and `binary`: the name a response kept as a file gets under `binary`. | `data` |
| Include status and headers (`fullResponse`) | Each item is `{statusCode, headers, body}`. | off |
| Never fail on a status code (`neverError`) | Output 4xx and 5xx responses instead of failing. | off |
| Split into items (`split`) | A field of the response that holds a list, such as `data.items`; each entry becomes an item. | none |
| Timeout (seconds) (`timeout`) | How long each request may take, 1 to 300. | `30` |
| Retry on 429 and 5xx (`retryOnStatus`) | Try again up to 3 more times when the server answers 429 or 5xx. | on |
| Requests per batch (`batchSize`) | Send this many requests, then wait **Batch interval**, then the next batch. Empty sends them all without waiting. | none |
| Batch interval (ms) (`batchInterval`) | The wait between batches. | `1000` |
| Pagination (`pagination`) | `none`, `nextUrl` or `pageParameter`. | `none` |
| Next URL (`nextUrl`) | With `nextUrl`: an expression for the next page's address, from the last response, such as `{{ $response.body.next }}`. | none |
| Page parameter (`pageParameter`) | With `pageParameter`: the parameter that holds the page number. | `page` |
| Send it in (`pageIn`) | With `pageParameter`: `query` or `body`. | `query` |
| First page (`pageStart`) | With `pageParameter`: the first page's number. | `1` |
| Increase by (`pageStep`) | With `pageParameter`: added for each page. | `1` |
| Stop when (`stopWhen`) | With pagination: `emptyResponse`, `expression`, or `maxPages` (only **Max pages** stops it). | `emptyResponse` |
| Stop expression (`stopExpression`) | With `expression`: true when the last page has been read, such as `{{ $response.body.hasMore === false }}`. | none |
| Max pages (`maxPages`) | With pagination: the most pages to read, 1 to 100. | `10` |

Parameters are evaluated for each input item. **Next URL** and **Stop expression** are evaluated after each page, and also see:

- `$response`: the last response, `{statusCode, headers, body}`;
- `$pageCount`: how many pages have been read.

### Importing a cURL Command

**Import cURL**, in the node's Settings, fills the method, URL, query parameters, headers and body from a pasted `curl` command, as one change to undo. It reads `-X`, `-H`, `-d` and its variants, `--json`, `-F`, `-G`, `-I`, `-A` and `-e`, quotes, and lines continued with `\`, `^` or `` ` ``. A JSON body becomes **JSON**, `a=1&b=2` becomes form fields, and anything else a raw body with its content type. Secrets are left out with a notice: the `Authorization`, `Cookie` and API key headers, `-u` and `-b`. Choose a Credential under **Authentication** for them instead. Files (`-d @file`, `-F file=@…`) are not imported.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`.

The node sends one request for each input item, plus one for each further page, in order. Each response becomes items:

| Response Body | Items |
|---|---|
| An object | One item. |
| A list | One item per entry; entries that are not objects become `{"value": entry}`. |
| Text | One item `{"data": "<text>"}`. |
| Empty | No items. |

With **Split into items**, the list at that field is used instead of the whole body. With **Include status and headers**, each response is one item, `{statusCode, headers, body}`, where `body` is the split list when **Split into items** is set.

Every item pairs with the input item whose request gave it.

**Response format** `auto` keeps a file (below) when the content type is a file's, reads JSON when the content type says JSON or the body starts with `{` or `[`, and text otherwise. Response headers are by lower-case name; `Set-Cookie` is left out.

### Files

The node can send one of the item's files and keep a response as a file, in the [binary data store](../FLOWS.md#binary-data).

- **Body `binary`:** the file named by **Binary property** is the whole body, with the file's type as `Content-Type` and its size as `Content-Length`.
- **Body `multipart`:** **Fields** as form fields, then the file as the form field **File field**, with its file name and type. With **File field** empty, only **Fields** are sent.
- **Response format `binary`:** a response with a status below 400 is kept as a file.
- **Response format `auto`:** a response is kept as a file when its content type is `image/…`, `audio/…`, `video/…`, `application/octet-stream`, `application/pdf`, `application/x-tar`, or names ZIP, gzip or an Office document (such as an XLSX spreadsheet).

A response kept as a file is one item, `{"fileName", "mimeType", "size"}` (with **Include status and headers**, `{statusCode, headers}`), with the file under **File property**. The file's name comes from the response's `Content-Disposition`, else the last part of the URL's path, else `response`. Its type is the response's content type; for `application/octet-stream`, it comes from the name or the first bytes. **Split into items** does not apply to a file.

Files stream through Core in both directions, and are not held in memory. Responses with a status of 400 or more are always read as text, so an error's message shows.

### Credentials

With **Authentication** `credential`, the request goes through the Credentials service, which adds the Credential's secret as the request leaves Core, and only for the Credential's allowed hosts. The secret never reaches items, expressions or logs. Each Credential a node run uses is audited once. See [Credentials](../CREDENTIALS.md).

Without a Credential, a header that looks like a secret is hidden in the run's records: `Authorization`, `Cookie`, `Proxy-Authorization`, `X-API-Key`, `X-Auth-Token`, names ending in `-key` or `-token`, and names containing `secret` or `password`. It is still saved in the Flow's definition, so use a Credential for real secrets.

### Private Networks

Requests without a Credential leave through Core's egress guard. Each connection is checked against the address it actually dials, after name resolution, redirects included:

- Cloud metadata addresses, such as `169.254.169.254`, are always refused.
- Private, loopback, link-local and carrier-grade NAT addresses are refused, unless an instance administrator allowed the host in the **Private Hosts** card of **Settings → Flows** (**Allowed private hosts**, one per line).
- Only `http` and `https`; at most 5 redirects.

The card saves the Flow settings, which instance administrators can also read and save at `GET` and `PUT /api/flows/settings`:

```json
{"privateHosts": ["grafana.internal", "10.0.0.12"]}
```

Up to 50 host names or addresses, without ports or paths. A host matches when it is the URL's host exactly, ignoring case.

Requests with a Credential follow the Credentials service's rules, which are the same plus the Credential's allowed hosts.

### Retries

With **Retry on 429 and 5xx**, the node waits as long as `Retry-After` asks, up to a minute, or 1, 2 then 4 seconds without it. After the last try, the response counts as it is.

### Errors by Status

A 4xx or 5xx response fails the node with the status and the start of the body: *the server answered 404 Not Found: no such thing*. With **Never fail on a status code**, it becomes items like any other response.

## Examples

**One request per item.** Items `[{"id": 7}, {"id": 8}]`, `POST` to `https://api.example.com/orders/{{ $json.id }}` with the JSON body `{{ $json }}` and the query parameter `q` = `{{ $json.id * 2 }}`. Two requests go out: `/orders/7?q=14` with `{"id":7}`, and `/orders/8?q=16` with `{"id":8}`.

**Split a list.** The response `{"data": {"items": [{"n": 1}, {"n": 2}, 3]}}` with **Split into items** `data.items` gives:

```json
[{"n": 1}, {"n": 2}, {"value": 3}]
```

**Pages by number.** **Pagination** `pageParameter`, **Max pages** `10`: the node asks for `?page=1`, `?page=2`, … and stops at the first empty page, or after 10 pages.

**Pages by cursor.** **Pagination** `nextUrl`, **Next URL** `{{ $response.body.next }}`. The node follows `next` until it is empty. A relative address is resolved against the current one.

## Limits and Errors

- A response read as JSON or text is at most 10 MiB; a larger one fails the node: *the response is larger than 10 MiB; set Response format to binary to keep it as a file*.
- A response kept as a file is at most the limit for one file, 256 MiB unless an instance administrator changed it, and counts against the run's limit ([Binary Data](../FLOWS.md#binary-data)).
- Responses kept as files are not paged: with **Pagination** on, a response kept as a file fails the node, *responses kept as files are not paged; turn off pagination*.
- A `binary` or `multipart` body (with **File field**) needs the item to have the file; otherwise the node fails and names the item's files.
- At most 100 pages per item, and 10,000 items in all.
- Each request times out after **Timeout**, at most 300 seconds.
- Batches are at most 1,000 requests.
- The `Host` header comes from the URL and cannot be set.
- With **Send it in** `body`, the page number is added to **Fields**, so it reaches the server only with a `form` or `multipart` body.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
