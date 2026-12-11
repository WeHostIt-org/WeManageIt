# Secret Scan

Secret Scan looks for passwords, keys and tokens in the files of its items, such as a GitOps repository's files read by the [Git](git.md) node. Use it to check a repository before a deployment step, or on a schedule, and to send what it finds to an alert or a Case.

It uses the same detector as the [secret scanner](../SECRET-SCANNING.md) that reads Observe's logs: private keys, cloud and Git hosting keys, chat and payment tokens, JWTs, bearer and basic authorization, passwords in addresses and on command lines, values given to secret-looking names (such as `DB_PASSWORD=`), and long random-looking strings. Placeholders such as `${DB_PASSWORD}`, `<your key>` and `changeme` are not reported.

The node reads only the run's own files. It never fetches, runs or changes anything, and it never outputs a secret: only where it is, its kind and the line with the secret masked.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Binary property (`binaryProperty`) | The name of the item's file to scan, under `binary`. | `data` |
| Output (`output`) | `findings`: one item per secret found. `summary`: one item that counts them. | `findings` |
| Ignore paths (`ignore`) | Comma-separated patterns of paths to skip, such as `*.lock, test/*, docs/*`. A pattern is matched against the item's `path` and its file name; `dir/*` skips everything under `dir/`. | none |
| Fail when found (`failWhenFound`) | Stop the run with an error that names up to five files when a secret is found. | off |

## Input and Output

- **Inputs:** `main`: items with a file, such as the Git node's **Read Files** output. The item's `path` and `commit` are used when present; otherwise the file's name.
- **Outputs:** `main`.
  - With `findings`: `{path, line, kind, kindLabel, excerpt, commit}` per secret, paired with the file's item. `excerpt` is the line with every secret masked, such as `DB_PASSWORD=[redacted]`. No secrets gives no items.
  - With `summary`: one item `{found, files, filesWithSecrets, skipped, binary, byKind, truncated}`.

## Example

A schedule runs **Git** (Read Files, paths such as `*.env, *.yaml, config/*`), then **Secret Scan** (`ignore` `*.lock`), then [Send Alert](send-alert.md) with the title `{{ $json.kindLabel }} in {{ $json.path }}:{{ $json.line }}`. When nothing is found, Secret Scan outputs no items and no alert is sent.

To stop a deployment that would ship a secret, put **Secret Scan** with **Fail when found** on before the [Stack](stack.md) step. The run stops with the error, and the Flow's error handling reports it like any failed step.

## Limits and Errors

- At most 2,000 files in one step, 64 MiB in all, and 60 seconds; past them the step fails and says so. Read fewer files at a time.
- Files over 2 MiB are skipped and counted in `skipped`. Files with a NUL byte in their first 8,000 bytes are taken as binary, skipped and counted in `binary`.
- At most 1,000 findings are output; `summary` still counts them all and sets `truncated`.
- An item without the named file fails the step with the files it has.
- Detection is by pattern and entropy, so it can miss a secret in an unusual format and can report a random value that is not one. Rotate a real secret that was committed: removing it from the latest commit leaves it in the history.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
