# Vulnerabilities

**Vulnerabilities** finds known vulnerabilities (CVEs and other advisories) in two places:

- the images your containers run
- the operating system packages of servers with the WeManageIt agent, and [Windows computers](WINDOWS.md#vulnerabilities) with their common programs

WeManageIt makes an SBOM (software bill of materials) for each image and server. It matches the SBOMs against an advisory database and keeps every finding with its evidence and history.

Everyone can read findings; administrators scan, dispute findings, import SBOMs, manage advisory data and run remediation.

WeSecureIt, the Vulnerabilities edition as an app of its own, has everything on this page except fixes through other parts: it replaces containers' images and installs host packages, and leaves stacks, Git, apps and plugins, builds, Procedure substitutions and the backup before each step to the full WeManageIt ([Installing WeSecureIt](WESECUREIT.md#what-wesecureit-leaves-out)).

## How it works

1. **SBOMs.** WeManageIt makes an SBOM for each image it scans:
   - Core exports the image from its server (`docker save`, through the agent, TLS or the local socket) and Trivy turns it into a CycloneDX SBOM.
   - The export is a Docker archive, an OCI image layout, or both (Docker 25 and later). With Docker's containerd image store it can hold an index of every platform the image has, with attestations and only the local platform's blobs. Trivy is given a Docker archive with only the image (the export itself when it has one image), or else, or when Trivy cannot read that, the OCI layout with only the image's manifest for the server's platform.
   - On Docker 28 (API 1.48) and later, Core exports only the platform it scans (that request uses API 1.48; Core otherwise uses 1.47 at most). That is the platform the server has: when the image's inspection names a platform the server never pulled (the containerd image store inspects a multi-platform image as the engine's default platform), Core asks Docker which platforms of the image are there and exports that one. If Docker still says the image "does not provide the specified platform", the export is asked once more without a platform. Otherwise the containerd image store exports every platform of a multi-platform image, and fails part-way on platforms it never pulled. Docker can then only append its error to the archive it has started sending, so an export that is cut short fails with "Docker could not export the image: …" and Docker's reason, or "The image export is truncated or not a tar archive" when no reason was appended. Such exports are not given to Trivy. When Trivy itself fails, the error lists each way it tried to read the image, not only the last.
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
- **Full scan:** with *Full Scan* Daily (the default, for new and existing installations) or Weekly under **Advisory Data → Settings**, every reachable Docker server is scanned at *Full Scan Time* in the instance time zone (**Settings → General → Date and Time Defaults**; UTC when it is Automatic), with its own packages where its agent reads them. This catches what the automatic scans cannot see: images that were removed, and packages installed by hand. Servers take turns ten minutes apart (closer together when there are many, so a round takes at most three hours, even when Core was down at the time); a server scanned in the last six hours is skipped, and one that cannot be reached is left for the next round. Only the active Core starts them, and each server's turn is recorded, so several Core replicas never scan a server twice in a round. **Last Full Scan** and **Next Full Scan** show when a round last started and starts next.
- **Scheduled scans of one server:** add the **Scan for vulnerabilities** step to a Procedure and give it a Schedule.
- **Imported SBOMs:** import CycloneDX or SPDX JSON SBOMs made elsewhere (for an appliance, a vendor product or a CI build). They are kept by their content hash and matched like any other.

Scans run as `vulnerability.scan` executions with live output. One scan per server runs at a time.

## Reading results

Findings are sorted by severity. Filter them by:

- **state:** open, uncertain, disputed, resolved or all
- severity
- server
- whether a fix is available
- a search over advisory IDs, aliases, packages and images

While a query runs, the previous results stay with "Updating…"; on the first visit, placeholder rows show instead. "No Findings" shows only when the query found nothing. If a query fails, the error offers **Retry**.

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
  - **changed:** the fixed version, status or severity changed, or the package was upgraded to a version that is still affected
  - **resolved:** no longer reported, for example after an update, or *No Longer Deployed* when no server uses its image any more
  - **reopened:** reported again
  - **disputed** and **undisputed**

  Findings are never deleted by scans, and first and last seen are kept.

**What a finding is.** A finding is an advisory for a package in an SBOM. The installed version is where it was last seen. Upgrading a package to a version that is still affected keeps its findings open and records the new version; it does not resolve them and detect them again. A package installed in several versions at once, such as a library bundled twice in an image, has a finding per version. Findings from before this version are matched the same way on their next scan.

**Counting advisories.** Distribution packages are built from source packages, and an advisory of the source affects all its binary packages. Debian's `linux` source, for example, gives every installed `linux-image-*`, `linux-headers-*` and `linux-libc-dev` the same kernel advisories, so a server with two kernels can list thousands of findings. Each scan counts both: "18403 findings of 4210 advisories" counts each advisory once per source package. A kernel upgrade replaces whole packages, so the scan reports their findings as new and resolved. When more than 100 findings change, the scan's output names the packages behind most of the change, such as "mostly linux-image-6.12.38-amd64 3402 resolved; linux-image-6.12.41-amd64 3398 new".

**Why the counts are per finding, not per CVE.** The open, P1 and overdue counts count findings: one for each advisory, package, installed version and SBOM (an image ID or a server). One CVE in a base image that five of your images share is five findings, and fixing it in one image lowers the count by one. A finding is overdue when its due date (first seen plus the policy's time for its priority) has passed and it is still open.

### What closes a finding

A finding stays open until one of these happens:

- **A scan no longer reports it** for that image or server: the package was upgraded to a fixed version, or the advisory changed. A scan that could not read the operating system's packages resolves nothing.
- **No Longer Deployed:** no server uses its image any more. After each complete scan of a server, and every five minutes, findings of images that no container on any server uses (or, with *Every image on the Server*, that no server has) are resolved with the reason *No Longer Deployed*. This never happens to a server's own packages or imported SBOMs. While a server is offline, or its scan failed before it could list its containers, what it ran last still counts. An image whose SBOM could not be made in a scan keeps counting where it was seen. While another scan or remediation run is in progress, the next one to finish does it. Refreshing the advisory database matches only images still in use, so it does not reopen these findings; a finding reopens only when a scan finds its image in use again.
- **A remediation step verifies it** (see [Remediation runs](#remediation-runs)), or a merge request it proposed is merged and the new image runs.

**Deployed again.** When an image comes back, its findings reopen with the same first-seen and due dates: an overdue finding is still overdue, because the vulnerable image ran in between. Findings deleted by retention (resolved longer ago than *Resolved findings* keeps) are detected again as new.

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

## Prioritization

Every unresolved finding has a priority from 0 to 100 and a bucket:

| Bucket | Score | |
|---|---|---|
| P1 | 70 or more | Also any known exploited vulnerability that is in use |
| P2 | 50–69 | |
| P3 | 30–49 | |
| P4 | below 30 | |

The finding shows how it got there: each factor, its points, where the information came from and when. The score adds up:

| Factor | Points | Source |
|---|---|---|
| Severity | 40% of the CVSS base score ×10, or of the severity when there is no score | The scanner and its advisory database |
| Known exploitation | +30 | The CISA Known Exploited Vulnerabilities (KEV) catalog, with the date listed, CISA's due date and ransomware use |
| Exploit likelihood | up to +20 (the EPSS probability ×20) | FIRST EPSS, with its score date and percentile. The percentile reads as "higher than 99% of CVEs" at most, with the exact one after it (`0.99997`) |
| Exposure | +10 if running and publishing ports, +5 if running or on a server's own packages, 0 if present but stopped, −10 if nothing uses it | The last scan |
| Fix | +5 when a fixed version exists | The advisory |
| Ingress | From plugins that report exposure, such as the [Pangolin plugin](PANGOLIN.md): +15 if a container using it is public through Pangolin with no authentication (including raw TCP and UDP), +8 if public behind Pangolin sign-in or similar, +2 if reachable only by Pangolin clients; 0 and *Unknown* when the server's Pangolin evidence is stale, failed or ambiguous and no route is known | The plugin's evidence, with its time |
| Asset criticality | ×0.8 (low), ×1 (medium), ×1.15 (high), ×1.3 (critical) | The policy, per server; the most critical server using it counts |

Ingress is matched to the exact image a container runs: a Pangolin target maps to a container (or a Compose service's containers), and the scan links that container to its image. It adds to the published-ports exposure rather than replacing it, since a workload may be reachable both ways. Stale Pangolin evidence still counts, marked as stale. No Pangolin evidence never lowers a priority, and incomplete evidence is shown as unknown, not as isolation. Findings show **Public** or **Public, no authentication**, and the list filters by ingress (`ingress=public|unauthenticated|authenticated|private`). Reports have an Ingress column. Priorities are recomputed after each Pangolin import or link change.

KEV and EPSS are downloaded daily when automatic downloads are on. Offline installations upload CISA's JSON catalog and the EPSS CSV under **Policy → Exploitation Data**. Until they are loaded, priorities use severity, exposure and criticality only, and the page says so.

## Dashboard and coverage

- **Summary:** open findings per priority, open known exploited ones, overdue ones, uncertain and risk accepted.
- **Filters:**
  - state: open, overdue, uncertain, risk accepted, suppressed, disputed, resolved or all
  - priority, severity, server, owner (including mine and unassigned) and workflow
  - fix available and known exploited
  - a search over CVEs, aliases, packages, images and image digests
- **Coverage** is shown apart from finding counts. It lists every Docker server with:
  - when it was last scanned, or that it never was
  - how many of its images have SBOMs
  - whether its own packages are covered
  - its gaps: images not scanned, unsupported SBOMs and stale data

A server without findings is only clean if it was scanned.

## Software inventory

Every SBOM a scan stores is also indexed package by package, so you can see what software runs where, not only what is vulnerable.

- **Software tab** on each Server and Stack:
  - the Server's host packages (agent with `-host-root`) and the contents of every image its containers run; a Stack shows its own images
  - filters for name, ecosystem, version, license and which SBOM the package is in
  - **Refresh Inventory** (administrators) runs a vulnerability scan of the Server
  - **Export CycloneDX** and **Export SPDX** download one document for the whole Server or Stack: CycloneDX 1.6 with a component per SBOM and its packages nested, or SPDX 2.3 where the Server or Stack CONTAINS each SBOM and each SBOM CONTAINS its packages. Exports are audited (`software.export`).
- **Software page** (Security & Access): packages across every Server in your vulnerability scope, grouped by name and version, with how many Servers and Stacks run each. Expand a row to see where it runs.
- **Versions:** `3.0` matches 3.0, 3.0.x and 3.0-1 (not 3.01 or 3.10); `3.0.*` matches only 3.0.x; `>=3.0.10` and `<3.1` compare. Comparison pads numbers and ignores dpkg/rpm epochs, so it is close to, not exactly, each distribution's ordering.
- **Source packages:** searching by name also matches the source package Trivy reports, so `openssl` finds `libssl3`.
- **Search:** `in:software name:openssl version:3.0.*`, with `ecosystem:`, `license:`, `purl:` and `server:`. `type:server -has:sbom` lists Servers without an inventory yet.
- The inventory follows the scans: it updates when a Server is scanned ([automatically](#scans) when its images change, by a scheduled Procedure, or with **Refresh Inventory**). Views update live. SBOMs stored before the inventory existed are indexed in the background when Core starts.

To search every component by package URL, take in component lists from build pipelines, or keep licence rules and VEX statements, see [Supply Chain](SUPPLY-CHAIN.md).

## Workflow

Operators and administrators work on findings:

| State | |
|---|---|
| New | Not looked at yet |
| Investigating | Being looked at; a verified finding that reappears goes back here |
| Fix pending | A fix is planned |
| Mitigated | Only through an approved mitigation (see below); still unfixed |
| Risk accepted | Only through an approved risk acceptance |
| Verified | Closed, only once a scan no longer reports the finding; remediation runs record their evidence |

Each finding can have an **owner** and a **due date**. The due date is the first sighting plus the policy's days for its priority (default P1 7, P2 30, P3 90, P4 180), and it follows priority changes until someone sets one. **Due date from policy** returns to it. A finding is **overdue** when it is past its due date and still open, not mitigated or verified. Every change is in the finding's history with who made it, and audited.

## Exceptions

| Kind | Effect |
|---|---|
| **Risk acceptance** | The finding is accepted and leaves the open counts and gates |
| **Suppression** | The finding does not apply (such as a false positive) and leaves the open counts and gates |
| **Mitigation** | No fix is applied yet, but a compensating control limits the risk: the vulnerable feature disabled, network access restricted, a configuration change or another control. It records the residual risk (low, medium or high) |
| **Gate exception** | Deployments of one image, or to one server, pass the gate |

An exception:

- names an advisory, and optionally a package
- is scoped to everywhere, a server or an image/SBOM
- has a justification and an expiry, at most a year away

A **network-access** mitigation can also **contain** the workload through an installed plugin that contributes containment, such as the [Pangolin plugin](PANGOLIN.md): block all access to the Pangolin resource that reaches it, or require Pangolin sign-in (optionally for chosen roles). Approving such a mitigation has the plugin apply the restriction first and record the access policy it replaces. If the plugin cannot, the mitigation stays pending, so a finding is never *mitigated* without the control in place. The previous policy returns when the mitigation is revoked, rejected or expires, or, if chosen, as soon as rescans resolve its findings. Meanwhile WeManageIt's publishing, blueprints and Pangolin changes leave the contained resource alone. Resources configured by Compose labels cannot be contained, because the site's connector reapplies them; restrict those in the labels.

A mitigated finding is not fixed. Like an accepted one it leaves the open counts and the gates, but it is counted as *mitigated, not fixed* with its residual risk in the overview and reports, it stays in the Vulnerabilities report, and only a later scan can verify it. When the mitigation expires or no longer matches, the finding goes back to investigating like an expired acceptance.

Operators and administrators ask for exceptions; administrators approve or reject them. With *Exceptions need an approver other than the requester*, nobody approves their own.

An approved acceptance, suppression or mitigation records what it was approved for: the matching findings' installed versions, fixed versions, highest severity, and whether any was known exploited. It is **re-evaluated** after every scan, exploitation data update and exception change. A finding stops being covered when any of these happen:

- another version is installed
- the advisory gives another fixed version
- the severity rises
- it becomes known exploited

The finding then goes back to investigating, with the reason in its history, and the exception is marked *Needs review*. Expired and revoked exceptions stop covering findings in the same way. Exceptions are audited.

## Gates

Gates check images against the policy:

| Gate | When |
|---|---|
| **Deployments** | Before Compose stacks and Git deployments deploy (Compose pulls missing images and lists the project's images first, then they are scanned), and before containers are created, including imports |
| **Builds** | After a build, for the images it produced |

Each gate is off, warn or block. An image fails when it has an open finding (not excepted, disputed or resolved) at or above the gate's priority, with exposure counted as running on the target server. With *Also block anything known to be exploited*, a KEV finding fails it too. Images whose scan is stale, unsupported or not possible each allow, warn or block. Not possible covers images that are not on the server yet, such as ones Compose would build, and images that could not be scanned.

- *Warn* reports in the execution output and continues.
- *Block* fails the execution before anything changes. Approved gate exceptions let it through, and the exception is named in the output.
- A build that pushed its images has already published them, so a blocked build fails, and the deployment gate stops deployments of those images.

Every decision is recorded with its reasons and exceptions under **Gate**, and audited. Agents older than this version cannot run Compose's pull and image listing; with *Images not scanned* set to block, their Compose deployments are blocked until they are upgraded.

## Fixes for findings

For each open finding, WeManageIt works out whether an update you can apply would fix it, and shows the answer on the finding as its **fix state**:

| Fix state | Meaning |
|---|---|
| **Fix available** | A checked update no longer has the finding |
| **Update insufficient** | Updates exist, but every checked one still has it |
| **No fix** | The advisory has no fixed version (affected, will not fix, fix deferred, end of life) |
| **No candidate** | The advisory has a fix, but no update WeManageIt can apply provides it, such as no newer tag of the image |
| **Not checked** | Not looked at yet, or the check could not finish (a registry was unreachable) |

Findings with no fix, no candidate or an insufficient update get a **recheck date**, *Recheck after* days (7 by default) later. Filter the list by fix state (`fix=available` and so on).

**Check for Fixes** on a finding, an SBOM or a server (operators and administrators) runs a `vulnerability.candidates` execution. With *Check for fixes after each scan* under **Policy → Patching**, servers are checked after every scan too. It is off by default, because a check pulls images onto the server.

For each vulnerable image a container runs, a check looks for **candidates**:

- **The same tag, rebuilt**: the registry serves a newer digest for the tag the container uses, such as a rebuilt `busybox:1` or `nginx:1.27`. Risk low.
- **Newer tags on the same track**: tags of the same form (the same `v` prefix, number of parts and suffix family, so `1.27.1-alpine3.20` may move to `1.27.4-alpine3.21` but not to `1.27.4`), newer, and within *Tags* (patch, minor by default, or major). Pre-releases (`rc`, `beta`, `edge` and so on) never count, and floating tags such as `latest` or `16` only follow their own tag. At most *Tags per image* (3 by default) are checked: the newest patch, then the newest minor, then the newest major. A patch is risk low, a minor medium and a major high.

Registries are asked with the same credentials as [image updates](IMAGE-UPDATES.md). Each candidate is then **checked**, so nothing is offered as a fix on the strength of a version number:

1. It is pulled onto the server by its digest, so the tag the server runs does not move.
2. Its SBOM is made and matched against the advisory database like any image.
3. Each open finding of the image it would replace gets a **verdict**: *clears* (not reported in the candidate), *still affected*, or *unknown* (it could not be pulled, is for another platform, or the scanner supports nothing in it), with the evidence. A stale advisory database is noted on the evidence.
4. Findings the candidate has that the current image does not are listed with it. A candidate that adds a critical or known exploited finding is risk high.
5. Unless *Keep checked images* is on, an image pulled only for the check is removed again once nothing uses it. Its SBOM is kept, so it is not exported again if it is deployed later. Candidate images do not count in findings, SBOMs or reports until a scan finds them running.

### Apps, plugins, stacks and Git

What runs an image decides what counts as its update, and how a plan applies it:

- **Apps a plugin manages.** A plugin can say which Compose projects are an app it manages, and which releases of that app exist ([`contributes.apps`](PLUGINS.md#contributions)). The images of such a project follow the app's releases rather than their own newer tags: for [Mailcow](PLUGINS.md#mailcow), `dovecot-mailcow` moves to the image of the next Mailcow release, never to a newer Dovecot tag on its own. The newest releases (up to *Tags per image*) are checked like any candidate, image by image, and the plan applies the whole release in one step: through the plugin's own update step when it has one, or otherwise by changing every service's image in the saved stack (or its repository). A project two plugins claim belongs to neither.
- **Images a plugin runs.** A plugin can name the images its deployment runs (`contributes.images`). When a newer catalog version of the plugin runs other images, that version is the candidate, and the plan updates the plugin from its catalog.
- **Saved stacks.** A newer tag for a service of a saved stack changes that service's `image:` line in the stack's Compose file, keeping comments, quoting and everything else, and then redeploys the service. An image that comes from a variable (`${WEB_IMAGE}` or `name:${TAG}`), a YAML anchor or a build is left to a person, with what to set.
- **Stacks Git owns.** For a stack deployed from a repository, the step commits the same change to a new branch (`wmi/patch/<run>-<step>`) and opens a merge request (GitLab) or pull request (GitHub, Gitea, Forgejo) with the account's token; on other hosts, or when the request cannot be opened, the branch is pushed and the step links to opening one. Nothing is committed to the deployed branch. The findings become **fix pending** with the request, and are **verified** by the first scan after it is merged and deployed, once the vulnerable image runs nowhere and nothing on the server reports the advisory. Stacks from a Resource Sync are left to a person, with the change to make.
- **Compose projects that are not saved stacks**, and anything else WeManageIt cannot change, get a *manual* change saying what to do; a step whose every change is manual is shown as **Update by hand** and does not run.

**When nothing fixes it**, the finding's Fixes says so in words (*No fix exists*, *No update provides the fix*, *Updates do not fix it*) and suggests, from what WeManageIt already knows:

- reducing exposure: a container public through Pangolin (with or without its sign-in) can be contained with a network-access mitigation, and published ports can be closed;
- removing an image no running container uses;
- the advisory's own guidance, linked;
- recording a mitigation or accepting the risk until the recheck date.

**Rechecks** (`GET …/rechecks`) are the findings whose recheck date has come; with *Check for fixes after each scan* on, their servers are checked again automatically.

A finding's **Fixes** (`GET …/findings/{id}/fixes`) lists every candidate checked for it, with the verdict, the evidence, its risk and what else it clears.

### A server's own packages

For agent servers, a check also asks the server's package manager, through its agent, which version of each vulnerable package it would install from its configured repositories, and compares that version with the advisory's fixed version **by the distribution's own rules**, so backports and epochs are right (`3.0.15-1~deb12u1` is at or above `3.0.11-1~deb12u2`, `1:1.2.13` is below `1:1.3`). It supports apt, dnf, apk, zypper and pacman; Windows Update is not supported. The fixed version is the one Trivy reads from the distribution's security tracker (such as the Debian Security Tracker), so the check says whether *this server's* repositories have it:

- at or above the fix: **Fix available**, with the command and comparison as evidence;
- below it: **Update insufficient**;
- nothing newer than what is installed: **No candidate**; the repositories do not have the fix (for example the security repository is not configured, or the distribution has not released it);
- newer but not comparable: *probably fixes*.

With *Ask OSV* on, findings without a fixed package also get a note from [OSV](https://osv.dev) saying where the fix is released, such as "fixed in Debian:13 1:1.3.dfsg-3".

A plan then has an **Install packages** step, with the exact versions checked, and a **No package with the fix** step for what the repositories cannot fix. Running the step:

1. installs exactly those versions (`apt-get install pkg=version`, `dnf upgrade pkg-version` and so on);
2. finds the processes still running replaced files (as needrestart does), and restarts their systemd units (`systemctl try-restart`) and containers. A unit that is not active afterwards fails the step. Processes outside units and containers are listed for you;
3. restarts the server when it needs it: a kernel, microcode, libc, systemd or D-Bus update, the distribution's own *restart required*, PID 1 or the D-Bus daemon running old files, or more than 20 processes running an old libc or OpenSSL. *Restart the server* says when: **inside a maintenance window** (the default), **always**, or **never**. A restart that has to wait leaves those findings **fix pending**; the first scan after the server has restarted verifies them;
4. rescans the server's packages and verifies the rest.

#### Kernels whose package name carries the version

On Debian and Ubuntu, the kernel's packages carry its version in their name (`linux-image-6.12.69+deb13-cloud-amd64`, `linux-headers-6.12.69+deb13-cloud-amd64`, `linux-kbuild-6.12.69+deb13`, `linux-image-6.8.0-45-generic`). The fix ships as the next kernel under a new name, which the kernel's *metapackages* pull in: `linux-image-<flavour>` and `linux-headers-<flavour>`, named after the kernel's flavour (`cloud-amd64`, `amd64`, `generic`). Upgrading the old names never installs it.

So for findings on such packages, the fix check also asks apt about the flavour's metapackages. When the image metapackage is installed and apt offers a newer version that is not below the fix, those findings are *probably fixed* and the plan has one **Upgrade the kernel** step (`kernel-upgrade`) per server. It lists the metapackages it installs at the versions apt offers (`linux-image-cloud-amd64 6.12.69-1 → 6.12.73-1`, plus `linux-headers-cloud-amd64` when it is installed), with the command, and says the server needs a restart. Only metapackages apt reports as installed are used; WeManageIt never guesses one.

When no fix check covered them (the plan was made without one, or the agent did not answer), findings on versioned kernel packages that carry a flavour still get an **Upgrade the kernel** step of their own on Debian and Ubuntu, instead of an **Upgrade packages** step that cannot install the fix. Its text says so up front: the fix ships as a newer kernel under a new name, the step upgrades the flavour's metapackages that apt says are installed (`apt-get install --only-upgrade linux-image-cloud-amd64 linux-headers-cloud-amd64`), the server then needs a restart under the restart policy, and the old kernel packages are removed by hand. When it runs, and in the dry run, it asks apt through the agent which of those metapackages are installed and offered newer, and installs only those. With none installed, it is left to you with what to do by hand. With none offered newer yet, it is **Waiting on Upstream**. Packages every flavour shares (`linux-kbuild-…`, `linux-headers-…-common`) need a flavoured package beside them to name a metapackage. On other package managers, and with agents from before the installed version was reported, the findings stay a **No package with the fix** or **Upgrade packages** step that ends **manual** with what to do by hand, as before.

Running the step:

1. installs the metapackages at those versions through the agent's package install, as **Install packages** does (`apt-get install --only-upgrade linux-image-cloud-amd64=6.12.73-1 …`). Before and after, the agent says which versions are installed. When apt offers no newer metapackage by then, nothing is installed and the step is **waiting on upstream**: the findings stay open until the repositories offer the fix. A metapackage offered but not installed, or one already at the planned version (installed outside the plan), makes the step **manual**, with what is left to do;
2. restarts the services still running replaced files, as **Install packages** does;
3. restarts the server under *Restart the server*, the same rule as for every other package that needs a restart: **inside a maintenance window** (the default), **always**, or **never**. Outside a window, with **never**, or where restarts are unavailable, the restart is left to you;
4. after a restart, asks the agent which kernel the server runs (`/proc/sys/kernel/osrelease`, what `uname -r` says). One that still runs the old kernel, or the one it ran before, fails the step: check the boot loader's default entry. The old kernel stays installed;
5. checks the health of the containers (a container that was unhealthy or stopped before does not count) and rescans the server.

The findings are on the old kernel's packages, which stay installed: apt keeps them until they are removed. They become **fix pending**, and the step ends:

- **Restart Needed** when the restart was left to you (outside a window, with **never**, or where restarts are unavailable): the findings stay open, counted as *waiting for restart*, until the server runs the new kernel and a rescan verifies them. The step says what to do: restart the server, check that `uname -r` no longer shows the old kernel (such as `6.12.69+deb13-cloud-amd64`), then run `apt-get autoremove --purge`. WeManageIt never restarts a server outside the restart policy;
- **manual** after the restart, with the new kernel running: remove the old kernel packages, `apt-get autoremove --purge` (apt keeps the running kernel and removes the old one).

An **Install packages** step whose packages need a restart the policy left for later ends **Restart Needed** the same way, with the findings that wait for it.

WeManageIt never removes kernel packages itself. The first scan after the server has restarted and the old kernel packages are gone verifies the findings. **Kernel upgrades are not rolled back automatically**: the previous kernel stays installed until you remove it, so it can be started from the boot menu, or the server restored from its backup. Automatic plans never cover a kernel upgrade.

**Policy → Patching** (`patching` in the policy):

| Setting | |
|---|---|
| Check for fixes after each scan (`autoCheck`) | Off by default |
| Tags (`tags`) | How far a versioned tag may move: `patch`, `minor` (default) or `major` |
| Tags per image (`maxPerImage`) | 1–5, default 3 |
| Keep checked images (`keepPulled`) | Leave pulled candidates on the server (off by default) |
| Recheck after (`recheckDays`) | 1–365 days, default 7 |
| Refresh package lists (`refresh`) | Update servers' package metadata before checking (agents with `-os-updates`; off by default) |
| Restart the server (`reboot`) | `window` (default), `always` or `never` |
| Ask OSV (`osv`) | Notes from OSV for findings without a fixed package (off by default; it sends advisory IDs to api.osv.dev) |

## Remediation plans

**Remediation → Generate Plan** turns the open findings of a server and priorities into steps. Images no server uses any more are left out (their findings close as *No Longer Deployed*). **Plan This Fix** on a finding's Fixes makes a plan for that finding alone (`filter.findings`). Each step lists the findings it fixes.

Every plan says, before anyone approves it:

- **Clears**: findings a step fixes with a checked update (the image or package was scanned or compared without them);
- **Probably clears**: findings of steps without a checked update, such as a rebuild;
- **Remain**: the plan's other findings, each with why (no fixed version, no package with the fix, mitigated, needs a person);
- **Risk**, the highest of its steps', and **downtime**, an estimate: 30 seconds per container or service recreated, 2 minutes per app update, 1 minute per plugin update, 5 minutes per server restart. Merge requests take effect when merged.

A **dry run** (operators and administrators, a `vulnerability.dryrun` execution) checks every step on every server without changing anything, and keeps the result on the plan:

- the step still matches what it was planned from;
- the maintenance window and the backup gate;
- the registry still serves the image that was checked (a moved tag fails it: check for fixes again);
- the Compose and Git lines it would change, as removed and added lines;
- for packages, the package manager's own simulation (`apt-get -s`, `dnf --assumeno` and so on, with removals flagged) and the services that use the packages now and would restart;
- **Repositories**: once per server, the agent refreshes the package metadata (`apt-get update`, `dnf makecache`, `apk update`, `zypper refresh`), as the upgrade itself does first. A repository that fails fails the check, by name (its sources file, or the repository ID), URL and message, such as "crowdsec_crowdsec.list (https://packagecloud.io/crowdsec/crowdsec/debian trixie): The repository … does not have a Release file". Warnings are listed and pass. Refreshing needs the agent's `-os-updates`, which upgrades need too; without it the check fails. Agents from before this version report only the package manager's error line;
- **Versions**: the planned versions are still what the package manager would install. A package no longer offered, or offered below its fix, fails the check. One already at the newest version (installed outside the plan, for example by unattended-upgrades) or offered at another version than planned is a warning: rescan the server to update the plan. Agents report the version installed now with apt; with other package managers, and older agents, the check compares with the scanned version;
- **Redeploy**: for image steps, WeManageIt asks the server whether it can redeploy their containers: standalone, or in Compose projects that are saved Stacks. Others fail the check (see **Steps managed outside WeManageIt** below);
- excluded steps, Servers and containers, with why.

**Approving a plan.** *Plans are approved* under **Policy → Patching** says how:

- **By an administrator's review** (the default): an administrator marks the draft reviewed, with a note.
- **In Approvals**: **Request approval** (operators and administrators) opens an entry in [Approvals](APPROVALS.md), in the policy's workspace (the default workspace when unset). Its description is the plan's summary and dry run. Only signed-in administrators who are members of the workspace (of its *Approval groups* when set) may answer, and with *Nobody approves their own plan* not the person who asked. The plan waits as **Waiting for approval**; approving it makes it reviewed, rejecting it **Rejected** (it can be asked for again), and an approval that expires (*Approvals wait*, 1–720 hours) returns it to draft. Marking it reviewed directly is refused in this mode.

Approving never runs a plan; running it stays a separate action. The exception is **automatic plans**: rules under **Policy → Patching** (off until you add one) approve and schedule plans for the next maintenance window after each fix check. A rule names the update sources it covers (rebuilt tags, newer tags, app releases, plugin versions, server packages), the priorities and the highest risk. A rule never covers merge requests or manual changes, server restarts unless it allows them, or a server whose remediation run failed in the last 14 days, and it needs a maintenance window. Automatic plans are marked **Automatic**, reviewed by "policy: <rule>", and audited.

**Out of date.** Each step keeps a digest of what it was planned from: its findings, still open at the same versions, and its update as checked. A run, and a dry run, skip a step whose digest changed (a newer scan or fix check) as **Out of date**, and the plan has to be made again.

Plans from before this version have no summary or digest, and run as they did.

**Steps managed outside WeManageIt.** WeManageIt redeploys a container itself, or through its saved Stack. A container in a Compose project that is not a saved Stack (run by Komodo, or with `docker compose` by hand) is not WeManageIt's to redeploy. When a plan is made, those containers are excluded automatically: the step shows **Manual: Managed outside WeManageIt (Compose project komodo)** with what to do instead (save the project as a Stack and make the plan again, or update it in the tool that manages it). A Procedure substituted for the step runs it anyway. Scans record each container's Compose project. For containers scanned before this version, the dry run asks the server, and a run leaves them to a person (see [Remediation runs](#remediation-runs)).

**Excluding steps.** Administrators exclude a step, or part of it, with a reason, under the step's **Exclude Step**: the whole step, one Server, or one container. *In every step* excludes that Server or container from all the plan's steps (`PUT …/plans/{id}/exclusions`). Excluded steps are shown greyed with the reason and who excluded them, and never run. Excluding only shrinks what was approved, so the plan stays reviewed or approved, and a waiting approval's description lists it. **Include Again** undoes an exclusion before a run (not while one is scheduled or running). That widens the plan, so it returns to draft and is reviewed or approved again; with *Four eyes*, by someone else. Both are audited (`vulnerability.plan.exclude`, `vulnerability.plan.include`).

| Step | When |
|---|---|
| Upgrade packages | A server's own packages have fixed versions; the step suggests the package manager command (apt, apk, dnf or zypper) |
| Update the image | A checked [candidate](#fixes-for-findings) clears findings: the one that clears the most at the lowest risk (among app releases, the newest), on every server it was checked on. The step lists only what the candidate verifiably clears; the rest gets its own step. It lists each change it makes on each server: recreate a container, change a saved stack, open a merge request, update an app or a plugin, or what a person has to do. One app release fixing several images is one step |
| Deploy the fixed image | A newer, scanned image of the same repository no longer has these findings |
| Run the build again | A saved image build produces the repository |
| Rebuild the image | Otherwise, with the packages and fixed versions to pick up. When the image runs in a Git Stack, the step says so: its redeploy writes the tracked files of the Git commit over the checkout on the Server, and changes made there to those files are lost |
| Waiting on upstream | A pulled image (one with registry digests, not a saved build) whose findings were checked for a fix and no newer image has it yet: [candidate](#fixes-for-findings) checks found none (*no candidate*, *update insufficient*), or a run's step pulled it again and changed nothing. Pulling the tag again would change nothing, so it is not a step to run. They get a recheck date, *Recheck after* days later. Findings never checked stay *Rebuild the image* |
| Mitigated | Findings with an approved mitigation, with the control and residual risk; a compensating control, not a fix |
| No fix available | No fixed version exists: the documented condition (affected, will not fix, fix deferred, end of life), to mitigate or accept |

### Clearing old plans

Old plans are **archived** rather than deleted. The **Plans** tab filters plans by status, last run (or never run), how long nothing has happened to them (made, reviewed or run) and Server. Administrators tick plans, or every plan shown, and choose **Archive Selected** (`POST …/plans/archive`), or **Archive Plan** in a plan.

- **What archiving keeps:** the plan, its runs and step logs, its approval and the audit log. Archived plans leave the list. **Show → Archived Plans** lists them; **Restore Selected** (`POST …/plans/restore`) or **Restore Plan** brings them back with the status they had.
- **What an archived plan does not do:** it is not changed, dry-run, reviewed, sent for approval or run until it is restored.
- **What is not archived:** plans waiting in Approvals, and plans with a run scheduled, queued or running. The rest of the selection is archived, and the skipped plans are listed with the reason: cancel the approval or the scheduled run, or let the run finish, first.
- **Deleting:** only an archived plan is deleted (**Delete Plan**, `DELETE …/plans/{id}`), together with its runs. Deleting is a step-up operation by default (a sign-in within five minutes, or a fresh second factor). There is no bulk delete; retention deletes archived plans instead.
- **Automatically:** under **Policy → Retention**, *Idle remediation plans, then archived* archives plans with nothing happening for that many days. A reviewed plan that never ran is not archived, because it is still waiting to run, and neither are the plans above. *Archived remediation plans* deletes plans archived that long. Both are off (0) by default and run with the rest of retention, at most once a day.
- **Who:** administrators, or holders of the *Remediation approval* right; not *Security analysis*.
- **Audit:** every plan archived, restored or deleted has its own entry (`vulnerability.plan.archive`, `.restore`, `.delete`), with the plan's name. Plans a batch skipped are recorded as *refused* with the reason, and retention's entries are by `system`. Deleting a plan never removes audit entries.

## Remediation runs

Scheduled runs respect [freeze windows](CHANGE-CALENDAR.md): a freeze that holds remediation moves the run to the next allowed window after it ends, or cancels it when the freeze skips automatic changes.

An administrator runs a reviewed plan from the plan's **Runs** panel (`POST …/plans/{id}/runs`). A plan that is still a draft, waiting for approval, rejected or out of date does not run.

**Plans made by an older version:** a plan keeps the steps it was made with. When a newer version plans the same findings differently, as when older versions planned versioned kernel packages (such as `linux-headers-<version>-cloud-amd64`, `linux-headers-<version>-common` and `linux-kbuild-<version>`) as *Upgrade packages*, which cannot install their fix, the run is refused with "Make the plan again", naming the steps; a dry run marks those steps out of date, and a scheduled run marks them out of date without running them. Make the plan again to get a kernel upgrade step for them.

**Where it runs:** each step records, when the plan is made, the servers (in the plan's scope) and containers that run its images, and the review or approval shows them. A run changes only those that still run them. If the images start running anywhere else in the plan's scope (another server, or another container), the step is stale and the plan has to be made again. See [security/08-remediation-scope.md](security/08-remediation-scope.md).

**Containers that changed since the plan:** Compose recreates containers, sometimes under another name (as from `project_service_1` to `project-service-1`), so a step looks for its containers again when it runs:

- **Recreated by Compose:** a container of the same Compose project and service (from its name, `<project>-<service>-<n>` or `<project>_<service>_<n>`) that runs the step's images is the same workload. The step uses it, and it does not make the step stale. The log says so: "… is gone; … of the same Compose project runs the image now, so the step uses it". When several containers of the project could have replaced it, it is left to do by hand and the plan has to be made again.
- **Gone:** a container that no longer exists, with nothing that replaced it running the image, is **not in use now**. A step with nothing else to change is *skipped*, not failed.
- Containers outside Compose are never swapped for others.

**One step per tag:** findings are grouped by image ID, so a tag that runs as several images (another digest on another server or container, as when one was pulled later) would get a step for each, which pull and redeploy the same tag. *Rebuild the image* and *Waiting on upstream* items of a tag are one step, which says how many images it covers and their IDs.

**When it runs:**

- **Now**: only inside a maintenance window when the policy says *Run only in maintenance windows*, unless the plan has an approved reason to override it. The reason is set on the plan (**Override and Procedure substitutions**), which returns it to draft to be reviewed or approved again; with *Four eyes* someone other than whoever set it approves it. The reason is in the run, its output and the audit log.
- **In the next window**: the run is scheduled and starts when the window opens. Scheduled runs can be cancelled until then.

Maintenance windows are set under **Policy**: a name, days of the week, a start and end time (an end before the start crosses midnight) and a timezone.

**How it runs:** the steps run in batches. The first step that changes something is the **canary**, run alone; the rest run *Batch size* at a time (default 3). After *Stop after failed steps* failed steps (default 1) the remaining steps are **stopped**.

What counts as failed, and stops the run:

- **failed**: the action failed (the agent, the package manager, a redeploy, a build or a Procedure) or did not finish within *Step time*, a backup gate failed or blocked it, a workload got worse afterwards (see **Health** below), or findings are still reported after the rescan;
- **rolled back** and **rollback failed**;
- **out of date**: the step no longer matches what was approved.

What does not count, and the run goes on:

- **excluded**: the plan excludes the step;
- **unchanged**: the step changed nothing. Every container runs the image it ran before, as when a pull finds the registry's tag still at the digest that runs and Compose leaves the container running. It is not checked for health, rolled back or rescanned. The step says the image still has the vulnerable packages and that no fixed image is published yet, and its findings are recorded as having no update with the fix, so the next plan waits on upstream for them. A container recreated from the same image is checked for health first. A package step is unchanged when the package manager upgraded and installed nothing: before and after the upgrade the agent asks it which version of each listed package is installed, and every one is still at the version it was. It is not checked for health or rescanned either, and it says which packages the server's repositories have no newer version of. (This needs an agent that answers fix checks, and apt, which reports the installed version; with other package managers the step goes on to the health check and rescan as before.) A package that was already at its fix, upgraded outside the plan, is rescanned, so its findings are verified;
- **manual**: WeManageIt redeploys none of its containers (Compose projects that are not saved Stacks), or it ran where it could and its findings stay open because excluded or unmanaged containers still run the image. A package step is manual when what it names cannot be upgraded in place: kernel packages whose name carries the kernel version (`linux-headers-6.12.69+deb13-cloud-amd64`, `linux-kbuild-6.12.69+deb13`, `linux-image-6.8.0-45-generic`), whose fix ships as the next kernel under a new name, or newer versions the package manager offered but held back. For the kernel it says what to do: upgrade the kernel metapackage (`apt-get dist-upgrade`, or `apt-get install` with the metapackages named after the kernel's flavour, such as `linux-image-cloud-amd64 linux-headers-cloud-amd64`), restart the server, then remove the old kernel packages. WeManageIt does not run these itself. (Where the fix check found the metapackages, the plan has an **Upgrade the kernel** step instead; see **Kernels whose package name carries the version** above.) An **Upgrade the kernel** step that installed the next kernel is manual too: its findings stay fix pending until the server runs the new kernel and the old kernel packages are removed by hand, and it says whether the restart is also left to you. The step lists what is left to do by hand;
- **skipped**: nothing to run, or its images are no longer in use where it was planned;
- **waiting on upstream**: the step ran, but no fixed image or package is published yet: a pull that found the tag still at the image that runs, or a package manager that offers nothing newer. It is labelled the same as a plan step that knew so beforehand. The pull itself still happens, since only a fix check made before the run can tell there is nothing newer;
- **no fix yet**: no fixed version exists for the findings, so there was nothing to run. These steps are shown together under **No Fix Available Yet**, with the servers and how many findings, each image or server once: one that another step also lists (excluded, say) is shown under that step;
- **restart needed**: installed, but the server runs the fix only after a restart the policy left to you (see above);
- **check this step** (`interrupted`): Core stopped while the step ran (see **When Core restarts** below), or the step stalled and was stopped (see **Time limits** below);
- **could not verify** (`unverified`): the step changed something and the workloads are healthy, but its rescan could not read what it changed (the new image's export or SBOM failed, the server's packages could not be read, or the rescan did not finish). Its findings are neither verified nor counted as still reported: they stay open until a scan reads the new image, and the step says which image failed and why. Check the image, or scan the server again.

A step that changes nothing is not a canary: the next step is. A canary fails only when it changed something and the result is unhealthy, or its findings are still reported after the rescan.

**Run status.** A run is judged by the findings it verified, not only by whether its steps failed. Its **targeted** findings are those of the steps it runs (excluded steps, and steps with nothing to run such as *No fix available* or *Mitigated*, are left out).

| Status | When |
|---|---|
| **Done** (`succeeded`) | No step failed and every targeted finding was verified |
| **Needs You** (`needs-you`) | No step failed, and something waits on a person: steps to do by hand, merge requests to merge, servers to restart, steps to check because they were stopped before they finished, or steps whose findings could not be verified |
| **Waiting on Upstream** (`waiting-upstream`) | No step failed or waits on a person, and findings wait for a fixed image or package to be published |
| **Partial** | Some targeted findings were verified but not all, or some steps failed while others did something |
| **No Fix Yet** (`no-fix`) | Nothing to run: every finding has no fixed version |
| **No Change** | No step failed and nothing was verified: images or Servers were already up to date, steps were excluded, or the images were no longer in use |
| **Failed** | Steps failed or rolled back, and none did anything |
| **Cancelled** | The run was cancelled |

A run is **Failed** only when a step failed or rolled back. The run header shows "*X* Of *Y* Findings Verified" with the status, and below it the findings it left, each counted once: **Waiting for Restart**, **Waiting on Upstream** and **No Fix Available**. A run with No Change says why in one line, such as "Nothing changed: 2 images were already up to date.", with each step's reason below. **Needs You** lists the steps left to do by hand, the merge requests waiting, the steps waiting for a restart, the steps to check and the steps whose findings could not be verified. Every step shows how many of its findings were verified and how many are still reported, including zeros. A package step lists only the containers whose health or image changed, or that are unhealthy or stopped afterwards, and says how many others run as before in one line. The API returns the same counts as the run's `summary` (`targeted`, `verified`, `outcomes` by step status, `failed`, `manual`, `proposed`, `restart`, `interrupted`, `unverified`, `needsYou`, `waitingRestart`, `waitingUpstream`, `noFix`, and `noFixTargets`, the no-fix group), worked out from the steps, so runs from before this version have them too. Their status stays as it was recorded.

**When Core restarts.** A run goes on after Core restarts, as long as no one stopped it:

- steps not started yet run as usual;
- a step Core stopped in the middle of is marked **check this step**, with what it recorded so far; it is not run again, and the run goes on with the next. If that step was the canary, the next step runs alone as the canary before the batches. The run ends **Needs You**, so someone checks that step's servers;
- a run someone cancelled stays cancelled, and one whose maintenance window has closed, that a change freeze now holds, whose plan's steps changed, or that was last active more than 3 hours before Core came back, ends **Failed** with the steps not run marked so;
- a step that could not be recorded as running (the database did not take it) is not started, so a restart never runs a step twice.

The run resumes as the person who started it (who has to still be an active administrator), and the audit log has a `vulnerability.remediation.resume` entry by `system`. A run Core does not go on with ends Failed with a `vulnerability.remediation.abandon` entry by `system`, outcome `refused`, giving the reason. Upgrading Core from the console is refused while a remediation run is changing servers: wait until it finishes, or cancel it, then upgrade.

A run's execution fails only when steps failed (or it was cancelled); a Needs You, Waiting on Upstream, No Change or Partial run without failed steps is a successful execution. Its output ends with one line, such as "Remediation Partial: 3 of 5 findings verified. 3 steps succeeded, 0 failed, were rolled back or stopped, and 2 changed nothing (no fix to install, left to do by hand, excluded or not in use).", a line saying how many steps could not be verified, if any, and a "Needs you" line when steps wait on a person.

**Time limits.** Every stage of a run has its own time, so a run never waits without end:

| Stage | Limit |
|---|---|
| The change itself | *Step time* (see below) |
| Health check | *Health wait* |
| An image export, while Docker sends nothing | 3 minutes, then it is stopped as stalled ("Docker sent no data for 3m0s, so the export was stopped"); the agent stops its side after 5 minutes |
| One image's export and SBOM | 30 minutes |
| Matching one SBOM against the advisory database | 10 minutes |
| Reading a server's packages and their SBOM | 30 minutes |
| A step's rescan | 60 minutes |
| A step that writes nothing to the output | The longest of *Step time*, *Health wait* and 30 minutes, plus 10 minutes (40 minutes with the defaults). A backup the backup gate runs first does not count as writing nothing |
| The whole run | 24 hours |

A step that writes nothing for its limit is stopped as stalled and marked **check this step**, saying how long it was quiet and what it recorded; if its rescan was what stalled, it is **could not verify** instead. A stalled step that stops when asked counts towards the failure limit, and the run goes on with the next step. One that does not stop within 2 minutes of being asked may still be changing its server (a rollback, for example, runs with its own time), so no other step starts: the steps left are marked not run, the run ends with that step to check, and its execution ends (and the plan can run again) only once the step has returned. Cancelling a run stops the step it is in at once, including an export or SBOM in progress.

**Output.** Image pulls show one line per image instead of each layer's progress: the line that ends the pull carries the layer count and size, such as "db Pulled (3 layers, 33.4 MB)". Lone durations and progress bars are left out, and Compose's warning that a file's `version` attribute is obsolete appears once per file. Automatic plans hold back after a Failed run, or a Partial run with failed steps, in the last 14 days.

Each step, on each server that uses the image or package set:

1. **Backup gate.** With *Backup no older than* set, the server needs a successful backup policy run that recent. With *Back the server up first when it has no recent backup*, its backup policies run now instead. Without a backup the step fails and nothing changes. The step records the policy and run ID it relied on.
2. **Before.** The state, image and health of the affected containers (for a server's packages, every running container on it).
3. **The action:**

   | Step | Action |
   |---|---|
   | Upgrade packages | The agent upgrades the listed packages with apt, apk, dnf or zypper (needs `-host-root` and `-os-updates`; see [AGENT-SETUP.md](AGENT-SETUP.md#vulnerabilities)) |
   | Update the image | Its changes: containers are recreated with the candidate's reference, pulled first and keeping their configuration, with the original kept stopped until the step is healthy; saved stacks get the new image in their Compose file (version-checked) and their services are redeployed with a fresh pull; rebuilt tags of stack services are redeployed with a fresh pull; apps run their plugin's update step; plugins are updated from their catalog. A merge request ends the step as **proposed**: it counts as done, and its findings are verified once it runs |
   | Deploy the fixed image | Each container or Compose service using the image is redeployed with a fresh pull of its configured tag |
   | Run the build again | The saved build runs, then the workloads are redeployed with its image |
   | Rebuild the image | Redeployed with a fresh pull, for images rebuilt elsewhere. The images are pulled first: a container outside Compose whose pull gets the image it already runs is not recreated at all ("the pull got … the image it already runs, so it is not recreated"), and a saved stack whose pulls all get the images its containers run is not redeployed ("the pull got the images its services already run, so the stack is not redeployed"): Compose does not run, so no container is recreated and the stack's files are not written again. The step then waits on upstream |
   | Any step | A Procedure chosen for the step runs instead, such as a GitOps deployment that changes an image tag. It runs as the run's requester. Substitutions are set on the plan and approved with it, like the override |

   Deployments during a run go through the deployment gate like any other.

   **Step time.** The change itself (a Compose up, which may wait for health checks or `depends_on` conditions, a container recreate, an upgrade, a build or a Procedure) gets *Step time* (default 30 minutes, 5–240). One that has not finished by then is stopped and the step fails with "timed out after 30m0s, the policy's step time", then rolls back. A run as a whole is not limited by the execution timeout under Settings; its steps' times bound it (at most 24 hours).

4. **Health.** Within *Health wait* (default 60 seconds), no container may be worse than before the step: one that ran must run again, and one that was healthy, had no health check or was starting must not be unhealthy, or still starting at the end of the wait. A container that was already unhealthy or stopped before the step does not fail it; the log names them ("Already unhealthy or stopped before the step, so its health check does not count them: …").
5. **Rollback.** If an image step leaves a workload unhealthy, or its redeploy fails, the previous image IDs are tagged again and the workloads are redeployed from them without pulling. A rollback gets *Step time* of its own, even when the step ran out of it or was cancelled. Stacks are redeployed with `--pull never` and without their *Pull before deploy* or *Build before deploy* steps, so a moving tag such as `:latest` is not pulled back to the new image. (Agents from before this version still pull before deploying.) A container recreated on its own keeps its original stopped as `wmi-backup-…`; once the step is healthy it is removed, and the log says "Removed wmi-backup-…, the stopped previous …" (or why it is kept). Containers given a new image are recreated with the reference they ran before, and the stopped originals are removed once they run again. Saved stacks get their previous Compose file back. App and plugin updates are not undone automatically; the step says to restore from its backup. The step is *rolled back*, or *rollback failed* with the reason. Package upgrades and Procedures are not rolled back automatically; the step says to restore from the recorded backup.
6. **Rescan.** What the step changed is scanned again: SBOMs are made only for the images its containers run now that they did not run before (and, for a package step, the server's packages); the server's other images keep the SBOMs they have, and an image whose export or SBOM already failed earlier in the run is not tried again in that run. The output is a few lines: what is rescanned, and the findings of the new SBOMs ("Matched 1 SBOM: 14 findings (0 new, 12 resolved)."). A step that ran a Procedure, which could change anything, rescans every image of the server. The scheduled and manual scans are unchanged: they read every image.
7. **Verify.** When the rescan could not read an image the step's containers run now, the step is **could not verify** and nothing is verified (see above). Otherwise a finding is **verified** when the rescan no longer reports it: either the scan resolved it where it still runs, or the old image is no longer in use and nothing that replaced it reports the same advisory and package. A finding the rescan resolved as *No Longer Deployed* is verified only on that second condition. Verified findings get a history entry with the run, the backup and the before and after states. Findings still reported stay open with a *Still reported* entry, and the step fails, unless excluded or unmanaged containers still run the image: then it is *manual*.

Each run keeps every step's backup, before and after states, rollback condition and result, and the findings verified or remaining. A verified finding that a later scan reports again is **reopened** and goes back to investigating, as before. Runs are executions (`vulnerability.remediate`), so their output, cancellation and history work like any other. A run whose execution ended without finishing it, as when Core restarts during a run, is marked failed when it is next read (and by the background check), and the steps it had not recorded are marked stopped: "Not finished: the run's execution ended before recording this step". Check the Server before running it again.

## Reports

The **Reports** tab, the API (`GET …/reports/{kind}?format=md|csv|json`) and the CLI give five reports:

| Report | |
|---|---|
| Summary | Evidence freshness, unresolved risk by priority, recovery readiness and the most urgent findings |
| Vulnerabilities | Every open finding with its priority, workflow, owner and due date |
| SBOM inventory | Every SBOM with its coverage, last scan and open findings |
| Backup coverage | Each server's backup policies and last successful backup (operators and administrators) |
| Remediation | Plans and runs with their outcomes, the findings each run verified of those it targeted, and the steps that need a person |

Every report starts with the same three parts:

- **Evidence freshness**: SBOMs scanned, stale and unsupported, the oldest scan and the advisory database's age.
- **Unresolved risk**: open findings by priority, overdue, known exploited, mitigated and exceptions expiring within 14 days.
- **Recovery readiness**: for each server, whether it has backup policies and whether its last backup is recent (none, never, failing, stale or ok).

Administrators send a report to the Alerters (`POST …/reports/{kind}/send`). It is an info-level *Vulnerability report* event in **Alerts**, sent to every Alerter whose rules include that type and the info level. With *Send the summary to the Alerters every week* on under **Policy**, the summary is sent each week at the chosen day, hour and timezone. Downloads and deliveries are audited.

```sh
wmi report summary --format md
wmi report vulnerabilities --format csv --out findings.csv
wmi report send summary
```

## AI drafts

AI drafts are off by default. An administrator turns them on under **Policy** with an Anthropic API key (`claude-opus-5-5` by default; the base URL can point to a compatible gateway). The key is stored encrypted and never returned.

| Draft | Where |
|---|---|
| Weekly infrastructure report | **Reports**, or each week with the weekly report when *Draft a weekly report too* is on |
| Triage | A finding's detail |
| Update risk | A remediation plan |
| Runbook | A remediation plan |

- **Grounded in evidence:** a draft is built only from collected evidence, taken from an allowlist of fields: findings, priorities and their rationale, workflow, exceptions, SBOM coverage, plans, runs and recovery readiness. Credentials, environment variables, Variables, registry and repository settings and Alerter settings are never sent, and references and URLs are redacted (`user:password@` parts and token-like parameters). The evidence sent is kept with the draft.
- **Advice only:** a draft never runs anything and changes no finding. Drafts start *not reviewed*; an administrator marks them reviewed or rejected. A plan still needs its own review before it runs.
- **Who:** operators and administrators ask for drafts and read them. Users limited to some servers (see below) cannot, because a draft can cover all servers.

## Access and retention

Viewers, operators and administrators keep the roles above. **Policy → Access** can also limit operators and viewers to some servers: they then see only those servers and the SBOMs, findings, gate decisions, exceptions, plans, runs and reports linked to them. Users not listed, and administrators, see everything. Backup catalogs, repositories and recovery downloads stay administrator-only.

SBOM downloads and report downloads are audited with the user. Image and SBOM names in reports and drafts have credentials redacted.

**Retention** under **Policy** removes old data at most once a day (0 keeps it forever):

| Data | Default |
|---|---|
| Resolved findings | 365 days |
| Scans (the latest of each SBOM is kept) | 180 days |
| Gate decisions | 365 days |
| Remediation runs | 730 days |
| AI drafts | 365 days |
| Sent reports | 365 days |
| Backup policy runs (the latest of each policy is kept; restic snapshots are not touched) | Kept |
| Idle remediation plans, then [archived](#clearing-old-plans) | Never archived |
| Archived remediation plans, deleted with their runs | Kept |

## Advisory data

Trivy's database lives in `DATA_DIR/vulnerabilities/trivy` on Core. It is about 1.5 GB, so leave space for it and a second copy while it updates.

The **Advisory Data** tab shows:

- the scanner and adapter versions
- when the database was updated, its next update, and when it arrived on Core
- where it came from
- the last refresh error

Each scan records the database it used.

- **Automatic downloads** happen when the database is due (Trivy publishes one every few hours), at most once an hour after a failure.
- **Refresh now** downloads it at once and rescans every SBOM, except those of images no server uses any more.
- **Database mirror** sets a registry repository to download from, such as an internal mirror of `ghcr.io/aquasecurity/trivy-db:2`.
- **Offline installations:**
  1. Turn off automatic downloads.
  2. Download the database elsewhere, for example `oras pull ghcr.io/aquasecurity/trivy-db:2`, which gives `db.tar.gz`.
  3. Upload it with **Upload database** (or `POST /api/vulnerabilities/database` with the file as the body).

  Uploads replace the database and rescan every SBOM in the same way. The source then records who uploaded which database.

SBOMs are always made without network access, using Trivy's offline mode. Java archives are identified from their metadata only, since the Java index is not downloaded.

Windows is matched by WeManageIt itself and not by Trivy. Microsoft's documents are downloaded with the database, and on a scan when they are older than a day. Upload them one month at a time where there is no internet access (`POST /api/vulnerabilities/intel?feed=msrc`).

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
| Look up common programs on Windows computers | Sends their names and versions to the National Vulnerability Database (on by default). Needs automatic downloads |
| Database mirror | Registry repository for downloads |
| Full Scan | Off, Daily (default) or Weekly: scans every reachable server on a schedule (see [Scans](#scans)) |
| Full Scan Time, Full Scan Day | When the full scan starts, in the instance time zone (default 03:00), and its day when weekly |

## API

See [API.md](API.md#vulnerabilities). Findings, fixes, SBOMs, downloads and reports are available to every role, within their server access; operators and administrators check for fixes and generate plans; scans, disputes, imports, settings, database changes, remediation runs and sending reports need an administrator.

## Not covered yet

- Notifications for each new or overdue finding. The [reports](#reports) can be sent on a schedule instead.

VEX statements are on [Supply Chain](SUPPLY-CHAIN.md#vex-statements), and Windows findings are described in [Windows computers](WINDOWS.md#vulnerabilities).

Live acceptance on real hosts and images is tracked as CVE-LIVE: real package upgrades, private registries, changed tags and digests, restored application data and closure after rescanning.

## Verification

- `internal/vulnscan` covers:
  - reading Trivy reports, from a real Debian report: aliases, backported fixed versions, provisional IDs, end of support, unsupported systems and language-only reports
  - merging advisories under their CVE, and the offline database upload
- `internal/vulnscan` `TestScanExport` gives Trivy exports as Docker writes them: a Docker archive, both formats (Docker 25), and the containerd image store's multi-platform index with attestations and only the local blobs, with and without `manifest.json`, and falls back to the OCI layout when Trivy cannot read the Docker archive. Exports Docker cut short (with its error appended, truncated, or empty) are refused with the reason. `TestTrivyError` keeps every error Trivy lists, and `internal/modules/vulnerabilities` `TestExportPath` asks API 1.48 and later for one platform.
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
- `internal/modules/vulnerabilities` `TestPrioritize` checks the score, buckets and rationale.
- `internal/modules/stacks` `TestDeployGate` checks that deployments run Compose pull and image listing, then deploy only when the gate passes.
- `internal/server` `TestVulnerabilityGovernance` covers:
  - KEV and EPSS feeds, downloaded and uploaded, and priorities with their rationale, criticality and exposure
  - coverage, workflow rules, owners and due dates
  - exceptions: approval by a second person, re-evaluation when the severity rises, expiry and revocation
  - deployment, Compose and build gates with exceptions and recorded decisions
  - remediation plans with a fixed image, mitigations and no-fix conditions
- `internal/modules/vulnerabilities` `TestNewerTags` checks which tags are updates of a versioned tag (tracks, suffix families, pre-releases, floating and date tags), and `internal/modules/registries` `TestRegistries` lists tags with the registry's credentials.
- `internal/server` `TestVulnerabilityCandidates` checks a fake engine and registry for fixes. It covers a patch tag that clears a finding, a minor tag that also adds a critical one, a rebuilt floating tag, pulls by digest and removal afterwards, fix states with recheck dates, and counts unchanged by candidates. Then a plan updates both containers, rolls back when they are unhealthy (to the previous reference, without pulling, removing the originals) and verifies the fix after the rescan.
- `internal/modules/vulnerabilities` `TestSetComposeImage` changes one service's image and nothing else (comments, quotes, CRLF), names variables instead of editing them, and refuses anchors, builds and multi-line values. `internal/modules/git` `TestCommitAndFiles` and `TestOpenRequest` branch from the deployed branch without changing it and open merge and pull requests on GitLab, GitHub and Gitea. `internal/pluginkit` `TestAppContributions` checks `apps` and `images`.
- `internal/server` `TestVulnerabilityStackFixes` fixes findings through what owns each image: a saved stack's Compose file (with a rollback that restores it), a merge request to the repository that owns a stack (fix pending, then verified by the scan after it runs), a Mailcow-like app's newest release (all its images in one step, not their own newer tags) and a plugin's catalog version (not a newer tag of its image).
- `internal/agent` `TestOSCandidates` asks apt, dnf, apk, zypper and pacman for candidates and compares them by the distribution's rules (newer, below the fix, nothing newer, no package), without changing metadata unless asked; `TestOSProcesses` finds replaced files on a fake `/proc` by unit, container and otherwise, limited to the packages' files, and PID 1's need for a restart; `TestOSRestart` restarts units (SSH last) and refuses ones that need a reboot; `TestOSInstallVersions` installs exact versions and simulates without `-os-updates`.
- `internal/server` `TestVulnerabilityHostFixes` fixes a server's packages through a real agent with a fake package manager, `/proc` and systemd: candidates compared by dpkg, a package the repositories cannot fix with OSV's note, an install of the exact versions, a restart of the service running the old library, verification, and the kernel fix waiting for a restart outside a window, verified once the server restarted.
- `internal/server` `TestRemediationReview` covers a plan before it runs: its summary (clears, remains with reasons, risk, downtime), a plan for one finding, dry runs that pass and that find a moved tag, approval in Approvals (only administrators, not the requester, rejection, review refused in that mode), an automatic rule that plans and schedules a patch tag for the next window, a step that went out of date, and the suggestions and rechecks of findings without a fix.
- `internal/server` `TestRemediationStuckRecreate`: a redeploy that never finishes fails after the step time with a message that says so, its rollback still runs with time of its own, and the run ends failed rather than cancelled by the execution timeout; a container recreated on its own has its stopped original removed once healthy; a run whose execution ended without finishing it is finished when read, and one still running is left alone. `internal/modules/stacks` `TestGitStackDeploy` checks that a rollback deploy skips pre-pull and build and runs `up --pull never`.
- `internal/server` `TestRemediationNoOpCanary`: a step whose pull finds the image that already runs ends **unchanged** with "No fixed image published yet", without a health check, rollback or failure; the next step is the canary and succeeds, the run succeeds, and the next plan has the image as **Waiting on upstream** instead of a step.
- `internal/server` `TestRemediationPackagesUnchanged` runs upgrade-packages steps through a real agent with a fake apt on a server with a container that was unhealthy before: versioned kernel packages end **manual** with the metapackages to install, an upgrade that installs nothing ends **unchanged** without a health check and the next step is the canary, an upgrade that changes a package succeeds although that container is still unhealthy, and one that makes a healthy container unhealthy fails. `internal/modules/vulnerabilities` `TestWorse`, `TestUnchangedPackages`, `TestKernelPackages` and `TestPackageQueries` check the health comparison, the unchanged and held-back outcomes, the kernel names and instruction, and the packages asked about.
- `internal/server` `TestRemediationKernelUpgrade` runs a kernel-upgrade step through a real agent with a fake apt and `/proc`, on a server with a container that was unhealthy before: the fix check asks about the flavour's metapackages and the plan has one **Upgrade the kernel** step with them and the command; apt offering nothing newer by the run is **unchanged** with nothing installed; with *Restart the server* **never** the restart and removal are hand steps and the findings stay fix pending, also after a scan while the old kernel runs; a restart into the old kernel fails the step; a restart into the new kernel leaves only the removal, and the scan after the old kernel packages are removed verifies the findings. No step removes a kernel package. `internal/modules/vulnerabilities` `TestKernelUpgrade` checks the kernel versions and flavours, the metapackages asked about (none on other package managers, none from agents that do not report the installed version), Ubuntu's metapackage versions, and the unchanged, held-back, installed-outside and old-kernel outcomes.
- `internal/server` `TestRemediationStaleInventory`: a container outside Compose whose pull gets the image it runs is not recreated and the step is **unchanged** ("Nothing was recreated"); a Compose container recreated under another name before the run is found by its project and service and redeployed; a container that is gone is *not in use now* and skipped, not failed; a tag running as two images is one step, both containers are replaced, and their stopped originals are removed. `internal/modules/vulnerabilities` `TestPinnedPlaces` checks that a Compose container recreated under another name is within the step's approval and another service is not.
- `internal/server` `TestRemediationUnmanaged` runs a plan on a server whose containers are partly managed elsewhere: a Compose project that is not a saved Stack excluded when the plan is made, one whose project the scan did not record left to a person by the dry run and the run, the canary moving on to the first step that changes something, a step a person excluded (review kept, audited), and including it again (back to draft, reviewed by someone else with four eyes).
- `internal/server` `TestVulnerabilityHostChurn` scans a server through a real agent with a fake apt: upgrades that leave packages affected keep their findings (changed, not resolved and new), only a replaced kernel package is new and resolved, kernel advisories count once per source package, and the dry run names the repository that fails its refresh and a package upgraded outside the plan. `internal/agent` `TestRepositoryProblems` reads failing repositories from apt, dnf, apk and zypper, and names apt's by their sources file. `internal/modules/vulnerabilities` `TestSplitPlaces` and `TestScanCounts` check exclusions and the counts.
- `internal/server` `TestRemediationLifecycle` runs the discovery-to-remediation lifecycle against a fake engine and scanner with known-vulnerable and fixed images. It covers:
  - mitigations that stay open with their residual risk, and a denied approval
  - runs refused for draft plans and outside maintenance windows, and an override with its reason
  - a failed backup gate that changes nothing, and a backup recorded as evidence
  - an update with before and after states, a rescan and verified findings, then the finding reopening when the vulnerable image returns
  - a rollback to the previous image when the workload is unhealthy, and a failed rollback
  - scheduled runs starting in their window
  - every report in each format, mitigated findings kept in the Vulnerabilities report, and sending to the Alerters
  - AI drafts against a local fake API: grounded evidence with no secrets, review, and access
  - server-scoped access and retention
- `internal/agent` `TestOSUpdate` checks the package manager commands, `-os-updates` and package name validation.
- `internal/modules/vulnerabilities` `TestWindow` and `TestRedact` check maintenance windows across midnight and timezones, and credential redaction.
- `node tests/vulnerabilities.mjs` drives the page, from a missing scanner to findings, evidence, disputes, mitigations, plans and their review gate, reports, SBOMs, advisory data, policy with windows, and settings.
