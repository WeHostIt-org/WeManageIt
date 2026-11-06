# Send Email

Send Email sends one email for each item through an SMTP server, with a text body, an HTML body or both, and attachments.

The server is an `smtp` Connection Resource of the workspace, picked in the node's **SMTP server** slot. See [Connection Resources](../AUTOMATION-RESOURCES.md).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| SMTP server (slot `credential`) | Required. An `smtp` Connection Resource you may use. | none |
| From (`fromEmail`) | The sender, such as `Ops <ops@example.com>`. Empty uses the resource's **From**; with neither, the node fails. | none |
| To (`to`) | Required. Addresses separated by commas, or a list an expression gives. | none |
| Cc (`cc`) | As **To**. | none |
| Bcc (`bcc`) | As **To**. These recipients are not shown in the message. | none |
| Reply to (`replyTo`) | As **To**. | none |
| Subject (`subject`) | Required. One line. | none |
| Text (`text`) | The plain-text body. | none |
| HTML (`html`) | The HTML body. With **Text** too, mail apps choose which to show. | none |
| Attachments (`attachments`) | Rows of `{fileName, content, encoding, contentType}`. **Content is** (`encoding`) is `text` or `base64`, `text` unless set. An empty or invalid content type is guessed from the file name, else `application/octet-stream`. | none |
| Timeout (seconds) (`timeout`) | For each message, 1 to 300. | `60` |

Give the text, the HTML, or both; a message with only attachments is allowed too.

Attachments take their content from the parameter, not from the item's files under `binary`. To attach an item's file, put [Extract from File](extract-from-file.md) with **Format** `base64` before Send Email, then give the row **Content** `{{ $json.data }}` and **Content is** `base64`.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`.

Each input item sends one message, with that item's parameters, and gives one item:

```json
{"messageId": "<…@example.com>", "from": "\"Ops\" <ops@example.com>", "to": ["<ana@example.com>"], "cc": [], "bcc": [], "subject": "Disk full on web1"}
```

## Connection Security

The node connects as the resource says:

- With **Implicit TLS** on (port 465 unless the resource gives one), it uses TLS from the start.
- Otherwise (port 587 unless the resource gives one) it switches to TLS with STARTTLS whenever the server offers it.
- It checks the server's certificate against its host name, and uses TLS 1.2 or later.
- It signs in with the resource's **User** and **Password** when there is a user. The password is never sent unencrypted, except to a server on the same machine (`localhost` or a loopback address): with a user, a server that offers no TLS fails the node. Without a user, the message is sent even when the server offers no TLS.

## Credentials, Permissions and Audit

- Core opens the resource for the run as whoever the run acts as (see [Who a Run Acts As](../FLOWS.md#who-a-run-acts-as)), who needs **use** access to it: by default workspace operators, developers and admins, and anyone it or its folder is shared with to run.
- The password is hidden in the run's records and output, and never in the node's errors.
- Each node run's use is audited once, as `credential.use`.
- Each node run is also audited as `flow.node.email.send`, with the resource, the number of messages sent and recipients, and whether it succeeded.

## Examples

**Tell each owner.** Items `[{"owner": "ana@example.com", "host": "web1", "used": 95}]`, **To** `{{ $json.owner }}`, **Subject** `Disk on {{ $json.host }} at {{ $json.used }}%`, **Text** `The disk on {{ $json.host }} is almost full.`

**Send a report.** An Attachments row with **File name** `report.csv` and **Content** `{{ $json.csv }}`.

## Limits and Errors

- At most 100 recipients per message, To, Cc and Bcc together.
- Attachments are at most 10 MiB in all, and a message at most 25 MiB.
- A subject with a line break is refused, and so is text in an address field that is not a list of email addresses, so headers cannot be added through them.
- Attachment file names lose any folder part, control characters and quotes.
- The first message that fails stops the node and fails it, naming the item. The messages before it were sent.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
