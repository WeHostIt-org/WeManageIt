# Vulnerabilities

**Vulnerabilities** finds known vulnerabilities (CVEs and other advisories) in two places:

- the images your containers run
- the operating system packages of servers with the WeManageIt agent

WeManageIt makes an SBOM (software bill of materials) for each image and server. It matches the SBOMs against an advisory database and keeps every finding with its evidence and history.

Everyone can read findings; administrators scan, dispute findings, import SBOMs and manage advisory data.

## How it works

1. **SBOMs.** WeManageIt makes an SBOM for each image it scans:
   - Core exports the image from its server (`docker save`, through the agent, TLS or the local socket) and Trivy turns it into a CycloneDX SBOM.
   - SBOMs are keyed by **image ID and platform**, not by tag, so an image is exported once. Its tags and repository digests are recorded with it, and retagging or pulling the same image again changes nothing.
   - For a server's own packages, its agent sends its package databases (dpkg, apk and rpm, with the OS release files) from `-host-root`, and Trivy makes the server's SBOM from them. Nothing else on the server is read.
2. **Matching.** Every SBOM is matched against Trivy's advisory database on Core. That covers distribution advisories (Debian, Ubuntu, Alpine, Red Hat and others, including their backported fixes) and language ecosystems (npm, PyPI, Go, Maven, RubyGems, Cargo, NuGet and more).
3. **Findings.** Each advisory for a package version in an SBOM is one finding, linked to the containers, images and servers that use the SBOM.

Because SBOMs are kept, a database refresh matches all of them again: new advisories show up for images that have not changed, without contacting the servers.

## Scans

- **Scan a server** scans its images (images used by containers, or every image, in the settings). Agent servers started with `-host-root` include their own packages; tick *Require the server's own packages* to fail the scan when they cannot be read.
- **Automatic scans:**
  - WeManageIt checks every Docker server every five minutes, and right after pulls, deployments, builds, moves, image updates and imports.
  - It scans a server whose images are not yet known.
  - Servers that are offline are checked later.
- **Scheduled scans:** add the **Scan for vulnerabilities** step to a Procedure and give it a Schedule.
- **Imported SBOMs:** import CycloneDX or SPDX JSON SBOMs made elsewhere (for an appliance, a vendor product or a CI build). They are kept by their content hash and matched like any other.

Scans run as `vulnerability.scan` executions with live output. One scan per server runs at a time.

## Reading results

Findings are sorted by severity. Filter them by:

- **state:** open, uncertain, disputed, resolved or all
- severity
- server
- whether a fix is available
- a search over advisory IDs, aliases, packages and images

Each finding shows:

- **The advisory and its aliases.** The same advisory reported under several IDs is one finding, under its CVE when it has one. Aliases include the GHSA ID and vendor advisory IDs such as DSA and RHSA.
- **The package:**
  - its installed version
  - the **fixed version from the advisory source**: for distribution packages that is the distribution's own (backported) fix, such as `3.0.11-1~deb12u2`, not the upstream release
  - when there is no fix, the distribution's status: affected, will not fix, fix deferred or end of life
- **The advisory source** (such as the Debian Security Tracker), the severity and CVSS score, and a link to the advisory.
- **Where it is**:
  - the SBOM, with its platform and operating system
  - every container, image and server using it
- **Evidence:** the scanner and adapter version, the advisory database it used, and what it reported, each time it was seen.
- **History:**
  - **detected:** first reported
  - **changed:** the fixed version, status or severity changed
  - **resolved:** no longer reported, for example after an update
  - **reopened:** reported again
  - **disputed** and **undisputed**

  Findings are never deleted by scans, and first and last seen are kept.

### Uncertain findings

A finding is marked **uncertain**, with the reason, when:

- the advisory source has not decided whether the version is affected (`under_investigation` or `unknown`)
- it is a provisional identifier without a CVE (such as Debian's `TEMP-` entries)
- its severity has not been rated
- the distribution reports *will not fix*, *fix deferred* or *end of life*
- the operating system is past its end of support, so its advisories may be out of date

### Disputes

An administrator can dispute a finding with a note, for example a false positive or code that is never loaded. Disputed findings:

- leave the open counts
- keep their evidence and history
- show under *Disputed*

Disputes are audited and can be withdrawn.

### What "no findings" means

Results are only as good as what the scanner can read and how current its data is. The page shows these cases separately from zero findings:

| Shown as | Meaning |
|---|---|
| **No scanner** | Trivy is not installed on Core. |
| **No advisory data yet** | The database has not been downloaded or uploaded; nothing can be matched. |
| **Stale advisory data** | The database is older than *Stale after* (72 hours by default); recent advisories are missing. |
| **Not checked** (unsupported) | The SBOM has no operating system or language packages the scanner understands, such as an unsupported distribution. A scan like this resolves nothing. |
| **End of support** | The operating system no longer gets advisories from its distribution; findings can be missing. |
| **Error** | The scan failed; the reason is shown and the execution fails. |

## Advisory data

Trivy's database lives in `DATA_DIR/vulnerabilities/trivy` on Core. It is about 1.5 GB, so leave space for it and a second copy while it updates.

The **Advisory data** tab shows:

- the scanner and adapter versions
- when the database was updated, its next update, and when it arrived on Core
- where it came from
- the last refresh error

Each scan records the database it used.

- **Automatic downloads** happen when the database is due (Trivy publishes one every few hours), at most once an hour after a failure.
- **Refresh now** downloads it at once and rescans every SBOM.
- **Database mirror** sets a registry repository to download from, such as an internal mirror of `ghcr.io/aquasecurity/trivy-db:2`.
- **Offline installations:**
  1. Turn off automatic downloads.
  2. Download the database elsewhere, for example `oras pull ghcr.io/aquasecurity/trivy-db:2`, which gives `db.tar.gz`.
  3. Upload it with **Upload database** (or `POST /api/vulnerabilities/database` with the file as the body).

  Uploads replace the database and rescan every SBOM. The source then records who uploaded which database.

SBOMs are always made without network access, using Trivy's offline mode. Java archives are identified from their metadata only, since the Java index is not downloaded.

## Scanners

Trivy (0.74.0 in the server image) is the scanner, behind a versioned adapter (`trivy/1`) that runs it and reads its reports. Other installs can put `trivy` on PATH or set `TRIVY_BINARY`. Every scan and piece of evidence records the scanner version, adapter and database, so results can be traced and compared.

Grype was evaluated and is not supported: it does not read the source-package names Trivy's SBOMs carry for distribution packages, so it misses most of their advisories.

## Settings

| Setting | |
|---|---|
| Scan servers when their images change | Automatic scans (on by default) |
| Scan | Images used by containers (default) or every image on the server |
| Stale after | Hours before results are marked stale (1–8760, default 72) |
| Download the advisory database when it is due | Automatic downloads (on by default; off for offline installations) |
| Database mirror | Registry repository for downloads |

## API

See [API.md](API.md#vulnerabilities). Findings, SBOMs and downloads are available to every role; scans, disputes, imports, settings and database changes need an administrator.

## Not covered yet

These are tracked in the feature checklist:

- prioritization (exploitability, exposure and EPSS)
- remediation and verification
- VEX statements
- notifications for new findings
- reports

Live acceptance on real hosts and images is tracked as CVE-LIVE.

## Verification

- `internal/vulnscan` covers:
  - reading Trivy reports, from a real Debian report: aliases, backported fixed versions, provisional IDs, end of support, unsupported systems and language-only reports
  - merging advisories under their CVE, and the offline database upload
- `TestTrivy` runs real Trivy and its database (with `WMI_TEST_TRIVY` and `WMI_TEST_TRIVY_CACHE`). It covers:
  - SBOMs of a docker save archive and of a Debian root filesystem
  - an Alpine release past its end of support
  - the conversion to SPDX
  - scans without a database
- `internal/agent` `TestPackages` sends only package databases from `-host-root` and does not follow links out of it.
- `internal/server` `TestVulnerabilities` scans a TLS Docker engine and a real agent's packages, with a scanner whose advisories change. It covers:
  - one SBOM per image ID, and its resources
  - merged aliases and uncertainty
  - a refresh that changes, resolves and adds findings, then reopening
  - scans that resolve nothing when unsupported, and stale data
  - disputes, filters, SBOM import and download, the offline upload, settings, the watcher and Procedures
  - access by role
- `node tests/vulnerabilities.mjs` drives the page, from a missing scanner to findings, evidence, disputes, SBOMs, advisory data and settings.
