# Postgres Trigger

Postgres Trigger starts its Flow for each `NOTIFY` on PostgreSQL channels. It runs `LISTEN` on a `postgresql` Connection Resource, the same resource the [Database](database.md) node uses. It is a [listener trigger](../FLOWS.md#listener-triggers): once the Flow is saved, Core keeps the connection open.

PostgreSQL sends a notification when something runs `NOTIFY channel, 'payload'` or `pg_notify('channel', 'payload')`: your application, or a trigger on a table (see [Examples](#examples)). To stream every row change of a table without writing triggers, use a PostgreSQL [event trigger](../TRIGGERS.md#postgresql), which reads logical replication.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Database (slot `credential`) | Required. A `postgresql` Connection Resource you may use. | none |
| Channels (`channels`) | Required. Up to 50 channels to `LISTEN` on: letters, digits, `_`, `$`, `.` and `-`, starting with a letter or `_`, up to 63 characters. Names are quoted, so case matters: `NOTIFY Orders` notifies `orders`, `NOTIFY "Orders"` notifies `Orders`. | none |
| Parse JSON (`parseJSON`) | Read payloads that hold JSON, such as `row_to_json(NEW)`, as JSON. | on |

## Input and Output

- **Inputs:** none.
- **Outputs:** `main`, with one item for each notification: `{"channel", "payload", "pid"}`, where `pid` is the server process that sent it. PostgreSQL limits a payload to 8,000 bytes.

A test run from the Builder does not wait for a notification: it gives one empty item. Pin a sample notification on the trigger to test the nodes after it.

## Delivery

PostgreSQL delivers a notification only to sessions listening when its transaction commits, and in commit order. A notification sent while the trigger is not connected, such as while it reconnects or Core restarts, is not delivered. While all of the Flow's run slots are taken the trigger waits, and the server keeps the notifications that arrive meanwhile in its notification queue (8 GB by default). For changes that must never be missed, write them to a table and have the Flow read it, or use the logical replication [event trigger](../TRIGGERS.md#postgresql).

## Credentials, Permissions and Audit

- The listener connects as whoever last saved the Flow, who needs **use** access to the resource and run access to the Flow, with the resource's TLS mode and, when it has one, its AWS IAM or Entra ID sign-in. Each connection's use of the resource is audited once, as `credential.use`, and each run it starts writes `flow.run.start`.
- Core dials the server through its egress guard: cloud metadata addresses are always refused, and private, loopback and link-local addresses unless an instance administrator saved the resource or allowed the host in **Settings → Flows**.
- The connection shows as `WeManageIt Flows` in `pg_stat_activity`. The resource's password, connection string and access tokens are hidden, and never reach items or expressions.

## Limits and Errors

- At least one channel and at most 50, with names as above.
- After 45 seconds without a notification the trigger checks that the server still answers; a connection that fails is opened again after a pause that doubles from one second to five minutes. The trigger starts at most 20 runs a second. Its state is at `GET /api/flows/{id}/nodes/{node}/listener`.

## Examples

**A row trigger.** Create a function and trigger on the table, then set **Channels** to `orders_changed`:

```sql
CREATE FUNCTION notify_orders() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM pg_notify('orders_changed', json_build_object('op', TG_OP, 'row', row_to_json(COALESCE(NEW, OLD)))::text);
  RETURN NULL;
END $$;
CREATE TRIGGER orders_changed AFTER INSERT OR UPDATE OR DELETE ON orders
  FOR EACH ROW EXECUTE FUNCTION notify_orders();
```

Each item is then `{"channel": "orders_changed", "payload": {"op": "INSERT", "row": {…}}, "pid": …}`. Keep payloads under 8,000 bytes: send the row's key and read the row with a Database node when rows are large.

---

[Flow Nodes](README.md) · [Database](database.md) · [Listener Triggers](../FLOWS.md#listener-triggers)
