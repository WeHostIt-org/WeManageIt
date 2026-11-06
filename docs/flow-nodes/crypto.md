# Crypto

Crypto hashes a value, signs it with an HMAC key, or generates a random value, and writes the result onto each item. Use it to check or make signatures, fingerprint content, or make IDs and one-time codes.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Action (`action`) | `hash`, `hmac` or `generate`. | `hash` |
| Value (`value`) | With `hash` and `hmac`: the text to hash or sign, such as `{{ $json.body }}`. Numbers are written plainly, objects and lists as JSON. | none |
| Algorithm (`algorithm`) | With `hash` and `hmac`: `md5`, `sha1`, `sha256`, `sha384`, `sha512`, `sha3-256` or `sha3-512`. | `sha256` |
| Key (`key`) | With `hmac`: the HMAC key. | none |
| Encoding (`encoding`) | With `hash` and `hmac`: `hex`, `base64`, or `base64url` (URL-safe, without padding). | `hex` |
| Generate (`generate`) | With `generate`: `uuid` (version 4), `uuidv7`, `hex`, `base64` or `numeric`. | `uuid` |
| Length (`length`) | With `hex` and `base64`: random bytes, 1 to 1024. With `numeric`: digits, 1 to 1024. | `32` |
| Output field (`outputField`) | Where the result goes; a dotted path sets a nested field. | `data` |

### The HMAC Key

Credentials never give their secrets to nodes, so the key is a parameter of the node. It is hidden in the run's records and output (keys of 4 characters or more), but it is saved with the Flow's definition, where anyone who can read the Flow can read it. It can also come from an expression, such as a field of the item. `$secrets` is not available to expressions.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: each input item with the result added as text, paired with it. With `generate`, each item gets its own value.

`hex` with a length of 32 gives 64 characters; `base64` with 32 bytes gives 44 characters, with padding.

## Examples

Item `{"body": "hello"}`:

| Settings | Result |
|---|---|
| `hash`, `sha256`, `hex`, value `{{ $json.body }}` | `"data": "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"` |
| `hash`, `md5`, `base64`, output field `h` | `"h": "XUFAKrxLKna5cZ2REBfFkg=="` |
| `hmac`, `sha256`, key `<hmac key>` | `"data": "<hex HMAC-SHA256 of hello>"` |
| `generate`, `numeric`, length `6` | `"data": "402913"` (random) |

To give each customer a stable fingerprint, hash `{{ $json.email.trim().toLowerCase() }}` with `sha256` into the output field `fingerprint`, then use [Remove Duplicates](remove-duplicates.md) on `fingerprint`.

## Limits and Errors

- **Length** is 1 to 1024.
- `hmac` needs a key.
- The node hashes and signs text only, not an item's files under `binary`. A file's text can be read first with [Extract from File](extract-from-file.md) (**Format** `text`), which suits text files only.
- A [Webhook](webhook.md) item holds a JSON body parsed, not the bytes that were sent. Writing it back as **Value** gives JSON with its fields sorted, which may not match what the sender signed. To accept signed requests, prefer the Webhook node's `signature` authentication.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
