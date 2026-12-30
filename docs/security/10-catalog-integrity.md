# Security 10: plugin catalog integrity

Fixes for audit findings M2 (catalog rollback, freeze and channel binding), M3 (signing key exposure in the plugin repository's CI) and M4 (read tokens leaking across redirects), plus the catalog key rotation item.

## What changed in Core

### Signed freshness: channel, serial and expiry

A catalog index (`pluginkit.Index`) now carries three signed fields:

| Field | Meaning |
| --- | --- |
| `channel` | The channel the index was published for, such as `v2`. |
| `serial` | A number that grows with every publication. `wmi plugin index` and the official CI use the publication time in Unix seconds. |
| `expires` | When the index stops being trusted (RFC 3339). It defaults to 30 days after publication. |

An index has all three or none. Core checks them every time it reads a catalog:

- **Staleness.** Core reads every catalog again every six hours, whoever added it, and again about an hour after a failure. A read that fails keeps the last verified index until it expires.
- **Rollback.** Core stores the highest serial it accepted per catalog (`plugin_catalogs.serial`) and refuses a lower one. The check is repeated in the `UPDATE`, so two refreshes running at the same time cannot let an older index in.
- **Channel.** The channel of the first index that names one is pinned (`plugin_catalogs.channel`), and any other channel is refused. When the official catalog is read from its built-in address, its index must name `v2`.
- **Freeze.** An expired index is refused when it is fetched. If an index Core already holds expires, its plugins are no longer offered and the Marketplace says why. Its plugin IDs stay reserved, so an expired official catalog cannot be used to take over an official ID.

### Transition for older indexes

Indexes without these fields are **legacy** indexes. They are accepted until **2027-04-01**, with a note on the Marketplace saying that WeManageIt cannot tell whether the catalog is current. After that date they are refused.

A catalog that has already published a serial can never go back to a legacy index, because that would be a rollback.

### Downgrades

Installing an older version than the one installed is refused (HTTP 409) unless the request sets `allowDowngrade: true`. Core checks this when the install is queued and again when it runs. This applies to catalog installs and uploads alike.

### Key rotation and revocation

- A catalog's public key may be a **list** of keys, separated by commas or white space. This covers the official key (`DefaultOfficialKey` and `WMI_OFFICIAL_CATALOG_KEY`) and keys an administrator enters for a catalog. `WMI_OFFICIAL_CATALOG_KEY` replaces the built-in list.
- `index.json.sig` may hold several signatures, one per line. One valid signature from one listed key is enough.
- `RevokedKeys` (in `internal/modules/plugins/catalog.go`) lists keys that are never trusted again, even when a catalog or `WMI_OFFICIAL_CATALOG_KEY` lists them. If every key of a catalog is revoked, the catalog is refused.
- The serial a catalog reached is kept across a key change. It is reset only when the official catalog's address changes.

To rotate the official key:

1. Generate the new key with `deno run scripts/catalog.ts keygen new.key` in wemanageit-plugins.
2. Release a Core whose `DefaultOfficialKey` lists both the old and the new public key.
3. Once enough installations run that release, switch `CATALOG_SIGNING_KEY` to the new key.
4. In a later release, drop the old key from `DefaultOfficialKey` and add it to `RevokedKeys`.

If the old key leaked, do steps 3 and 4 at once and revoke it immediately.

### Tokens and redirects

The catalog HTTP client follows redirects only to addresses a catalog itself may use: https, or http to this machine. On every redirect that leaves the original host, it drops the `Deploy-Token`, `PRIVATE-TOKEN` and `Authorization` headers. Go's client drops only `Authorization`, and only when the redirect goes to another domain.

## API changes

- `InstallInput` (POST `/api/plugins/install`) gains `allowDowngrade` (boolean, optional).
- `Catalog` (GET `/api/marketplace`, GET `/api/marketplace/catalogs`) gains `channel` (string), `serial` (integer) and `expires` (date-time or null).
- `wmi plugin index` gains `--channel NAME` (default `stable`) and `--days N` (default 30).

## Plugin repository (wemanageit-plugins)

- `scripts/catalog.ts index` writes `channel`, `serial` (Unix seconds, or `CATALOG_SERIAL`) and `expires` (`CATALOG_DAYS`, default 30 days).
- The `publish` job is the only job that can sign or upload. It runs in the protected `catalog-publish` environment, and the signing key and the upload token are scoped to that environment.
- `denoland/deno` is pinned by digest.

The GitLab settings the project needs are listed in that repository's `docs/SECURITY-SETTINGS.md`.

## Tests

- `internal/pluginkit/index_test.go` covers the fields being all-or-none, multiple keys and multiple signatures.
- `internal/modules/plugins/catalog_integrity_test.go`:
  - `TestFresh`: serial, channel, expiry and legacy rules.
  - `TestTrustedKeys`: revocation.
  - `TestRedirectDropsToken`: header stripping and refusing redirects to http.
  - `TestCatalogRollback` (needs Postgres): refusals through the HTTP handlers and expiry while an index is stored.
  - `TestDowngradeRefused` (needs Postgres).
