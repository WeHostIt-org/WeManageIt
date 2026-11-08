# Redis

Redis reads and writes keys of a Redis or Valkey server, lists keys by pattern, and publishes messages to a channel. Use it for caches, counters, locks and short-lived state shared with other systems. To start a Flow when a message is published, use [Redis Trigger](redis-trigger.md).

The server is a Connection Resource of the workspace, of type `redis` (host, port, user, password, database and TLS). Pick it in the node's **Redis** slot. See [Connection Resources](../AUTOMATION-RESOURCES.md).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Redis (slot `credential`) | Required. A `redis` Connection Resource you may use. | none |
| Operation (`operation`) | `get`, `set`, `delete`, `incr` (Increment), `keys` (List Keys) or `publish`. | `get` |
| Key (`key`) | With `get`, `set`, `delete` and `incr`: the key, such as `{{ $json.id }}`. | none |
| Value (`value`) | With `set`: text is stored as it is, other values as JSON, and `{"base64": "…"}` as its bytes. | none |
| Expire after (seconds) (`expire`) | With `set`: the key's time to live. With `incr`: set when the increment creates the key. Empty or `0` keeps the key until it is deleted. | none |
| Set (`condition`) | With `set`: `always`, `notExists` (only if the key is new) or `exists` (only if it exists). | `always` |
| Increment by (`by`) | With `incr`: a whole number; negative counts down. | `1` |
| Put the value in (`field`) | With `get`: the item field the value goes into, such as `cache.user`. | `value` |
| Parse JSON (`parseJSON`) | With `get` and `keys`: read values that hold JSON as JSON, rather than as text. | on |
| Pattern (`pattern`) | With `keys`: the keys to list, with `*` and `?` wildcards, such as `session:*`. | `*` |
| Include values (`withValues`) | With `keys`: read each key's value too. | off |
| Limit (`limit`) | With `keys`: the most keys for each item, 1 to 10,000. | `1000` |
| Channel (`channel`) | With `publish`: the channel to publish to. | none |
| Message (`message`) | With `publish`: text is sent as it is, other values as JSON. Empty sends the item as JSON. | none |
| Timeout (seconds) (`timeout`) | For the whole node run, 1 to 300. | `30` |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`.

The node runs its operation once for each input item, on one connection.

| Operation | Items |
|---|---|
| Get | The input item, with the value under **Put the value in**: `null` when the key does not exist. |
| Set | `{"key", "set"}`: `set` is `false` when **Set** kept the key as it was. |
| Delete | `{"key", "deleted"}`: how many keys were deleted, `0` or `1`. |
| Increment | `{"key", "value"}`: the value after the increment. |
| List Keys | One item per key, `{"key"}`, sorted, with `value` when **Include values** is on. |
| Publish | `{"channel", "receivers"}`: how many subscribers got the message. |

Items pair with the input item they came from. A value that is not UTF-8 text comes back as `{"base64": "…"}`.

List Keys walks the keys with `SCAN`, which does not hold up the server as `KEYS` would; keys added or removed while it runs may or may not be listed.

## Credentials, Permissions and Audit

- Core opens the resource for the run as whoever the run acts as (see [Who a Run Acts As](../FLOWS.md#who-a-run-acts-as)), who needs **use** access to it.
- It signs in with the resource's user and password (`AUTH user password`, or `AUTH password` without a user), selects its database, and connects over TLS 1.2 or later when **TLS** is on.
- Core dials the server through its egress guard: cloud metadata addresses are always refused, and private, loopback and link-local addresses unless an instance administrator saved the resource or allowed the host in **Settings → Flows**.
- The resource's password is hidden in the run's records and output, and never reaches items or expressions.
- Each node run's use of the resource is audited once, as `credential.use`. Set, Delete, Increment and Publish also write `flow.node.redis.<operation>`, with the resource and how many commands wrote.
- [Evaluations](../FLOW-EVALUATIONS.md) never run the node: it reaches a server outside WeManageIt.

## Examples

**A cache.** **Operation** `get`, **Key** `user:{{ $json.id }}`, **Put the value in** `cached`. An If on `{{ $json.cached === null }}` fetches and stores the misses with a `set` that expires after `300` seconds.

**A lock.** **Operation** `set`, **Key** `lock:{{ $json.job }}`, **Value** `{{ $execution.id }}`, **Set** `notExists`, **Expire after** `60`. The item's `set` says whether this run took the lock.

**A counter.** **Operation** `incr`, **Key** `signups:{{ $now.toFormat("yyyy-MM-dd") }}`, **Expire after** `172800`.

---

[Flow Nodes](README.md) · [Redis Trigger](redis-trigger.md) · [Flows](../FLOWS.md)
