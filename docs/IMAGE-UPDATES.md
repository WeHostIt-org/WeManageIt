# Image updates

WeManageIt watches the images your containers run and tells you when their registries serve something newer under the same tag, such as a rebuilt `nginx:1.27` or `postgres:16`. Where you choose, it then redeploys containers and Compose stacks with the new images.

To move to a newer version (`web:1.4.0` to `web:1.5.0`) instead of a newer build of the same tag, use [Update proposals](UPDATE-PROPOSALS.md).

## How a check works

A check looks at every Docker environment, or one when started from a Procedure step or for a single environment. For each image reference a container runs, such as `ghcr.io/team/web:1`:

1. It asks the registry for the digest the tag points to now. It uses matching [registry](REGISTRIES.md) credentials, or anonymous access. Nothing is pulled.
2. It compares that digest with the digest of the image each container actually runs. Containers started before a newer image was pulled count as outdated.
3. It records one result per reference, with the containers that use it:
   - **Update available**, with the containers still on the older digest;
   - **Current**;
   - **Built locally**: no registry digest to compare;
   - **Check failed**, with the registry's error.

Containers run by image ID or pinned to a digest (`image@sha256:…`) are skipped, because there is nothing to follow. At most 100 references are checked per environment and run. Kubernetes clusters are not checked.

A Server is also checked straight after **Pull Images** on one of its Stacks (asking the registries again), and after every Stack deploy, which compares what now runs with the digests the last check found without asking registries. A service recreated on a pulled image stops showing an update as soon as its deploy finishes. See [Pulling images](STACKS.md#pulling-images).

## Backup gate

With the [backup gate](BACKUP-POLICIES.md#backup-gate-before-updates) on, updates first check that the data of the containers they replace is backed up and verified. In *warn* the update goes ahead and its event says what is missing; in *block* it waits: an update on request is refused with why, and an automatic one is recorded as *blocked* and tried again at the next check.

## Floating and untagged references

Comparing digests tells you that a tag moved; it does not tell you that the reference was risky to begin with. Each image is also classified by how firmly its reference names what runs:

| Reference | Such as | Flagged |
|---|---|---|
| Pinned to a digest | `nginx@sha256:…`, `nginx:1.27@sha256:…` | No |
| A specific version | `redis:7.2.4`, `traefik:v3.0.4`, `app:2024.06.1`, `ubuntu:noble-20240605`, `sha-1a2b3c4` | No |
| A floating tag | `latest`, `stable`, `main`, a major version (`postgres:16`, `postgres:16-alpine`), a minor version (`node:20.11`), a codename (`debian:bookworm`) | Yes: it moves to new releases |
| No tag | `nginx` | Yes: it means latest |

Flagged images show **Floating tag** or **No tag** with why, and, when the registry digest is known, the reference pinned to it (such as `nginx:latest@sha256:…`). Paste it into the stack or container to run exactly that image until you choose to update. The page also counts flagged images. A flagged image can still be current; the flag says a redeploy could run a different release than the one checked.

## Schedule and notifications

The scheduled check is **on by default**, every 6 hours, for every Docker environment. Change the frequency (15 minutes to a week) or turn it off under **Infrastructure → Image Updates → Schedule and Notifications**.

Scheduled checks run as executions:

- **Who they run as:** the administrator who last saved the settings, or the longest-standing active administrator until someone does.
- **Where they appear:** under **Executions**.
- **Replicas:** with several Core replicas, each run starts once.

**Check Now** (administrators) runs the same check immediately. Operators can still use the per-environment **Check for Updates** on the **Images** page.

When a check finds an update for the first time, it records it in **Recent Activity**. If a **notification webhook** is set, it also posts JSON to that address:

- `text` (and `content`) carries a readable summary, which Slack, Mattermost and Discord incoming webhooks accept;
- `updates` lists each environment, image, new digest and outdated containers.

Each new digest is notified once. The address is encrypted and never shown again.

## Automatic updates

Turn automatic updates on per container or per saved Compose stack, with the checkbox next to the image. Each check that finds a newer image then queues a redeploy:

- **Containers** are recreated with the image pulled again and their current configuration (environment, command, ports, volumes, restart policy and the settings WeManageIt does not edit). It is the same replacement as **Edit / redeploy**, with its revision check, so a container changed in the meantime is left alone.
- **Compose stacks** run `docker compose up -d --pull always` for the services whose images changed, or for every service when the Stack's **Full stack** setting is on ([Stack settings](STACKS.md#updates-polling-and-webhooks)). **Services excluded** from a stack are never updated automatically; list them under **Automatic Updates** or in the Stack's **Ignore services during auto update**. Stacks managed by an agent need an upgraded agent to pull; older agents deploy without pulling.

Each container or stack is updated once per new set of digests. A target that is busy with another operation is retried at the next check. Updates run as the administrator who turned them on, and stop with a recorded reason if that person is no longer an active administrator. Containers of Compose projects that are not saved as stacks can't be updated automatically.

**Update Now** queues the same redeploy immediately. For a stack, it updates every service except the excluded ones.

## Health checks and rollback

Every update, on request or automatic, records which image each affected container runs (for a stack, its containers of the updated services), redeploys, and then watches the containers for the **health window** (60 seconds by default, 0 to 1800, under **Schedule and Notifications**):

- each container that was running must keep running;
- none may report *unhealthy* from its Docker health check, or still be *starting* when the window ends;
- containers whose health checks all report *healthy* end the window early.

0 seconds turns the health check off: the update is kept as it is, the activity says that its health was not checked, and [update proposals](UPDATE-PROPOSALS.md) are not applied automatically.

When that fails, or the redeploy fails after replacing containers, the update is **rolled back once**: each previous image is tagged with its reference again (images pinned by digest or run by ID are already exact), the container or services are redeployed without pulling, and the update checks that the previous images run again. The activity shows *updated*, *rolled-back* or *rollback-failed* with why, and the execution's output has every step. A redeploy that fails without changing anything is recorded as *failed*.

## Data decisions after a rollback

A rollback restores images and configuration, not data. When the new version ran with write access to a volume or bind mount (read-only mounts and the Docker socket don't count), it may have changed that data, for example with a schema migration the previous version can't read. The rollback then leaves a **data decision**:

- **Keep the Data** as the new version left it, or
- **Restore From Backup**, from a snapshot taken before the update (Backups → Snapshots, as a reviewed restore). The decision records this; the restore itself is the reviewed restore, so you see what it replaces first.

Until it is decided, **Update Now** is refused and automatic updates of that container or stack are held back. Decisions, with who made them and an optional note, are listed on the page under **Data Decisions After Rollbacks** and in the activity. With the [backup gate](#backup-gate) on, the data had a verified backup before the update ran.

## Procedures

The **Check image updates and apply automatic updates** step checks the selected environments, or those matching tags, and applies their automatic updates. Combine it with other steps, such as a backup first, and run it from a schedule for your own update windows.

## Dashboard and API

Dashboards can show an **Image updates** widget with the images and containers that have updates. The Infrastructure **Overview** counts waiting image updates and lists them under **Needs Attention** ([Infrastructure Overview](MONITORING.md#infrastructure-overview)).

API routes:

- `GET /api/image-updates`: settings, results, policies and the last 50 events. Everyone can read it.
- `PUT /api/image-updates/settings`: current `version` required, plus `notifyUrl` or `clearNotify`, and `healthSeconds` (kept when left out).
- `POST /api/image-updates/check`: optional `environmentId` and `apply`; returns 202 Job.
- `PUT /api/image-updates/policies` and `DELETE /api/image-updates/policies/{id}`: `kind` container (`target` is the name, with `environmentId`) or stack (`target` is the stack ID, with `excluded` and `fullStack`).
- `POST /api/image-updates/apply`: returns 202 Job; 409 while a data decision is pending.
- `POST /api/image-updates/decisions/{id}`: `decision` keep or restore, optional `note`; 409 once decided.

Changes are for administrators. `GET /api/summary` includes `imageUpdates`. See the [OpenAPI contract](openapi.json).

## Not included

- Notifications other than one webhook, such as email or per-user channels.
- Checking Kubernetes workloads.
- Version-tag discovery: checks follow the tag a container already uses, such as `1.27`, and do not suggest moving to `1.28`. [Vulnerabilities](VULNERABILITIES.md#fixes-for-findings) does look for newer tags, for images with findings, and offers them when they fix something.

## Verification

- `internal/server` `TestImageUpdates` uses a TLS engine and a private registry. It covers:
  - default settings, validation, versions and the hidden webhook address;
  - recorded states (available, current, local, skipped pinned digests) with targets;
  - one notification, and automatic updates of a container (pull, same configuration) and a stack's changed service with another excluded;
  - no repeats, the scheduled check, a Procedure step, update now and the summary;
  - events and access;
  - an update that turns unhealthy, rolled back by tagging the previous image and redeploying without pulling, with a data decision that holds back updates until it is made.
- `web/tests/backup-policies.mjs` covers the health window and deciding a pending data decision.
- `web/tests/updates.mjs` (`npm run test:updates`) covers:
  - the schedule and webhook, check now with a notification, and automatic-update toggles with excluded services;
  - update now and the activity list;
  - the dashboard card and the Procedure action;
  - viewer limits and the 390px layout.

Live acceptance (`IMGUP-LIVE`) still requires:

- real registries (Docker Hub rate limits, GHCR, ECR) and multi-architecture images;
- redeploys on real engines and agents, including health checks and rollbacks of real containers and stacks;
- webhooks of real chat services.

## In the desktop app

The desktop app's **Image Updates** page is the same page: the counts, the images table with automatic updates and **Update Now**, Schedule and Notifications, Automatic Updates with excluded services, data decisions and Recent Activity all work in the app, without opening a browser. See [the desktop app](DESKTOP.md).
