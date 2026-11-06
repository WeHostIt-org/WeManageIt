# Send Email

Send Email sends one email for each item through an SMTP server, with a text body, an HTML body or both, and attachments.

The server is an `smtp` Connection Resource of the workspace, picked in the node's **SMTP server** slot. See [Connection Resources](../AUTOMATION-RESOURCES.md).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| SMTP server (slot `credential`) | Required. An `smtp` Connection Resource you may use. | none |
| From (`fromEmail`) | The sender, such as `Ops <ops@example.com>`. Empty uses the resource's **From**. | none |
| To (`to`) | Required. Addresses separated by commas, or a list an expression gives. | none |
| Cc (`cc`) | As **To**. | none |
| Bcc (`bcc`) | As **To**. These recipients are not shown in the message. | none |
| Reply to (`replyTo`) | As **To**. | none |
| Subject (`subject`) | Required. One line. | none |
| Text (`text`) | The plain-text body. | none |
| HTML (`html`) | The HTML body. With **Text** too, mail apps choose which to show. | none |
| Attachments (`attachments`) | Rows of `{fileName, content, encoding, contentType}`. **Content is** (`encoding`) is `text` or `base64`. An empty content type is guessed from the file name. | none |
| Timeout (seconds) (`timeout`) | For each message, 1 to 300. | `60` |

Give the text, the HTML or both.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`.

Each input item sends one message, with that item's parameters, and gives one item:

```json
{"messageId": "<…@example.com>", "from": "\"Ops\" <ops@example.com>", "to": ["<ana@example.com>"], "cc": [], "bcc": [], "subject": "Disk full on web1"}
```

## Connection Security

The node connects as the resource says:

- With **Implicit TLS** on (usually port 465), it uses TLS from the start.
- Otherwise (usually port 587) it switches to TLS with STARTTLS whenever the server offers it.
- It checks the server's certificate against its host name.
- It signs in with the resource's **User** and **Password** when there is a user. The password is never sent unencrypted, except to a server on the same machine (`localhost`). A server that offers no TLS fails the node.

## Credentials, Permissions and Audit

- Core opens the resource for the run as whoever the run acts as, who needs **use** access to it: workspace operators, developers and admins.
- The password is hidden in the run's records and output, and never in the node's errors.
- Each node run's use is audited once, as `credential.use`.
- Each node run is also audited as `flow.node.email.send`, with the number of messages and recipients.

## Examples

**Tell each owner.** Items `[{"owner": "ana@example.com", "host": "web1", "used": 95}]`, **To** `{{ $json.owner }}`, **Subject** `Disk on {{ $json.host }} at {{ $json.used }}%`, **Text** `The disk on {{ $json.host }} is almost full.`

**Send a report.** An Attachments row with **File name** `report.csv` and **Content** `{{ $json.csv }}`.

## Limits and Errors

- At most 100 recipients per message, To, Cc and Bcc together.
- Attachments are at most 10 MiB in all, and a message at most 25 MiB.
- A subject or address with a line break is refused, so headers cannot be added through them.
- The first message that fails stops the node and fails it, naming the item. The messages before it were sent.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
