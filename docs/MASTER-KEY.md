# The master key

Every secret Core stores in its database is sealed with one key, the master key. It is 32 bytes in `DATA_DIR/master.key`,
or in the file that `MASTER_KEY_FILE` names. A database without its master key is useless, to an attacker and to you:
**back the key up apart from the database** ([Backups](BACKUPS.md)).

**Secrets → Master Key** replaces the key while Core keeps running. Do that when somebody who could read Core's data
directory leaves, when a copy of the key may have leaked, or as often as your rules ask.

The page and the API name a key by its ID, 16 characters worked out from the key. The ID is not secret. The key itself is
never shown, logged, audited or stored in the database.

## Replace the key

Every step needs an administrator in their own right, a sign-in within the last minutes and a written reason. Where a
[second administrator](SECRETS.md#require-a-second-administrator) is required for reveals, starting and committing also
wait for one under [Approvals](APPROVALS.md).

| Step | What happens | Can be undone |
| --- | --- | --- |
| 1. **Prepare a New Key** | Core writes the new key to `DATA_DIR/master.key.next`. Nothing is sealed with it | Yes, at once |
| 2. Back up `DATA_DIR` | Both keys are in the backup now | |
| 3. **Start Moving Secrets** | New values are sealed with the new key. Core reads every table and moves the values under the old key | Yes, everything is moved back |
| 4. Read the **Verification Report** | A complete read of the database found no value left under the old key | Yes |
| 5. **Commit the New Key** | The new key becomes the master key, and `master.key` gets it | No. Replace it again instead |

Nothing stops while values are moved, and pages, deployments and sign-ins work throughout. Moving takes a few minutes for
a large database.

**Several Cores.** Step 3 is refused until every running Core has the new key. Copy `master.key.next` from the data
directory of the Core that made it into the data directory of the others; each reads it within seconds. After the commit
each Core replaces its own `master.key`. Update every Core to the same version first.

**`MASTER_KEY_FILE`.** Core never writes to that file. After the commit the page asks you to copy
`DATA_DIR/master.key.next` over it. Until you do, Core uses both files, also after a restart, and no other replacement can
begin.

## What moves

Core looks at every text, JSON and binary column, so what add-ons and plugins sealed moves as well. Also moved are
workspace keys that a secrets backend wraps, which needs that backend to answer, and the active Core's stored Action
codebases.

The report names tables in which text looks sealed but is not Core's. It is left as it is.

Some things stay with the installation's **first** master key, which Core then keeps in the database, sealed with the
current one:

- the inner layer of values that are bound to their place. They get the new master key as an outer layer, so the first key
  alone opens none of them;
- the signatures of the audit chain and of session recordings, Flow binaries and the hashes of the blind search index.
  Whoever has an old master key **and** can write to the database could forge those signatures. Export audit heads to a
  place outside Core ([Audit trail](AUDIT.md)) if that matters to you.

## Interruptions and recovery

A replacement can be interrupted at any moment, by a crash, a restart or a lost database connection. **Start Core again
and it goes on where it was.** Both keys are on disk until the commit is complete, and a value is always under one of
them.

| What you see | What to do |
| --- | --- |
| Core stopped while it was moving secrets, or going back | Start it. It continues by itself, and the page shows the progress |
| Core stopped during the commit | Start it. The database decides which key is in use; Core puts it into `master.key` if that had not happened |
| "Some values could not be moved" | Rows were locked, or a wrapping backend did not answer. Core tries again. The report names the tables. Go back if it does not end |
| `master.key` is lost during a replacement | Start Core with `master.key.next`. It writes `master.key` again |
| `master.key.next` is lost during a replacement, and Core still runs | Nothing. Core writes it again from memory |
| `master.key.next` is lost and Core does not run | Restore it from the backup of step 2 |
| Core does not start: "Core does not have the master key … that this database's secrets need" | See below |

### Core does not have the key the database needs

The message names the key's ID. Core changes nothing in this state.

1. Stop every Core.
2. Find the file with that key: `master.key` or `master.key.next` in a backup of a Core's data directory, or on another
   Core.
3. Copy it to `DATA_DIR/master.key`, or over the file `MASTER_KEY_FILE` names. Only Core's user may read it (`chmod 600`).
4. Start one Core. If the ID is still not the one it needs, the message says so again: try the next file.
5. Start the others.

### Restore an older database backup

A database backup needs the master key that was in use when it was made. Restore it together with the `master.key` of the
same time. **Keep an old key for as long as you keep database backups from before the commit**, apart from them, and
delete it afterwards. A backup made during a replacement opens with either key file of that time until the commit, so
keep both.

After restoring an older backup you are back on the old key. Replace it again.

## Audit

`secret.master_key.prepare`, `.start`, `.commit` and `.revert`, with the key IDs, who, the reason and the approver;
`.start.request` and `.commit.request` while they wait; `.reverted` when everything is back. A step that failed is recorded as
one.

## In the API

`GET /api/secrets/master-key` and `POST /api/secrets/master-key/prepare`, `/start`, `/commit` and `/revert`, each with a
`reason`. See the [API reference](API.md).
