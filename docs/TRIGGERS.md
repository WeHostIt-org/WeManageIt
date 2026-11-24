# Event triggers

A trigger starts an Action or a Flow for each event from a source: an email, a message on a queue, a row changed in PostgreSQL, a file changed in Google Drive. Triggers belong to a workspace and run what they start as the administrator who saved them. Manage them under **Automation → Triggers**, with `wmi triggers list`, or through `/api/triggers`.

Each trigger shows its **status** (listening, error with the last error, or disabled), how many events it handled and when the last arrived. A source that fails is retried with a growing delay (1 second up to a minute). Saving a trigger restarts its listener; changing its source (kind or settings) also starts it over from the newest events.

## What a run receives

With **Pass the event as** set (an argument name such as `event`), the run gets the whole event in that argument. Left empty, the event's fields become the arguments, and fields the Action or Flow does not take are dropped. Each event starts its own run with its own resource, so events do not wait for one another; a trigger starts at most 20 runs a second (bursts of 100) and reports an error beyond that.

## Sources

| Kind | Settings (`config`) | Credentials (shared secret) | Delivery |
| --- | --- | --- | --- |
| `email`, mode `smtp` | `address`: the local part | — | Core receives mail itself; see below |
| `email`, mode `imap` | `host` (host:port), `security` (tls, starttls, none), `mailbox` (INBOX), `markSeen`, `intervalSeconds` | `user:password` | Polls; the first poll starts after the newest message |
| `websocket` | `url` (ws:// or wss://), `initialMessages` | optional `Authorization` header value | Each message received |
| `postgres` | `publication`, `tables` (created into the publication when missing), `slot` | `postgres://` connection string | Logical replication; each inserted, updated, deleted or truncated row |
| `mqtt` | `broker` (tcp://, ssl://), `topics` (wildcards allowed), `qos` | optional `user:password` | Persistent session; each message acknowledged once its run is queued |
| `kafka` | `brokers`, `topics`, `group`, `fromBeginning`, `tls` | optional SASL/PLAIN `user:password` | Consumer group; each record committed once its run is queued |
| `nats` | `url`, `subject` (wildcards allowed), `queue` | optional `user:password` or token | Core NATS; a queue group shares messages between several Cores |
| `amqp` | `url` (amqp:// or amqps://), `queue` | optional `user:password` | RabbitMQ and other AMQP 0-9-1 brokers; acknowledged once queued, requeued on failure |
| `sqs` | `queueUrl`, `region`, `endpoint` | `access key ID:secret key` | Long polling; deleted once queued |
| `pubsub` | `project`, `subscription` | service account key JSON (or authorized user JSON, or an access token) | Pull; acknowledged once queued |
| `eventgrid` | — | — | Push to the trigger's endpoint; see below |
| `nextcloud` | `url`, `types` (such as file_created), `intervalSeconds` | `user:app password` | Polls the activity stream |
| `gdrive` | `driveId`, `intervalSeconds` | Google credentials as for Pub/Sub | Polls the changes feed; each change |
| `gcalendar` | `calendar`, `intervalSeconds` | Google credentials as for Pub/Sub | Polls with a sync token; each created, changed or cancelled event |
| `plugin` | `plugin`, `event`, optionally `connection` (a connection's ID) | — | An installed plugin's event; see below |

Credentials are shared secrets (**Integrations → Shared Configuration**), read when the listener starts; the trigger names the secret. Polling sources check every `intervalSeconds` (10 seconds to a day, 60 by default).

**Delivery guarantees.** Brokers with acknowledgements (MQTT, Kafka, AMQP, SQS, Pub/Sub) and PostgreSQL only acknowledge, commit or confirm an event after its run is queued. If Core stops, or a run cannot be queued, the source delivers it again. A run can therefore start twice for the same event; Actions should tolerate that. Core NATS, WebSockets and Event Grid have no acknowledgement to hold: a message that arrives while a run cannot be queued is lost (NATS, WebSocket) or answered with an error so Event Grid retries it.

### Email

- **SMTP:** set `WMI_SMTP_ADDR` (such as `:2525`) and `WMI_SMTP_DOMAIN` (the domain in addresses) on Core, and point MX or a mail relay at it. A trigger's address is `<address>+<token>@<domain>`. Mail to an unknown address or a wrong token is refused (550). Messages up to 10 MiB are accepted. Put TLS and spam filtering in front of Core, for example in your mail relay.
- **IMAP:** Core polls the mailbox over TLS (or STARTTLS, or plain for local servers) and runs each new message by UID. It reads without marking messages read unless `markSeen` is set.

The event holds `from`, `to`, `cc`, `subject`, `date`, `messageId`, `headers`, `text`, `html` and `attachments` (each with `filename`, `contentType`, `size` and `base64`). SMTP adds `envelopeFrom`; IMAP adds `uid`.

### PostgreSQL

The database needs `wal_level=logical`, and the user in the connection string needs the `REPLICATION` attribute (and ownership of the tables to create a publication). The trigger creates its replication slot (`wmi_<trigger id>` unless `slot` is set) and drops it when the trigger is deleted. A slot that is not consumed keeps WAL on the server, so delete triggers you no longer use. Events hold `operation` (insert, update, delete, truncate), `schema`, `table`, `row` (the new values, typed), `old` (the replica identity or full old row when `REPLICA IDENTITY FULL`), `lsn` and `committedAt`. All of a transaction's changes are queued before it is confirmed.

### Azure Event Grid

An Event Grid trigger has an endpoint, `…/hooks/triggers/<id>?token=<token>`, shown once it is saved. Use it as a webhook subscription endpoint. Core answers the subscription validation handshake (Event Grid schema) and the CloudEvents webhook OPTIONS check. Each event in a delivery (Event Grid or CloudEvents schema, up to 1 MiB) starts a run. A disabled trigger answers 503 so Event Grid retries later.

### Plugin events

A **Plugin event** trigger starts its run for an event an installed plugin (API 4) reports, such as a new ticket or an accepted order in a billing system: choose the plugin's event, and optionally one of its connections. Saving refuses an event no installed plugin declares. The plugin's polling or webhook source delivers the event, and WeManageIt records each event once and starts every trigger listening for it (see [Plugins: Events](PLUGINS.md#events)).

The event holds `plugin`, `pluginName`, `connection`, `connectionName`, `source`, `event`, `label`, `id`, `key`, `title`, `message`, `resolve` (true when the condition cleared), `data` (the fields the plugin declares) and `at`. An event that cannot start a run is reported on the trigger and in the plugin's event list; it is not delivered again.

## Limits

- One listener per trigger runs on each Core; with several Cores, brokers with consumer groups (Kafka, NATS queue groups, AMQP, SQS, Pub/Sub) share the events, while the others would deliver each event once per Core. Run one Core for those.
- Google and Nextcloud triggers poll; there are no push notification channels.
- AMQP was verified against the amqp091 client's own tests' protocol only; see [Verification](VERIFICATION.md) for the live check still to do.

## API

`GET /api/triggers[?workspace=]`, `POST /api/triggers`, `GET|PUT|DELETE /api/triggers/{id}` (updates and deletes take the current `version`). See the [OpenAPI contract](openapi.json).

## Desktop app

The desktop app shows Triggers as the web does: New Trigger, Edit, Enable and Disable are native, and Show Address and Show Endpoint show the token-bearing address once. Delete opens the page in the browser.
