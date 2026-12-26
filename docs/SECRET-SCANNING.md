# Secret Scanning

**Security & Access → Secret Scanning** finds passwords, keys and tokens that end up in logs, such as a database
password printed at start-up or a token in a request line, and tells the owner so it can be rotated. It can also mask
secrets in log lines before Observe stores them, and a [Flows step](flow-nodes/secret-scan.md) scans repositories.
The scanner is **off** by default, and it never keeps or shows a secret: only its kind, where it was seen, when, how
often, and the line with every secret masked.

## How it relates to the other pages

- **[Observe](OBSERVABILITY.md)** keeps the logs. The agent's own log collection already masks secrets on the Server
  before lines leave it (per Server, in Observe's agent settings). Secret Scanning finds what still gets through:
  lines from OTLP, syslog and other senders, settings where masking was turned off, and formats the agent did not
  recognise.
- **[Alerts](ALERTS.md)** and notification routing carry the **Secret seen in logs** alert to the owner, through the
  routing rules as for any alert.
- **[Detections](DETECTIONS.md)** rules over logs see the same lines. A secret finding is not a detection hit: it
  stays open until someone marks it resolved, however long ago the line was written.
- **[Cases](CASES.md)** can take the alert as evidence when a leak needs an investigation.
- **[Flows](FLOWS.md)**: the **Secret Scan** step looks for secrets in a GitOps repository's files read by the Git
  step, with the same detector.
- **[Security Reports](SECURITY-REPORTS.md)** count new and open findings.

## What is found

| Kind | Examples |
| --- | --- |
| Private key | PEM and OpenSSH private key blocks |
| Cloud access key | Cloud provider access key IDs and keys |
| Git hosting token | Personal access, OAuth and deploy tokens of Git hosts |
| Chat token or webhook | Chat bot tokens and incoming webhook addresses |
| Payment key | Live secret and restricted payment API keys |
| API key | Well-known API key formats |
| JSON Web Token | Signed tokens with a header, payload and signature |
| Bearer token, Basic authorization | `Authorization:` headers |
| Password in an address | `scheme://user:password@host` |
| Password or secret value | Values given to names such as `password`, `secret`, `token`, `api_key`, and `-p` or `--password` on command lines |
| Random-looking string | Long strings of mixed letters and digits with high entropy |
| WeManageIt token | WeManageIt's own API and agent tokens |
| Secret from the inventory | A value kept in [Secrets](SECRETS.md), when **Look for Secrets From the Inventory** is on |

Detection is by pattern and entropy. Placeholders and references are not reported: `${DB_PASSWORD}`, `$SECRET`,
`<your key>`, `{{ .token }}`, `changeme`, `xxxx` and the like. Hashes, container IDs and UUIDs are not taken for
secrets. A random value that is not a secret can still be reported; mark it a false positive.

## Turning it on

Administrators open **Settings**:

- **Scan Observe's Logs**: every minute, the lines that arrived since the last scan (up to 50,000 a scan; a backlog is
  read over the next scans) are checked. The first scan reads the last hour.
- **Look for Secrets From the Inventory**: the same scan looks for the values in Shared Configuration, whatever they look
  like, also when the option above is off. It is off by default. See [below](#secrets-from-the-inventory).
- **Mask Secrets as Logs Arrive**: see below.
- **Alerts a Day**: new findings raise at most this many alerts in 24 hours (20 by default, 0 to 200). Findings past
  it are still recorded, and the page says the cap was reached.

Each scan records at most 500 findings and takes at most 30 seconds.

## Findings

A finding is one secret on one Server: the same secret seen again adds to its count and last sighting, recognised by
a keyed fingerprint: 96 bits of HMAC-SHA-256 under a key Core makes for the installation. The key is kept sealed
with Core's master key, like other stored secrets, and is never shown, logged, audited or exported; without it a
fingerprint cannot be used to guess a short password offline. A key an earlier version kept unsealed is sealed the
first time it is read, so existing fingerprints still match. The list shows each finding's kind, Server and origin
(its container, unit, service or file), the masked line, when it was seen and how often, and its status. Every secret
is replaced as a whole, so no character of it stays visible, and credentials elsewhere in the line are masked too. The
line is masked before it is cut to about 400 characters around the secret, so a cut never leaves part of a secret
readable.

- **Resolved** means the secret was rotated. If the same secret is seen again, the finding opens again and raises a
  new alert.
- **False Positive** stops its alerts; sightings are still counted.
- **Open Again** reopens a finding.

Marking findings needs an operator, the **Detection rules** or **Security analysis** right, or an administrator, and
write access to the finding's Server; findings of no Server are marked by administrators. Every change is audited (`secrets.finding.status`) and resolves the finding's
alert. Notes are at most 500 characters, with credentials in them masked.

## Secrets from the inventory

A pattern does not recognise every secret: a passphrase of plain words looks like text. Core knows the values it keeps
itself, so it can look for exactly those, as they are and as programs write them in JSON, YAML, shells, addresses and
Base64. The values are in memory during the scan and are not written anywhere.

- The finding says **Secret from the inventory**, with the masked line. The mask goes to the end of the word the value is
  in. When only one line of a longer value was recognised, such as a private key, nothing of the line is shown. It does not name the secret, because more people
  read this page than the inventory. Administrators see the name under **Secrets → Exposure**, for 30 days after it was last
  seen, or as many as **List Values Seen in Logs For** says in Secrets' settings.
- Values under 16 characters and weak ones are not looked for. Otherwise somebody could write guesses to a log and learn
  which one is right. Secrets that are references to a backend are not looked for either, because Core does not keep
  their values.
- Only new lines are read, not the logs from before you turned it on.
- A value that masking at ingest took out of the line is still recognised. One that the agent masked on the Server is not.

## Alerts

A new finding raises **Secret seen in logs** (`security_secret_leak`): critical for private keys, cloud, Git hosting,
payment, API and WeManageIt keys and secrets from the inventory, warning for the rest. The alert names the kind, the Server and where the line came
from; it never holds the line or the secret. It resolves when the finding is marked resolved or a false positive.

## Masking at ingest

With **Mask Secrets as Logs Arrive** on, Core masks what looks like a secret in every log line, and its attributes,
before Observe stores it, whatever sent it. A masked secret is written as `[redacted:<kind>:<fingerprint>]`, so the
scanner still records a finding for it without ever seeing the value; the scanner never reads such a marker as a
secret of its own. Lines stored before it was turned on are not changed. Lines over 64 KiB are checked in overlapping 64 KiB windows, with no limit on how many secrets one line holds, so a secret at the edge of a window is still found.

## Who sees what

Anyone signed in may open the page and sees the findings of the Servers they may read. Findings of no Server are for
administrators. Settings are for administrators.

## Retention

Open findings are kept until they are resolved. Resolved findings and false positives are removed as long after their
last change as security events are kept, or after the period chosen under Detections'
[Retention](DETECTIONS.md#retention) tab. Addresses in a finding's line are truncated to their network after the full-address period (30
days by default), as everywhere addresses are stored.

## API

| Method | Path | What it does |
| --- | --- | --- |
| `GET` | `/api/secret-scanning` | Overview: counts, kinds and the last scan |
| `GET` | `/api/secret-scanning/findings` | List findings (`status`, `kind`, `server`, `limit`, `before`) |
| `POST` | `/api/secret-scanning/findings/{id}/status` | Mark a finding |
| `GET`, `PUT` | `/api/secret-scanning/settings` | Read or save the settings (administrators) |

## Editions

Secret Scanning is in the full WeManageIt and in [WeSecureIt](WESECUREIT.md). It needs Observe's logs: WeSecureIt runs
no Observe, so there the page says the scanner is not available, and findings kept before a change of edition stay
readable. The Flows step is in every edition with Flows.
