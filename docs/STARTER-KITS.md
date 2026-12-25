# Starter kits

A starter kit gives you something to begin with: a dashboard, a set of alert rules and, where it helps, a template to deploy. They are on **Settings → Updates & Platform → Starter Kits**.

| Kit | Dashboard | Alert rules | Template |
|---|---|---|---|
| Docker Host | Servers, busiest and largest containers, restarts, disks, open alerts | Container restarts and memory, CPU, memory, disk, out of memory, failed services | |
| Game Host | CPU, memory and network of each game server, restarts, monitors | Container restarts and memory, CPU, memory, disk, overheating | Minecraft Java Server |
| Small Business | Availability, response times, age of the oldest good backup, disks | Backup failed or late, disk, certificate files, restart needed | Nextcloud |

## Use a kit

1. Choose **Add Dashboard**. It becomes a dashboard of your own that you can change.
2. Choose **Add Alert Rules**. Rules another kit already added are left out. They appear in Observe under **Alert Rules** and cover every server you can see.
3. If the kit names a template, find it in **Infrastructure → App Templates**, fill in its values and deploy it.

Then decide who hears about the alerts: [Notifications](NOTIFICATIONS.md).

Nothing a kit adds depends on the kit. Change or delete any of it like anything else.

## Good to know

- The limits, such as 90% of a disk, are common starting points. Change them in the rule.
- **Backup Late** means two days without a good run. For a weekly policy, raise it.
- A rule for something a server does not report stays quiet.
- The dashboards are also among the templates when you make a new dashboard.
- The Minecraft template starts only after you accept the game's EULA yourself, and lets in only players on its whitelist.
- The Nextcloud template serves plain HTTP on its port. Put an HTTPS reverse proxy in front before people use it.
