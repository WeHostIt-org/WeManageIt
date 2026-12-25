# Using Pterodactyl with WeManageIt

WeManageIt does not replace Pterodactyl, and nothing is migrated. The panel and its Wings nodes keep running your game servers. The [Pterodactyl plugin](PLUGINS.md#pterodactyl) reads the panel and works on its servers from here.

## What goes where

| You want to | Where |
|---|---|
| Make eggs, give customers their panel, run the servers | Pterodactyl |
| See servers, nodes, limits and live usage next to your other infrastructure | The plugin's page |
| Start, stop, suspend, back up or reinstall a server with an approval and an audit trail | The plugin's actions; each kind is off until you turn it on |
| Watch the machines the nodes run on | A WeManageIt [agent](AGENT-SETUP.md) on each node, [Monitoring](MONITORING.md) |
| Check that a game server answers | A game server [monitor](STATUS.md) |
| Back up the panel's database and the nodes' disks | [Backup policies](BACKUP-POLICIES.md) |
| Tell players about an outage | [Status pages](STATUS-PAGES.md) |

## Steps

1. Install the plugin from the Marketplace.
2. Make an Application API key in the panel, and a Client API key for live usage. Add a connection for the panel. A panel on a private address needs **Panel Is On A Private Network**.
3. Give people the plugin's rights they need. Leave actions off that nobody should use from here.
4. Install an agent on each node to see the machine too. Keep **Restrict Docker** on: Wings manages the game servers' containers, and WeManageIt should not.

## What is different

There is no import of servers, eggs, allocations or panel users, because the panel stays in charge of them. Changes made in the panel show here after the next read, at most five minutes later.
