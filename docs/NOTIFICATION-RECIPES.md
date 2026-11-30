# Notification recipes

Backup, repository and vulnerability alerts reach chat and automation tools through [Alerters](ALERTS.md). This page shows exactly what is sent and how to use it in Slack, Discord, n8n and Zapier.

The examples are real payloads: `TestNotificationExamples` (in `internal/modules/alerts`) sends the same alerts through the webhook, Slack and Discord Alerters and fails if anything here differs from what WeManageIt sends.

## Which alerts

| Alert type | Sent when | Level |
|---|---|---|
| `backup_run` | A backup policy's run failed (critical) or was only partly saved (warning); resolved by the next success. Each success is also an info event | critical, warning, info |
| `backup_maintenance` | An integrity check found a repository damaged (critical, resolved by a passing check); maintenance failed (warning) or finished (info) | critical, warning, info |
| `vulnerability_report` | A vulnerability report is sent, on request or weekly | info |

Choose these types on the Alerter, and its minimum level: *warning* sends failures only; *info* adds every success and finished maintenance.

Every other alert type ([ALERTS.md](ALERTS.md#what-raises-an-alert) lists them) arrives in the same payload with its own `alert.type` and `alert.details`. Observe alert rules, for example, put their labels and annotations in `alert.details` as `label.<name>` and `annotation.<name>`. To page a person and track who owns a problem, rather than only notify a channel, use [Incidents](INCIDENTS.md).

## The webhook payload

A **Custom webhook** Alerter sends `POST` JSON. Headers: `Content-Type: application/json`, `X-WMI-Event: alert.open` (or `alert.resolve`, `alert.test`), and, with a signing secret, `X-WMI-Signature: sha256=<hex HMAC-SHA256 of the body>`.

| Field | Meaning |
|---|---|
| `event` | `open`, `resolve` or `test` |
| `title` | Level and title, ready to show (`🔴 CRITICAL: Backup failed: nightly`, `✅ Resolved: …`) |
| `body` | Message, environment, details and time, as plain text lines |
| `alert.type`, `alert.level` | See the table above |
| `alert.title`, `alert.message` | Without decoration |
| `alert.environment`, `alert.environmentId` | The server |
| `alert.details` | Named facts: for backups `Policy`, `Run`, `Execution`, `Status`, `Repositories`, `Error`; for maintenance `Repository`, `Action`, `Server`, `Mode`, `Error`, `Execution` |
| `alert.startedAt`, `alert.resolvedAt` | When it opened and resolved (`null` while open) |
| `sentAt` | When this notification was sent |

Examples: [a failed backup](examples/notifications/webhook-backup-failed.json), [its resolution](examples/notifications/webhook-backup-resolved.json), [a damaged repository](examples/notifications/webhook-repository-damaged.json), [a vulnerability report](examples/notifications/webhook-vulnerability-report.json).

### Checking the signature

Set a signing secret on the Alerter and check every request before acting on it. [verify-signature.js](examples/notifications/verify-signature.js) does it in Node with a constant-time comparison; the test runs it against a signed payload. It needs the **raw** body, byte for byte: parsing and re-serializing JSON changes it.

## Slack

Use the **Slack or Mattermost** Alerter kind with a Slack [incoming webhook](https://api.slack.com/messaging/webhooks) URL for the channel. Slack receives `{"text": "*<title>*\n<body>"}` ([example](examples/notifications/slack-backup-failed.json)): the title in bold, then the message and details. Mattermost incoming webhooks take the same.

To post to several channels by alert type, add one Alerter per channel with its types (for example backups to `#backups`, vulnerability reports to `#security`).

## Discord

Use the **Discord** Alerter kind with a channel webhook URL (Channel settings → Integrations → Webhooks). Discord receives `{"content": "**<title>**\n<body>", "allowed_mentions": {"parse": []}}` ([example](examples/notifications/discord-backup-failed.json)), cut to Discord's 2000 characters, and never pings `@everyone` or roles.

## n8n

1. Add a **Webhook** node: method `POST`, a path such as `wemanageit`, response *Immediately*. Under *Options*, turn on **Raw Body**, so the signature can be checked.
2. Add a **Code** node (*Run Once for Each Item*) that checks the signature and parses the body:

   ```js
   const crypto = require("crypto");
   const secret = $env.WMI_WEBHOOK_SECRET; // or paste it into an n8n credential
   const raw = Buffer.from($input.item.binary.data.data, "base64");
   const signature = $input.item.json.headers["x-wmi-signature"];
   const expected = crypto.createHmac("sha256", secret).update(raw).digest();
   const given = Buffer.from((signature || "").replace(/^sha256=/, ""), "hex");
   if (given.length !== expected.length || !crypto.timingSafeEqual(given, expected)) {
     throw new Error("Not signed by WeManageIt");
   }
   return { json: JSON.parse(raw.toString("utf8")) };
   ```

   This is [verify-signature.js](examples/notifications/verify-signature.js) inlined; allow the `crypto` module with `NODE_FUNCTION_ALLOW_BUILTIN=crypto`.
3. Add an **If** node: `{{ $json.alert.type }}` is `backup_run` **and** `{{ $json.event }}` is `open`, then act: open a ticket with `{{ $json.alert.title }}` and `{{ $json.alert.details.Error }}`, page someone for `{{ $json.alert.level }}` = `critical`, or post `{{ $json.title }}` and `{{ $json.body }}` elsewhere. Route `resolve` events to close the ticket, matching on `{{ $json.alert.id }}`.
4. In WeManageIt, add a **Custom webhook** Alerter with the Webhook node's production URL and the same signing secret; choose the alert types; **Test** it.

## Zapier

1. Trigger: **Webhooks by Zapier → Catch Raw Hook** (to check the signature) or **Catch Hook** (parsed fields only). Copy its URL into a **Custom webhook** Alerter and **Test** it, so Zapier sees a sample.
2. With Catch Raw Hook, add **Code by Zapier → Run JavaScript** with input data `raw` = *Raw Body* and `signature` = *Headers X-Wmi-Signature*, and the code of [verify-signature.js](examples/notifications/verify-signature.js) followed by:

   ```js
   if (!verify(Buffer.from(inputData.raw, "utf8"), inputData.signature, "<signing secret>")) throw new Error("Not signed by WeManageIt");
   const p = JSON.parse(inputData.raw);
   output = { event: p.event, type: p.alert.type, level: p.alert.level, title: p.alert.title, error: (p.alert.details || {}).Error || "", policy: (p.alert.details || {}).Policy || "", text: p.title + "\n" + p.body };
   ```

   With Catch Hook, Zapier flattens nested fields: use `alert__type`, `alert__level`, `alert__details__Policy`, `alert__details__Error`.
3. **Filter by Zapier**: continue only if `type` (or `alert__type`) exactly matches `backup_run` and `event` exactly matches `open`.
4. Act: create a ticket, send an SMS for `critical`, or append a row to a spreadsheet with `policy`, `level` and `error`.

## Notices to customers

To tell people without accounts, such as customers, about maintenance or an outage:

1. Under **Notifications → Settings**, set **Public Sender Name** to the name customers know (such as "Example Shop Notifications").
2. Under **Notifications → Subscribers**, **Add External Subscriber** for each customer, with their customer number as **Reference**, and add them to a list such as **Customers**. On each one's page, **Add Contact Method** and **Verify** it: the customer reads you the code sent to their address.
3. Add a route that matches the events to announce (for example `website.maintenance.*` from your website's source) with a **Send** step to the **Customers** audience. Tick **Required** for notices they must get whatever their preferences.

Each message ends with an Unsubscribe link for the method it went to. The subscriber's **Deliveries** tab shows what was sent; **Resubscribe** turns a method back on only when the customer asks.

## Testing a recipe

**Test** on an Alerter sends an `event: "test"` notification. Then trigger a real one: run a backup policy whose repository is unreachable (a `backup_run` failure), run it again once reachable (the resolution), or send a vulnerability report. Each alert's deliveries, and **Alerts → Deliveries**, show whether the tool accepted them.

Live acceptance with real Slack, Discord, n8n and Zapier accounts is tracked as NOTIFY-LIVE.
