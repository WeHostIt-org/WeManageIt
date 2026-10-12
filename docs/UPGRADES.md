# Upgrades and telemetry

**Settings → Versions** shows the version Core runs, the newest release, and the version and platform each agent reported (older than Core, current, or newer). Agents report their version with every request to Core.

The newest release comes from a **release feed**: an https latest-release API in GitLab's or GitHub's format, the project's by default. **Check now** asks it once; **Check for a new release daily** asks it once a day (off by default). The request is a plain `GET` with nothing about the installation: no version, address or identifier is sent.

## Anonymous telemetry

**Settings → Anonymous telemetry** is **off** unless an administrator turns it on. When on, Core sends one report a week to the collector (an https address; the project's by default, or your own) as JSON, at most 4 KB. **Show what is sent** displays the exact report first, and **Send now** sends one. The whole report:

```json
{
  "schema": 1,
  "installation": "a random UUID, made when telemetry is turned on",
  "version": "1.4.0",
  "os": "linux",
  "arch": "amd64",
  "database": "postgresql 18",
  "counts": {"environments": "6-20", "agents": "2-5", "stacks": "21-100", "users": "2-5",
             "backupPolicies": "6-20", "repositories": "2-5", "procedures": "6-20"},
  "agentPlatforms": {"linux/amd64": "2-5", "linux/arm64": "1"},
  "features": {"backups": true, "kubernetes": false, "proxmox": true, "singleSignOn": false,
               "vulnerabilityScans": true, "alerters": true}
}
```

Counts are ranges (0, 1, 2–5, 6–20, 21–100, 100+), never exact numbers. The report never includes names (of servers, stacks, policies, repositories or people), addresses, host names, credentials or secrets, backup contents or snapshots, vulnerability findings or package inventories, logs, or anything from the managed servers. Turning telemetry off stops it and forgets the installation ID; turning it on again makes a new one, so reports before and after cannot be linked. Turning it on and off is recorded in Activity. `TestTelemetry` checks that nothing is sent while it is off and that a report from an installation with named servers, policies and repository secrets contains none of them.

## Compatibility

- **Core first, then agents.** Core works with agents of its own and earlier versions: when an older agent lacks something new, the feature says the agent needs upgrading (for example *"This server's agent predates restarts"*) and everything else keeps working. Agents newer than Core are not supported; upgrade Core before them.
- **Database migrations run forward only**, when the new Core starts. To go back, restore the database snapshot taken before the upgrade and start the previous version (see [Database backup and restore](BACKUPS.md)).
- Core runs as one instance (its job dispatcher holds a lock), so upgrading Core is a short interruption, usually under a minute. Agents keep their workloads running and reconnect on their own; scheduled work waits and runs when Core is back.

## Upgrading Core

1. **Read the release notes** for the new version, from the link on Settings → Versions.
2. **Check it is healthy now:** `GET /readyz` answers 200 (see [Health probes](API.md#health-probes)), and nothing important is running in **Executions**. Pause the queue there to let running work finish first.
3. **Back up the database** and keep the copy off Core: `wmi backups create` then `wmi backups download latest --out pre-upgrade.sql.gz` (or **Backups → Core database → Back up now** and download it). Keep `master.key` too.
4. **Upgrade:** with Docker Compose, set `WEMANAGEIT_IMAGE` to the new version (or keep the major tag) and run `docker compose pull app && docker compose up -d app`. For a native install, replace the binary and the web directory and restart the service.
5. **Wait until ready:** poll `/readyz` until it answers 200 (`docker compose ps` shows the container healthy, since the image's health check uses it). If it stays 503, its checks say what is wrong.
6. **Verify:** sign in, Settings → Versions shows the new version, **Servers** are online, and resume the queue if you paused it.

If the new version does not become ready: stop it, restore `pre-upgrade.sql.gz` with the previous image (`docker compose run --rm --entrypoint wmi app admin database restore pre-upgrade.sql.gz --yes`), and start the previous version.

## Upgrading agents (rolling)

Upgrade agents one server at a time, so only one server is ever between versions:

1. On Settings → Versions, pick a server whose agent is **older than Core**. Avoid one with backups or deployments running (Executions).
2. Upgrade it: for the container agent, `docker compose -f compose.agent.yaml pull && docker compose -f compose.agent.yaml up -d`; for a native agent, replace the binary (or the [platform archive](AGENT-SETUP.md#platforms), which brings matching restic and rclone) and restart the service. The identity file is kept, so it reconnects as the same server.
3. **Check it** within a minute: the server is online in **Servers**, and Settings → Versions shows it current. Run something small on it, such as a backup policy's **Run now**, before the next server.
4. Repeat for the next server.

An agent that does not reconnect keeps its old identity; check its log, and restart the previous binary if needed. Its workloads were never stopped.

## Verification

`internal/modules/versions` tests version ordering, including development builds. `internal/server` `TestVersions` shows Core's and an older agent's versions, rejects a non-https feed, and checks a GitLab-format feed without sending anything else. The browser checks cover Settings → Versions. Upgrading real installations, including database migrations between released versions, is part of release acceptance (`RELEASE-LIVE`).
