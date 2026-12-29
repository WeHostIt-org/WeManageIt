# Installing WeSecureIt

WeSecureIt is the Vulnerabilities edition of WeManageIt: scans of the images your containers run and of your servers' own packages, findings with priorities, exceptions and gates, the software inventory, and fixes behind approvals, as an app of its own. It is the same Core as the full WeManageIt, started as the `vulnerabilities` edition ([Editions](EDITIONS.md)), so it has the same sign-in, users and security, audit trail, alerts and notification channels, executions, Procedures and Schedules, in-app upgrades and database snapshots. It runs with Docker Compose: Core, its PostgreSQL database, and an agent on every Server whose packages you scan.

WeSecureIt makes every SBOM and runs every match itself, with [Trivy](https://trivy.dev), which its image carries. Images are read from Docker engines: the host WeSecureIt runs on through its Docker socket if you give it that, other hosts through their agents. A server's own packages are read by its agent.

## What You Need

- A Linux host with Docker Engine and the Compose plugin, for WeSecureIt.
- Access to `registry.wehostit.org`, the public registry of WeManageIt's images. It needs no login. The Compose file reads the registry from `WMI_REGISTRY`; its default is a placeholder that does not resolve, so set it as below.
- Port 9387 open to the people who use WeSecureIt and to the agents on your Servers. Agents connect out to WeSecureIt over HTTPS; no port needs to be open on the Servers.
- About 3 GB free in the `app-data` volume for Trivy's advisory database and a second copy while it updates ([Advisory data](VULNERABILITIES.md#advisory-data)).
- Internet access from WeSecureIt to Trivy's database and the KEV and EPSS feeds, or a mirror, or uploads (see [Scanning](#scanning)).

## Install

1. In a directory of its own on the host, download `compose.vulnerabilities.yaml` from the [public GitHub repository](https://github.com/WeHostIt-org/WeManageIt):

   ```sh
   curl -fLO https://raw.githubusercontent.com/WeHostIt-org/WeManageIt/main/compose.vulnerabilities.yaml
   ```

2. Next to it, create a `.env` file with the registry, and the version if you do not want `latest`:

   ```
   WMI_REGISTRY=registry.wehostit.org/wehostit_staff/wemanageit
   WMI_TAG=latest
   ```

   If you keep a copy of the images in a registry of your own, name that one. When the image names in your registry start with a prefix (`<registry>/wemanageit-server` instead of `<registry>/server`), also set `WMI_IMAGE_PREFIX`, here to `wemanageit-`. Pin a version (such as `1.30.0`) to upgrade by hand; `latest` can be upgraded in the app.
3. Create the database password, readable only by root:

   ```
   mkdir -p .secrets
   openssl rand -base64 32 > .secrets/db_password
   chmod 600 .secrets/db_password
   ```

4. Start it:

   ```
   docker compose -f compose.vulnerabilities.yaml up -d
   ```

5. Open `https://<host>:9387`. WeSecureIt serves HTTPS with a certificate from its own authority; set `TLS_HOSTNAMES` (the names and addresses people and agents use) or `TLS_ACME_DOMAINS` in `.env` as in [TLS](TLS.md). Set Up WeSecureIt asks for the setup token from the log:

   ```
   docker compose -f compose.vulnerabilities.yaml logs app | grep "setup token"
   ```

   and creates the first administrator.

WeSecureIt opens on Vulnerabilities. Settings → About says which app this is and what it runs. Copy `master.key` out of the `app-data` volume to somewhere safe: without it, the registry credentials WeSecureIt stores cannot be read.

## What the Compose File Runs

| Service | What it is |
|---|---|
| `app` | WeSecureIt: the `wesecureit` image, with Trivy, on port 9387. It has no access to the host's Docker engine unless you add `compose.docker.yaml` ([below](#other-machines-and-the-docker-engine)). Scans of this host's images without an agent, fixes that replace its containers' images and in-app upgrades need it. |
| `db` | PostgreSQL 18 with pgvector, the same image as the full WeManageIt's, reached only through a Unix socket. It holds the settings, users, SBOMs, findings, exceptions, plans and their runs. |
| `agent` | Only with `--profile agent`: the agent for this host, from the same `agent` image as every edition, reading the host's package databases. See [Enrol Agents](#enrol-agents). |

Unlike the full WeManageIt's `compose.yaml`, there is no bundled runner and no file-sharing port: WeSecureIt runs neither.

### Other machines and the Docker engine

Only this host can open port 9387 until `.env` says otherwise:

```sh
WMI_BIND=192.0.2.10                                # this host's address, or 0.0.0.0 for all of them
COMPOSE_FILE=compose.vulnerabilities.yaml:compose.docker.yaml   # only to give it this host's Docker engine
```

The second line is as much as root on this host, for everyone who administers it. `compose.docker.yaml` says what it does. With `COMPOSE_FILE` set, leave `-f compose.vulnerabilities.yaml` out of the commands here.

## Enrol Agents

Every Server whose own packages you scan, or whose images you scan without a Docker socket WeSecureIt can reach, needs the WeManageIt agent at the same version as WeSecureIt. Agents are listed under **Servers**, where administrators create onboarding keys and approve new Servers.

- `-host-root` lets the agent read the host's package databases (dpkg, apk and rpm, and the OS release files) for the inventory of its packages.
- `-os-updates` lets fixes install packages and restart the services and the server ([A server's own packages](VULNERABILITIES.md#a-servers-own-packages)). It needs the host's root mounted read-write. Without it, findings on packages are scanned and prioritised, but their fixes are left to you.

### This Host

The Compose file has an agent for the host WeSecureIt runs on:

1. In WeSecureIt, open **Servers** and choose **Create Onboarding Key**. Save the key, which is shown once:

   ```
   mkdir -p .secrets/agent
   nano .secrets/agent/enrollment.key   # paste the key
   chmod 600 .secrets/agent/enrollment.key
   ```

2. Open **Settings → Security → HTTPS Certificate** and copy the authority's SHA-256 fingerprint into `.env`, so the agent trusts WeSecureIt's own certificate:

   ```
   WMI_CA_FINGERPRINT=AB:CD:...
   ```

   With a publicly trusted certificate (`TLS_ACME_DOMAINS`), leave it out.
3. Set `AGENT_NAME` in `.env` for the name the Server is listed under (`security-host` by default). To let fixes install packages, uncomment `-os-updates` in the Compose file and change the `/:/host:ro` mount to `/:/host`.
4. Start it:

   ```
   docker compose -f compose.vulnerabilities.yaml --profile agent up -d
   ```

5. The Server appears under **Servers**, waiting for approval: check the fingerprint it printed in its log (`docker compose -f compose.vulnerabilities.yaml logs agent`) and choose **Approve**.

### Other Servers

On each other Server, create an onboarding key the same way, then either:

- run the agent in Docker with `compose.agent.yaml` ([Agent setup](AGENT-SETUP.md#docker-container)): set its `image:` line to `<your registry>/agent:<the same version as WeSecureIt>`, `-core=` to WeSecureIt's address, and mount the host's root with `-host-root /host` (read-write with `-os-updates`); or
- install it on the host with the one-line command from **Add Environment**, with host management and, for fixes, OS updates turned on ([Agent setup](AGENT-SETUP.md)).

**Change Agent Options** on a Server's card writes the command that turns these on later. Keep agents at WeSecureIt's version; **Settings → Updates & Platform → Versions** upgrades them after WeSecureIt.

## Scanning

1. Add the Docker engines to scan under **Servers**: this host as a **Local socket** (`unix:///var/run/docker.sock`, with `compose.docker.yaml`; [Connections](CONNECTIONS.md)), other hosts through their agents. Registries WeSecureIt should pull from for fixes go under **Registries**.
2. **Vulnerabilities** scans each Server's images, and its packages when its agent has `-host-root`, when their images change (on by default) and on demand. [Scans](VULNERABILITIES.md#scans) and [Reading results](VULNERABILITIES.md#reading-results) describe the results.
3. **Policy** sets priorities, due dates, triage rules and gates ([Prioritization](VULNERABILITIES.md#prioritization), [Gates](VULNERABILITIES.md#gates)); **Exceptions** records accepted risks.

Where the data comes from, all of it changeable under **Vulnerabilities**:

- **Trivy's advisory database** from Trivy's public default, `ghcr.io/aquasecurity/trivy-db:2`. **Database mirror**, in the page's settings, points it at your own mirror; without internet access, turn off automatic downloads and upload the database under **Advisory Data** ([Advisory data](VULNERABILITIES.md#advisory-data)).
- **Known exploitation (KEV) and EPSS** from CISA's catalog and the public EPSS feed, under **Policy → Exploitation Data**, where offline installations upload them.
- **OSV**, only with *Ask OSV* on, for where a package's fix is released.

## Fixes

WeSecureIt fixes findings in two ways only, each behind the plan's approvals, maintenance windows and health checks ([Remediation plans](VULNERABILITIES.md#remediation-plans), [Remediation runs](VULNERABILITIES.md#remediation-runs)):

- **Replacing a container's image** with a fixed tag or a rebuilt base, then recreating the container on its Server.
- **Installing host packages**, including kernel upgrades, through agents with `-os-updates`.

Everything else is left to a person, and Core enforces it as well as the app ([Editions](EDITIONS.md#enforced-by-core)):

- Containers that belong to a Compose project: the plan says which image to use, and you update the project yourself.
- Plans the full WeManageIt made keep all their steps, but steps that change stacks, propose merge requests, update apps or plugins, or run image builds end **manual** with *Not run* when the plan runs in WeSecureIt.
- **Procedure substitutions** are refused, and a plan that already has them must clear them before it runs.
- **A backup before each step** is not offered, because WeSecureIt takes no backups of your Servers. A *Backup no older than* gate set in the full WeManageIt fails closed with a message that says so; set it to zero under **Policy** to turn it off.

## Firewall

WeSecureIt includes [Firewall](FIREWALL.md): each Server's host firewall, blocked addresses, firewall events and, where
turned on, traffic, read through the agents, threat intel feeds, intrusion detection from the Suricata and Zeek
add-ons, and, each off until an administrator turns it on, WeManageIt's own rule table and Suricata rule files, active
response and Cloudflare changes. CrowdSec's decisions are one of its block
sources and active response bans through CrowdSec and Cloudflare; WeSecureIt has no Fail2ban module, so Fail2ban's
bans are neither a source nor a way to ban.

## Detections

WeSecureIt includes [Detections](DETECTIONS.md): detection rules over the firewall's security events, sampled traffic
and the audit trail, imported from Sigma or written here, whose hits raise alerts. WeSecureIt runs no Observe, so rules
over logs (several starter rules among them) wait for their source and say so.

## File Integrity

WeSecureIt includes [File Integrity](FILE-INTEGRITY.md): on the Servers where you turn it on, the agent reports
changes to system files, SSH keys, scheduled jobs, services, sudo rules, users and groups, kernel modules and
containers with host access, as metadata and hashes, never file contents. Detection rules over these changes raise
alerts.

## Cases

WeSecureIt includes [Cases](CASES.md): security investigations with a timeline of hits, alerts, stored records, notes,
tasks and files, response targets and exports. WeSecureIt has no Incidents, so Cases there do not link to one.

## Assessments

WeSecureIt includes [Assessments](ASSESSMENTS.md): on the Servers where you turn it on, the agent's read-only facts
are checked against hardening packs (SSH, kernel settings, Docker, sudo, file permissions, time and audit rules), with
scores, a daily trend, exceptions and a ranking of Servers by risk that joins vulnerabilities and exposure findings.
WeSecureIt has no Compliance pages, so exceptions are asked for on Assessments and approved on **Approvals**.

## Hunting, Coverage, Secret Scanning and Security Reports

WeSecureIt includes [Hunt](HUNTING.md) over security events, traffic, the audit trail and file changes, with saved
queries, pivots, exports and rules made from hunts; the ATT&CK **Coverage** tab of [Detections](DETECTIONS.md#coverage);
and the [security digest](SECURITY-REPORTS.md), downloaded or sent to the Alerters. [Secret Scanning](SECRET-SCANNING.md)
reads Observe's logs, which WeSecureIt does not keep, so its page says the scanner is not available there.
The [behaviour detectors](SECURITY-BEHAVIOUR.md) run there too, over flows, DNS records from the IDS add-ons and
sign-ins, with Flow Replay in Hunt and the offline `wmi security hunt`.

[Secrets](SECRETS.md) lists the passwords, keys and tokens WeSecureIt keeps, such as registry passwords and API keys, with
what uses them and what needs attention.

Detections' [Retention](DETECTIONS.md#retention) tab and the read-only [`wmi security`](CLI.md) commands work in
WeSecureIt as in the full WeManageIt. WeSecureIt serves no MCP endpoint, so the
[MCP tools](MCP.md#read-tools) for Security analytics need the full WeManageIt. See
[Security analytics](SECURITY-ANALYTICS.md) for how the parts fit together and what is off by default.

## CrowdSec

WeSecureIt reads CrowdSec on every agent-managed Server and on Local APIs you connect, with Ban, Unban and alerts:
see [CrowdSec](CROWDSEC.md). Intrusion Protection shows CrowdSec only, since WeSecureIt has no Fail2ban.

## Update Proposals

[Update proposals](UPDATE-PROPOSALS.md) finds newer versions of the images your Servers' containers pin, with the known vulnerabilities of what runs now, and applies one after your review. A container that is not healthy afterwards gets its previous image back. Git repositories and Compose Stacks as sources are in the full edition only.

## Supply Chain

[Supply Chain](SUPPLY-CHAIN.md) searches the components of everything you scan, checks who signed your images, reports licences, and takes VEX statements that suppress findings which do not matter. Its deployment rules cover containers created through WeSecureIt; Compose Stacks are in the full edition only.

## What WeSecureIt Leaves Out

WeSecureIt has every part of the full WeManageIt's Vulnerabilities except those that only other parts use:

- **Fixes through other parts**: Compose stacks, Git merge requests, app and plugin updates, image builds and Procedure substitutions (see [Fixes](#fixes)).
- **Backups of your Servers** and the backup coverage report. WeSecureIt's own database snapshots stay, under **Backups → Core Database**.
- **The build gate**, since WeSecureIt runs no image builds.
- **Containment through plugins**, such as ingress rules.
- **Container terminals and moves** to another Server; **Run a Command** stays.
- **Procedure steps of other parts**, such as deploying a stack. Procedures keep image pulls, vulnerability scans and the Core database backup.
- **Pages of other parts**: stacks, image builds, Image Updates, Git, hosts, monitors, Fleets and plugins. A Server's page shows its overview, containers, images and software.

## Upgrades

- **In the app** (with the Docker socket mounted and `WMI_TAG=latest`): **Settings → Updates & Platform → Versions**. WeSecureIt installs only the newest signed `wesecureit` image of the release, the same way the full WeManageIt does ([Upgrades](UPGRADES.md#in-app-upgrades)). Then upgrade the agents from the same page.
- **By hand:** set `WMI_TAG` to the new version, then

  ```
  docker compose -f compose.vulnerabilities.yaml pull
  docker compose -f compose.vulnerabilities.yaml up -d
  ```

  (add `--profile agent` to both when this host runs the agent).

Each version of WeSecureIt is released together with WeManageIt, under the same version number; the [upgrade notes](UPGRADES.md#upgrade-notes) apply to both. Upgrade outside maintenance windows, so no remediation run is interrupted by the restart.

## Move to the Full WeManageIt

WeSecureIt and the full WeManageIt share one database schema, so you can move up on the same database and keep everything: SBOMs, findings, exceptions, policies, plans and runs, Servers and their agents, registries, users and alerters.

1. Take a database snapshot first: **Backups → Core Database → Back Up Now** ([Database backup and restore](BACKUPS.md)).
2. In `.env`, add

   ```
   WMI_IMAGE=server
   ```

   which runs the full WeManageIt's `server` image instead of `wesecureit`. (Setting `WMI_EDITION=full` with the `wesecureit` image also works, but that image lacks the tools some parts need, such as Helm and kubectl.)
3. `docker compose -f compose.vulnerabilities.yaml up -d app`.

The full WeManageIt opens on Overview, with every part available; the parts WeSecureIt did not run start empty, and every kind of fix, Procedure substitutions and the backup before each step are available again. Agents keep their identities and need no change. The bundled runner and file sharing's SFTP port are in the full WeManageIt's `compose.yaml`; add them from there if you need them. In-app upgrades then follow the `server` image.

### Moving Back

Setting `WMI_IMAGE` back to `wesecureit` works, on the same database, and deletes nothing. When the full WeManageIt left data WeSecureIt does not run (such as stacks, Actions, uptime monitors or workspaces), WeSecureIt logs a warning at start-up and shows an **Inactive data** warning in Instance health until an administrator acknowledges it. That data stays in the database, inactive, and is active again when you move back up ([Switching Editions](EDITIONS.md#switching-editions)).

Before moving back, check:

- **Remediation plans** with steps through stacks, Git, apps, plugins or builds: those steps end **manual** in WeSecureIt, and Procedure substitutions must be cleared before a plan runs.
- **Policy**: a *Backup no older than* gate fails closed in WeSecureIt; set it to zero if you rely on automatic runs.
- **Procedures** with steps other than image pulls, scans and the Core database backup: they stop running until those steps are removed.
