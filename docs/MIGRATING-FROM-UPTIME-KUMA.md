# Migrating from Uptime Kuma

**Status → Uptime Import** brings monitors, notifications, tags, proxies, maintenance windows and status pages, and the heartbeat history if you want it. [Importing](IMPORT.md#uptime-kuma) lists every field; this page is the order to do things in.

## What becomes what

| Uptime Kuma | WeManageIt |
|---|---|
| Monitor | [Monitor](STATUS.md) of the same type |
| Push monitor | Push monitor with the same token: change only the host in the address |
| Notification | [Alerter](ALERTS.md) that receives uptime alerts |
| Docker host | Environment, or a [socket proxy](STATUS.md#docker-socket-proxy) |
| Maintenance | [Maintenance window](STATUS.md#maintenance) |
| Status page and its domains | [Status page](STATUS-PAGES.md); a domain waits until its DNS is checked |
| Users, 2FA and API keys | Not copied: accounts, rights and keys are WeManageIt's own |

## Steps

1. Choose the source. The **live connection** brings the most, and is the way for Kuma 2.x on SQLite. A 1.x **backup file** has no status pages or history.
2. Open **Status → Uptime Import** and read the plan. Map Docker hosts, and the address of an Apprise server if you used Apprise.
3. Tick **Create monitors paused**, and **Also read heartbeat history** if you want uptime over 30 days and a year to start with Kuma's numbers.
4. Apply. Send a test from each Alerter.
5. Pause the monitors in Kuma and resume them here.
6. Move push clients and status page domains, then stop Kuma.

**Export for Kuma** on the same page writes a Kuma 1.x backup, so the way back stays open.

## What you gain

Checks from several places at once with [vantage points](STATUS.md#vantage-points), so one bad network path is not an outage. A monitor that goes down can open an [incident](INCIDENTS.md) and page whoever is on call.

## What is different

- Checks run every 20 seconds at most. Shorter intervals become 20.
- WeManageIt needs PostgreSQL and Valkey. When uptime is all you need, [WeMonitorIt](WEMONITORIT.md) is the same Status workspace as an app of its own, but it is still more to run than Kuma's one container.

## What does not come over

A logo on a status page (upload it again), Kafka monitors with AWS IAM, and notification kinds without a destination here, which the plan names.
