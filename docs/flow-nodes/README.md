# Flow Nodes

These pages describe the core and WeManageIt nodes of graph Flows: what each one does, its parameters, the items it takes and gives, and the limits it enforces. For graph Flows in general (items, scheduling, node settings, expressions), see [Flows: Graph Flows](../FLOWS.md#graph-flows).

`GET /api/flows/node-types` lists every node type with its parameters. Each core type's `docs` field names its page here.

| Node | Type | Group | Does | Page |
|---|---|---|---|---|
| Start | `trigger.manual` | Trigger | Starts a run when the Flow is run, scheduled or called, with its inputs as one item. | [start.md](start.md) |
| On Failure | `trigger.error` | Trigger | Runs the nodes after it when a node fails the run, with the error as one item. | [on-failure.md](on-failure.md) |
| Schedule | `trigger.schedule` | Trigger | Starts a run on a timetable: intervals or cron, in a time zone, until an optional end date. | [schedule.md](schedule.md) |
| Webhook | `trigger.webhook` | Trigger | Starts a run for each request to its URL below `/r`. | [webhook.md](webhook.md) |
| Form | `trigger.form` | Trigger | Serves a form at `/form/<path>` and starts a run for each submission. | [form.md](form.md) |
| Chat | `trigger.chat` | Trigger | Serves a chat at `/chat/<path>` and in a widget, and starts a run for each message. | [chat-trigger.md](chat-trigger.md) |
| Notification Event | `trigger.notify` | Trigger | Starts a run when a notification route's Run Flow step names the Flow, with the event as its item. | [notification-event.md](notification-event.md) |
| WeManageIt Event | `trigger.wmi` | Trigger | Starts a run when an incident, alert, Stack, Procedure, Runbook, approval or Work event happens. | [wemanageit-event.md](wemanageit-event.md) |
| Postgres Trigger | `trigger.postgres` | Trigger | Starts a run for each NOTIFY on PostgreSQL channels, through LISTEN on a PostgreSQL Connection Resource. | [postgres-trigger.md](postgres-trigger.md) |
| Redis Trigger | `trigger.redis` | Trigger | Starts a run for each message published on Redis or Valkey channels. | [redis-trigger.md](redis-trigger.md) |
| Kafka Trigger | `trigger.kafka` | Trigger | Starts a run for each record on Kafka topics, read as a consumer group, committing each once its run is queued. | [kafka-trigger.md](kafka-trigger.md) |
| RabbitMQ Trigger | `trigger.rabbitmq` | Trigger | Starts a run for each message on a RabbitMQ or other AMQP 0-9-1 queue, acknowledging each once its run is queued. | [rabbitmq-trigger.md](rabbitmq-trigger.md) |
| MQTT Trigger | `trigger.mqtt` | Trigger | Starts a run for each message on MQTT topic filters, with a persistent session, acknowledging each once its run is queued. | [mqtt-trigger.md](mqtt-trigger.md) |
| No Operation | `core.noop` | Flow | Passes its items on unchanged. | [no-operation.md](no-operation.md) |
| Merge | `core.merge` | Flow | Joins the items of 2 to 10 inputs. | [merge.md](merge.md) |
| If | `core.if` | Flow | Sends each item to its true or false output. | [if.md](if.md) |
| Switch | `core.switch` | Flow | Sends each item to the output of the rule it matches, or to the output an expression gives. | [switch.md](switch.md) |
| Loop Over Items | `core.loop` | Flow | Runs the nodes on its Loop output once per batch of items. | [loop-over-items.md](loop-over-items.md) |
| Wait | `core.wait` | Flow | Waits for a time, until a date, or until its resume URL is called. | [wait.md](wait.md) |
| Compare Datasets | `core.compare` | Flow | Matches two inputs' items by key fields and splits them into In A Only, Same, Different and In B Only. | [compare-datasets.md](compare-datasets.md) |
| Stop and Error | `core.stopAndError` | Flow | Fails the run on purpose, with a message or an error object. | [stop-and-error.md](stop-and-error.md) |
| Run Flow | `core.subflow` | Flow | Runs another Flow of the workspace; its result becomes items. | [run-flow.md](run-flow.md) |
| Respond to Webhook | `core.respond` | Flow | Answers the request that started the run, while the run carries on. | [respond-to-webhook.md](respond-to-webhook.md) |
| Edit Fields | `core.set` | Data | Sets, keeps and removes fields on each item. | [edit-fields.md](edit-fields.md) |
| Filter | `core.filter` | Data | Keeps the items that meet conditions or an expression. | [filter.md](filter.md) |
| Sort | `core.sort` | Data | Sorts items by fields, by an expression, or randomly. | [sort.md](sort.md) |
| Limit | `core.limit` | Data | Keeps the first or last items, up to a number. | [limit.md](limit.md) |
| Remove Duplicates | `core.dedupe` | Data | Keeps the first of the items that are the same. | [remove-duplicates.md](remove-duplicates.md) |
| Aggregate | `core.aggregate` | Data | Gathers every item into one. | [aggregate.md](aggregate.md) |
| Split Out | `core.splitOut` | Data | Turns a list into one item per entry. | [split-out.md](split-out.md) |
| Summarize | `core.summarize` | Data | Groups items and works out counts, sums, averages and lists per group. | [summarize.md](summarize.md) |
| Date & Time | `core.dateTime` | Data | Gets, changes, formats and compares dates. | [date-time.md](date-time.md) |
| Crypto | `core.crypto` | Data | Hashes a value, signs it with an HMAC key, or generates a random value. | [crypto.md](crypto.md) |
| XML | `core.xml` | Data | Turns XML into JSON, or JSON into XML; entities and DTDs are refused. | [xml.md](xml.md) |
| HTML | `core.html` | Data | Extracts values by CSS selector, turns HTML into text, or turns items into an HTML table. | [html.md](html.md) |
| Markdown | `core.markdown` | Data | Turns Markdown into HTML, or HTML into Markdown. | [markdown.md](markdown.md) |
| JWT | `core.jwt` | Data | Signs, verifies or decodes a JSON Web Token with a JWT Key Credential. | [jwt.md](jwt.md) |
| TOTP | `core.totp` | Data | Makes or checks a time-based one-time password from a TOTP Secret Credential. | [totp.md](totp.md) |
| Code | `core.code` | Data | Runs JavaScript inside Core, or a script in any Action runtime; what it returns becomes items. | [code.md](code.md) |
| Read File | `core.readFile` | Files | Reads files from the workspace's Storage into items, by key or pattern. | [read-file.md](read-file.md) |
| Write File | `core.writeFile` | Files | Writes each item's file to the workspace's Storage, and adds a file reference. | [write-file.md](write-file.md) |
| Convert to File | `core.convertToFile` | Files | Turns items into a CSV, TSV, JSON, NDJSON, XLSX, text or base64 file. | [convert-to-file.md](convert-to-file.md) |
| File Transfer | `core.fileTransfer` | Files | Copies, moves or syncs files between File Sharing shares and File Connections, with filters and verification. | [file-transfer.md](file-transfer.md) |
| Extract from File | `core.extractFromFile` | Files | Reads each item's file into items: rows, entries, or its text or base64. | [extract-from-file.md](extract-from-file.md) |
| Compress | `core.compress` | Files | Puts items' files in ZIP archives, or gzips each file. | [compress.md](compress.md) |
| Decompress | `core.decompress` | Files | Unpacks ZIP, gzip, tar and tar.gz archives into files. | [decompress.md](decompress.md) |
| SFTP | `core.sftp` | Files | Lists, downloads, uploads, deletes and renames files on a host over SFTP, with an SSH Credential. | [sftp.md](sftp.md) |
| Secret Scan | `core.secretScan` | Files | Looks for passwords, keys and tokens in items' files, such as a repository's, and outputs where they are, never the secret. | [secret-scan.md](secret-scan.md) |
| HTTP Request | `core.http` | Core | Calls any HTTP API, with a Credential or none, and turns the response into items. | [http-request.md](http-request.md) |
| Database | `core.database` | Core | Runs SQL on a PostgreSQL, MySQL, MariaDB or SQL Server Connection Resource: a query with bound parameters, or a select, insert, update, upsert or delete. | [database.md](database.md) |
| Object Storage | `core.objectStorage` | Core | Lists, reads, writes, copies and deletes objects in an S3 bucket, and makes presigned URLs. | [object-storage.md](object-storage.md) |
| Send Email | `core.sendEmail` | Core | Sends an email for each item through an SMTP server Connection Resource. | [send-email.md](send-email.md) |
| SSH | `core.ssh` | Core | Runs a command on a host over SSH, without the WeManageIt agent, after an Approval unless the SSH Credential runs unattended. | [ssh.md](ssh.md) |
| Oracle Database | `core.oracle` | Core | Runs SQL or PL/SQL on an Oracle Database Connection Resource, with values bound as parameters. | [oracle-database.md](oracle-database.md) |
| MongoDB | `core.mongodb` | Core | Finds, inserts, updates and deletes documents in a MongoDB collection, and runs aggregation pipelines. | [mongodb.md](mongodb.md) |
| Redis | `core.redis` | Core | Gets, sets, deletes and increments keys of a Redis or Valkey server, lists keys by pattern, and publishes messages. | [redis.md](redis.md) |
| Kafka | `core.kafka` | Core | Sends each item as a record to a Kafka topic, with a key and headers. | [kafka.md](kafka.md) |
| RabbitMQ | `core.rabbitmq` | Core | Publishes each item as a message to a RabbitMQ or other AMQP 0-9-1 exchange, with publisher confirms. | [rabbitmq.md](rabbitmq.md) |
| MQTT | `core.mqtt` | Core | Publishes each item as a message to an MQTT topic, at QoS 0, 1 or 2. | [mqtt.md](mqtt.md) |
| Git | `core.git` | Core | Clones or pulls a repository, reads its files, or commits and pushes items' files, over HTTPS or SSH. | [git.md](git.md) |
| Run Action | `wmi.action` | WeManageIt | Runs an Action with inputs; an Action that makes changes asks for an Approval on every run. | [run-action.md](run-action.md) |
| Run Procedure | `wmi.procedure` | WeManageIt | Runs a Procedure and waits for it, after an Approval. | [run-procedure.md](run-procedure.md) |
| Create Proxmox Guest | `wmi.proxmox.guest` | WeManageIt | Plans and creates a Proxmox guest, internal only, after an Approval of that guest. | [create-proxmox-guest.md](create-proxmox-guest.md) |
| CrowdSec: Ban Address | `wmi.crowdsec.ban` | WeManageIt | Bans an address or range with CrowdSec for a while and with a reason, after an Approval. | [crowdsec-ban-address.md](crowdsec-ban-address.md) |
| Create Cloud Server | `wmi.cloud.create` | WeManageIt | Creates a server at a cloud provider with the agent on it, after an Approval of the server and its price. | [create-cloud-server.md](create-cloud-server.md) |
| Wait For Agent | `wmi.cloud.wait` | WeManageIt | Waits until the agent on a new cloud server has enrolled. | [wait-for-agent.md](wait-for-agent.md) |
| Destroy Cloud Server | `wmi.cloud.destroy` | WeManageIt | Destroys a server WeManageIt created, after an Approval. | [destroy-cloud-server.md](destroy-cloud-server.md) |
| Resize Cloud Server | `wmi.cloud.resize` | WeManageIt | Stops, resizes and starts a cloud server, after an Approval of the new price. | [resize-cloud-server.md](resize-cloud-server.md) |
| Snapshot Cloud Server | `wmi.cloud.snapshot` | WeManageIt | Takes a snapshot of a cloud server WeManageIt created. | [snapshot-cloud-server.md](snapshot-cloud-server.md) |
| Get Cloud Prices | `wmi.cloud.prices` | WeManageIt | Lists the sizes provider connections offer, cheapest first. | [get-cloud-prices.md](get-cloud-prices.md) |
| Report Cloud Capacity | `wmi.cloud.report` | WeManageIt | Tells Cloud how full a server is, what it earns, or how many orders wait for a pool. | [report-cloud-capacity.md](report-cloud-capacity.md) |
| Stack | `wmi.stack` | WeManageIt | Deploys, pulls, starts, stops or takes down a Stack after an Approval, or reads its status. | [stack.md](stack.md) |
| Stack or Container | `tenant.workload` | WeManageIt | Starts, stops, restarts, deploys or lists a tenant's Stacks and containers; inside a tenant only. | [stack-or-container.md](stack-or-container.md) |
| Run Command on Server | `wmi.server.command` | WeManageIt | Runs a one-line command on agent-managed Servers, after an Approval. | [run-command-on-server.md](run-command-on-server.md) |
| Incident | `wmi.incident` | WeManageIt | Creates, updates, moves along, reads or lists incidents. | [incident.md](incident.md) |
| Page On-Call | `wmi.page` | WeManageIt | Pages an escalation policy, whoever is on call, or a person, and opens the incident. | [page-on-call.md](page-on-call.md) |
| Work Issue | `wmi.work` | WeManageIt | Creates, updates, moves along, comments on, links, assigns, reads, searches or bulk-changes Work issues. | [work-issue.md](work-issue.md) |
| Send Alert | `wmi.alert` | WeManageIt | Sends an alert through the routing rules or to chosen Alerters, or resolves one it raised. | [send-alert.md](send-alert.md) |
| Wait for Approval | `core.approval` | WeManageIt | Waits for someone to approve, then puts the response on each item. | [approval.md](approval.md) |
| Start Runbook | `wmi.runbook` | WeManageIt | Starts a Runbook run for people to work through. | [start-runbook.md](start-runbook.md) |
| Check Change Calendar | `wmi.change.check` | WeManageIt | Sends each item to **allowed** or **blocked**, by the change calendar's decision. | [check-change-calendar.md](check-change-calendar.md) |
| Get Readiness | `wmi.readiness` | WeManageIt | Sends each item to **ready**, **notReady** or **unknown**, by a service's readiness score and level. | [get-readiness.md](get-readiness.md) |
| Get SLO Status | `wmi.slo` | WeManageIt | Sends each item to **enough**, **low** or **unknown**, by the error budget an SLO has left. | [get-slo-status.md](get-slo-status.md) |
| Query Observe | `wmi.observe.query` | WeManageIt | Queries Observe's metrics (PromQL) or logs (LogQL). | [query-observe.md](query-observe.md) |
| Write to Observe | `wmi.observe.write` | WeManageIt | Writes a metric sample or a log line to Observe, labelled with a Server the run may change. | [write-observe.md](write-observe.md) |
| Secret | `wmi.secret` | WeManageIt | Gives a secret's reference, never its value, or asks for a rotation by its policy. | [secret.md](secret.md) |
| Search Inventory | `wmi.inventory` | WeManageIt | Searches Inventory's assets, reads their relationships, or assesses an operation's impact. | [search-inventory.md](search-inventory.md) |
| Run Plan | `wmi.iac.plan` | WeManageIt | Starts an OpenTofu or Terraform plan of an infrastructure-as-code environment; never applies. | [run-plan.md](run-plan.md) |
| Run Playbook | `wmi.iac.playbook` | WeManageIt | Starts a check of an Ansible environment's playbook, optionally limited to hosts and tags; never runs it for real. | [run-playbook.md](run-playbook.md) |
| AI Agent | `ai.agent` | AI | Runs a model with tools (the nodes on its Tools handle), memory and a streamed reply, as text or JSON of a schema, within a token budget. | [ai-agent.md](ai-agent.md) |
| Document Loader | `ai.documentLoader` | AI | Turns text, Markdown, HTML, JSON or CSV in each item into documents. | [document-loader.md](document-loader.md) |
| Embeddings | `ai.embeddings` | AI | Turns each item's text into an embedding vector. | [embeddings.md](embeddings.md) |
| Generate Image | `ai.image` | AI | Makes pictures from a description, as files or in an S3 bucket. | [generate-image.md](generate-image.md) |
| Coding Agent | `ai.coder` | AI | Runs Claude Code, Codex CLI or an agent of your own on a task, in a container of a sandbox template, with a volume that keeps its files and session. | [coding-agent.md](coding-agent.md) |
| LLM Call | `ai.llm` | AI | Asks a model once for each item, for text or JSON of a schema. | [llm-call.md](llm-call.md) |
| MCP Client | `ai.mcp` | AI | Gives an AI Agent the tools of an MCP server, or of This WeManageIt. | [mcp-client.md](mcp-client.md) |
| Text Splitter | `ai.textSplitter` | AI | Cuts documents into overlapping chunks small enough to embed. | [text-splitter.md](text-splitter.md) |
| Vector Store Insert | `ai.vectorInsert` | AI | Embeds chunks and keeps them in a workspace vector store. | [vector-store-insert.md](vector-store-insert.md) |
| Vector Store Query | `ai.vectorQuery` | AI | Finds the chunks most like a query; an AI Agent's retriever as a tool. | [vector-store-query.md](vector-store-query.md) |

How the WeManageIt nodes act, and the Approval the infrastructure nodes ask for on every run, are in [WeManageIt Nodes](../FLOWS-WMI-NODES.md). Plugin Step (`plugin.step`) is described in [Plugins](../PLUGINS.md#flow-steps). Providers, keys and usage limits of the AI nodes are in [AI in Flows](../FLOWS-AI.md); vector stores and pgvector are in [Retrieval in Flows](../FLOWS-RAG.md).

## Reading These Pages

- **Parameters** lists each parameter by its label in the Builder, with its JSON name in brackets. Options are shown as the values the node stores, such as `combineByKey`.
- Any text parameter can hold `{{ }}` expressions. Most data nodes evaluate their parameters once per input item, so `{{ $json.x }}` reads the item being worked on. See [Expressions](../FLOWS.md#expressions).
- **Pairing** is how an output item records the input items it came from (`pairedItem`). Expressions such as `$("Node").item` follow it back.
- A node that no items reach is skipped, and so are the nodes after it, unless the node is a trigger.
- Every node outputs at most 10,000 items on each output; an item is at most 1 MiB.
- An item's **files** are under `binary`, by name, such as `{"data": {"id", "mimeType", "fileName", "size"}}`. Items hold only these references; the bytes are in the [binary data store](../FLOWS.md#binary-data). Nodes that take a file name it with **Binary property**, `data` unless set.

[Flows](../FLOWS.md)
