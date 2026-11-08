# MongoDB

MongoDB finds, inserts, updates and deletes documents in a collection, and runs aggregation pipelines. Documents become items.

The database is a Connection Resource of the workspace, of type `mongodb`: its connection string (`mongodb://` or `mongodb+srv://`) and, optionally, the database. Pick it in the node's **MongoDB** slot. See [Connection Resources](../AUTOMATION-RESOURCES.md).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| MongoDB (slot `credential`) | Required. A `mongodb` Connection Resource you may use. | none |
| Operation (`operation`) | `find`, `insert`, `update`, `delete` or `aggregate`. | `find` |
| Database (`database`) | The database. Empty uses the resource's **Database**, or else the one its connection string names. | none |
| Collection (`collection`) | Required. The collection. | none |
| Filter (`filter`) | With `find`, `update` and `delete`: which documents, as Extended JSON. Empty matches every document; Delete needs one. | none |
| Fields (`projection`) | With `find`: the fields to return, such as `{"name": 1, "_id": 0}`. | none |
| Sort (`sort`) | With `find`: such as `{"created": -1}`. | none |
| Skip (`skip`) | With `find`: documents to skip first. | none |
| Limit (`limit`) | With `find`: the most documents for each item, 1 to 10,000. | `100` |
| Fields to insert (`fields`) | With `insert`: the item fields to insert. Empty inserts every field. | none |
| Update (`update`) | With `update`: the change, with update operators such as `{"$set": {…}}`, or an update pipeline (a list). | none |
| Every matching document (`many`) | With `update` and `delete`: change every document the filter matches. Off changes only the first. | off |
| Insert when nothing matches (`upsert`) | With `update`: insert a document when the filter matches none. | off |
| Pipeline (`pipeline`) | With `aggregate`: a list of stages, such as `[{"$match": {…}}, {"$group": {…}}]`. | none |
| Timeout (seconds) (`timeout`) | For the whole node run, 1 to 300. | `30` |

**Filter**, **Fields**, **Sort**, **Update** and **Pipeline** are [Extended JSON](https://www.mongodb.com/docs/manual/reference/mongodb-extended-json/) and may hold expressions, such as `{"_id": {"$oid": "{{ $json.id }}"}}`. An expression may also give the whole value as an object or list. `{"$oid": …}` is an ObjectId and `{"$date": …}` a date; plain strings stay strings, so an `_id` that is an ObjectId must be given as `{"$oid": …}`.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`.

The node runs its operation once for each input item, on one connection.

| Operation | Items |
|---|---|
| Find, Aggregate | Each document, one item per document. |
| Insert | `{"insertedId"}` for each item. Items are inserted 100 to a request, in order; an item's own Extended JSON, such as `{"$date": …}`, is stored as its BSON type. |
| Update | `{"matched", "modified"}` for each item, with `upsertedId` when it inserted one. |
| Delete | `{"deleted"}` for each item. |

Items pair with the input item they came from. Documents come back as plain JSON: ObjectIds as their 24-character hex, dates in ISO form (UTC), decimals as text, and binary data as base64. Timestamps, regular expressions and other special types keep their Extended JSON form. A node run's documents are at most 16 MiB in all.

## Credentials, Permissions and Audit

- Core opens the resource for the run as whoever the run acts as (see [Who a Run Acts As](../FLOWS.md#who-a-run-acts-as)), who needs **use** access to it. It connects with the connection string's options: its sign-in, TLS (`tls=true`, or always with `mongodb+srv://`), replica set and read preference. TLS uses 1.2 or later.
- Core dials every server through its egress guard: cloud metadata addresses are always refused, and private, loopback and link-local addresses unless an instance administrator saved the resource, or every host in the connection string is allowed in **Settings → Flows**.
- The connection string and its password are hidden in the run's records and output, and never reach items or expressions. The connection shows as `WeManageIt Flows` in the server's logs.
- Each node run's use of the resource is audited once, as `credential.use`. Insert, Update, Delete, and an Aggregate whose pipeline has an `$out` or `$merge` stage, also write `flow.node.mongodb.<operation>`, with the collection and the documents inserted, matched, modified, upserted and deleted.
- [Evaluations](../FLOW-EVALUATIONS.md) never run the node: it reaches a server outside WeManageIt.

## Examples

**Open tickets of a team.** **Operation** `find`, **Collection** `tickets`, **Filter** `{"team": "{{ $json.team }}", "status": "open"}`, **Sort** `{"opened": 1}`, **Limit** `50`.

**Keep a collection in step.** **Operation** `update`, **Filter** `{"_id": "{{ $json.hostname }}"}`, **Update** `{"$set": {{ JSON.stringify({ip: $json.ip, seen: $now.toISO()}) }} }`, **Insert when nothing matches** on.

**Count by state.** **Operation** `aggregate`, **Pipeline** `[{"$group": {"_id": "$state", "n": {"$sum": 1}}}, {"$sort": {"n": -1}}]`.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
