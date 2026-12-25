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

Core looks at every column of the types `text`, `varchar`, `json`, `jsonb`, arrays of `text` and `jsonb`, and `bytea`,
so what add-ons and plugins sealed moves as well. A column of any other type is not looked at: an add-on must not keep a
sealed value in one. In a `bytea` column only a value that begins like a sealed text is read, up to 32 MiB; the report
names the table of a longer one. Also moved are
workspace keys that a secrets backend wraps, which needs that backend to answer, and the active Core's stored Action
codebases.

The report names tables in which text looks sealed but is not Core's. It is left as it is.

Before anything moves, Core waits until no database transaction from before the change of keys is open, because it could
still write a value sealed with the old key. When one stays open, nothing moves and the page says so. Core tries again by
itself. Look for a transaction that never ends on the database server, also one of another database there.

What is encrypted, signed or hashed with a key that Core derives from the master key moves too:

| What | How |
| --- | --- |
| Session recordings | Every chunk is encrypted again and its chain is made again. An audit entry `remote.recording.rekey` ties the new chain to the old one |
| Files of Flow runs, on disk or in S3 | Encrypted again and stored under a new name. The old bytes are deleted |
| Recovery plans and run records | Signed again |
| The search index of scripts and outputs, and the fingerprints of secrets | Made again |
| The audit trail | A new segment, see below |

While secrets move, Core reads these with either key. A file or recording that was damaged or changed before does not
become valid by moving: it stays as it is, and its check still says so. If the S3 storage does not answer, the report
says so and the commit has to wait.

After the commit Core accepts nothing that was made with the old key. Whoever has it and can write to the database cannot
put a value, a signature or a recording there that Core takes for its own.

### The audit trail

Audit entries are not rewritten. The commit seals everything up to that moment with the old key, checks the chain, and
closes this segment with a link that names its last entry and digest, whether the chain was intact, and both public keys.
Both keys sign the link, and the new key protects it. New entries are sealed with the new key. **Verify Chain** checks all
segments and the links between them.

What a holder of the old key could still forge: **nothing after the link, and nothing before it that Verify Chain would
not find**, because the link fixes the digest the old segment ends with. Anything they changed before the commit is not
undone by it. Compare with heads you [exported](AUDIT.md) if you fear that.

The signing key for exported heads changes as well. The link is forwarded to every destination as an `audit.head` entry
with the old and the new public key.

### What does not move

The page lists this before you start:

- **Links to unsubscribe in e-mails that were sent.** Core cannot change them, and they have to go on working. Whoever has
  an old key could make such a link and unsubscribe somebody. Nothing else accepts an old key.
- **Infrastructure plans waiting for an apply, and CrowdSec plans.** They are refused after the commit. Make them again.
- **Backups and copies made earlier** open with the old key.

The first master key also stays in the database, sealed with the current one, as the inner layer of values that are bound
to their place. Those have the current key as an outer layer, and Core refuses one without it, so the first key alone
opens and forges none.
## Interruptions and recovery

A replacement can be interrupted at any moment, by a crash, a restart or a lost database connection. **Start Core again
and it goes on where it was.** Both keys are on disk until the commit is complete, and a value is always under one of
them.

| What you see | What to do |
| --- | --- |
| Core stopped while it was moving secrets, or going back | Start it. It continues by itself, and the page shows the progress |
| Core stopped during the commit | Start it. The database decides which key is in use; Core puts it into `master.key` if that had not happened |
| "Some values came back under the old key" at the commit | Something wrote back a value it had read before. Core moves it. Commit again when the state is **Verified** |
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
