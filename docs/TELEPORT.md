# Teleport

[Teleport](https://goteleport.com) is an optional access path. Connect a Teleport cluster and WeManageIt can:

- **Servers**: match Teleport nodes to Servers and show each Server's Teleport nodes, sessions and recordings.
- **Terminals**: open Server terminals through Teleport's proxy, as the signed-in person's own Teleport user, so Teleport's roles, locks and session recordings apply.
- **Access Requests**: answer Teleport access requests in **Approvals**, with approval rules per role or resource.
- **Audit and Observe**: read Teleport's audit log into **Audit** (sign-ins, sessions and access changes) and every event into **Observe** logs, labelled with the Server.

Nothing else depends on it: Servers, host shells, Approvals and Audit work the same without Teleport. Connect clusters on **Settings → Security → Teleport** (administrators). Only the root cluster is used; leaf clusters are not reached.

## Set up Teleport

WeManageIt needs a Teleport identity with a role of its own. The **Connect Cluster** dialog shows each step with your proxy address filled in (**Set Up Teleport for WeManageIt**); the API serves the same snippets at `GET /api/teleport/setup?proxy=<host:port>`.

1. Create the `wemanageit` role. Each rule is needed by one **Use For** switch; leave out the ones you will not turn on:

   ```yaml
   kind: role
   version: v7
   metadata:
     name: wemanageit
   spec:
     allow:
       rules:
         - { resources: [node], verbs: [list, read] }                    # Servers
         - { resources: [access_request], verbs: [list, read, update] }  # Access Requests
         - { resources: [event, session], verbs: [list, read] }          # Audit and Observe
       # Terminals as the signed-in user: the users and roles WeManageIt may
       # act as. Narrow both to what you want reachable from WeManageIt.
       impersonate:
         users: ['*']
         roles: ['access']
       # Terminals as WeManageIt: the logins the bot itself may use.
       logins: []
       node_labels:
         '*': '*'
   ```

2. Create a bot that holds it: `tctl create -f wemanageit-role.yaml`, then `tctl bots add wemanageit --roles=wemanageit`.
3. Run **tbot** (Teleport Machine ID) next to Core with an `identity` output in `/var/lib/wemanageit/tbot`, and give Core read access to that folder. The dialog has a Compose service, a systemd unit and Helm values. tbot renews the identity about every 20 minutes; Core reads the file again each time it changes.

Instead of tbot you can upload an identity file made with `tctl auth sign --format=file`. Core stores it encrypted and never shows it again, but it does not renew: connect again before it expires (Core raises an alert an hour before).

## Connect a cluster

**Settings → Security → Teleport → Connect Cluster**: a name, the web proxy address (`teleport.example.org:443`), the identity (tbot's file path or an upload) and **Use For**. Core connects before saving and checks what the identity's role allows: a switch the role does not allow, or any switch while Core cannot reach Teleport, is refused with the reason. Connecting and changing a connection need a recent sign-in.

Each connection shows its state (**Connected**, **Unreachable**, **Identity expiring**, **Checking** or **Disconnected**), the cluster and version, the identity and its expiry, how many nodes are matched, answers not yet applied in Teleport, and the newest audit event read. Core raises an instance-health alert when a cluster has been unreachable for five minutes and when its identity expires within the hour. **Disconnect** stops all syncing and Teleport Terminals through it and keeps its nodes, mappings, sessions and history; **Reconnect** starts again.

## Nodes and Servers

With **Servers** on, Core lists the cluster's nodes every five minutes and matches each to a Server:

1. the node label `wemanageit/server` set to the Server's ID or name;
2. otherwise a host name, short or fully qualified, that only one Server has (from Inventory);
3. otherwise a non-loopback address that only one Server has.

A node that fits several Servers is **Several Servers fit** and stays unmatched. **Nodes** on the connection lists them all: choose a Server to map a node by hand (kept over automatic matching) or **No Server** to keep it unmatched, and **Match Automatically** to drop the manual mapping. A node Teleport no longer lists is marked gone and kept.

For administrators, **Hosts** shows a **Teleport Access** card for a Server with matched nodes: the nodes with **Open in Teleport**, and the 20 latest Teleport sessions with links to their recordings in Teleport's player.

## Teleport Terminals

With **Terminals** on, **Terminals → New Terminal** offers **On the Server, Through Teleport** for Servers matched to a node. Core makes a key, asks Teleport for a five-minute certificate, dials the node through Teleport's proxy, checks the node's host certificate against the cluster's host authority and logs in. Agent-managed Servers are not needed: any node Teleport reaches works.

**Connect As** (per connection):

- **As the Signed-In User** (default): Core impersonates your Teleport user, matched by email (default) or username. Teleport's roles decide your logins, and its audit log and recordings name you, with WeManageIt's bot as impersonator. Without a matching Teleport user you cannot open one.
- **As WeManageIt**: Core's own identity, limited to the connection's **service logins** when any are set.
- **Either, Chosen per Terminal**.

**Login** lists the logins Teleport allows (`GET /api/servers/{id}/teleport/logins?as=user|wemanageit`). Nodes that need per-session MFA cannot be reached from WeManageIt; use `tsh`. Locked users and refused impersonation are reported as such.

A Server's **Security restrictions** can refuse **Host shells** (the agent's own shells; Teleport terminals stay allowed) or **Teleport terminals** separately; **Terminals and commands** refuses both. Opening one is audited (`teleport.terminal.open`).

## Access requests in Approvals

With **Access Requests** on, each pending Teleport access request opens an Approval of kind **Teleport access request** in the connection's approval workspace, waiting until the request expires (at most 30 days). Who approves:

- the first **Approval Rule** (on the connection) whose match, a glob such as `prod-*` or `node/db-*`, fits a requested role or resource: its groups, optionally only the request's suggested reviewers;
- otherwise the connection's **default approvers** (groups);
- otherwise administrators.

Approving needs a recent sign-in, and nobody can approve their own request through a WeManageIt account that maps to the requester. Core sets the request's state in Teleport at once, with the annotation `wemanageit/approver` and the reason "Approved in WeManageIt by …". While Teleport cannot be reached the answer is queued and retried (shown as **Not yet applied in Teleport** on the Approval). A request answered in Teleport closes its Approval with the Teleport reviewer as responder; one answered differently in both places is a conflict, recorded in Audit (`teleport.approval.conflict`).

## Audit and Observe

With **Audit and Observe** on, Core reads Teleport's audit log every 15 seconds, starting 24 hours back, and reads each event once.

- **Observe**: every event is a log line from source `teleport:<connection>`, labelled `event`, `cluster`, `outcome`, `user`, `login`, `node` and `code`, and with the Server as environment when its node is matched.
- **Audit**: with **Sign-ins, Sessions and Access Changes** (default), sign-ins, sessions, access requests and user, role, lock, bot and join token changes, as `teleport.<event>` from actor `teleport:<user>` (linked to the WeManageIt account it maps to) on the Server; **All Events** adds everything except per-command and per-packet events; **None** sends nothing to Audit.

Join token names are redacted before an event is stored anywhere, as is anything Audit redacts.

Teleport sessions read this way are also listed on **Remote Access → Remote Sessions** for administrators of the main organisation, below Core's own sessions, with a link to replay each in Teleport. Core does not import Teleport recordings, which stay in Teleport's own format and storage.

## Secrets

Identity files are write-only: stored encrypted, never returned by the API, never logged and redacted from Audit. Core only uses Teleport's Apache-2.0 API module.

## API

`/api/teleport/connections` (list, create), `/api/teleport/connections/{id}` (read, change), `/api/teleport/connections/{id}/disconnect` and `/reconnect`, `/api/teleport/connections/{id}/nodes` (and `PUT`/`DELETE …/nodes/{node}` to map), `/api/teleport/connections/{id}/rules`, `/api/teleport/setup`, `/api/teleport/approvals/{id}`, `/api/servers/{id}/teleport` and `/api/servers/{id}/teleport/logins`. `POST /api/terminals` takes `via: "teleport"`, `login` and `as`. See [API](API.md) and `docs/openapi.json`.
