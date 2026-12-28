# Cloud

**Infrastructure → Cloud** connects WeManageIt to accounts at cloud and VPS providers. It shows the servers in each account next to the Servers WeManageIt manages, what they cost, and what each provider sells.

Hetzner Cloud and DigitalOcean are supported. OVHcloud is not yet.

The adapters were built against each provider's public API reference, recorded answers and a fake provider in the tests. They have not been run against a live account yet: try a connection on a test project first.

## Connections

An administrator adds a connection under **Cloud → Providers → Add Connection** with a name, the provider and an API token.

- **The token** is sealed with WeManageIt's secret storage. It is never shown again, never returned by the API, and never written to logs or the audit trail. Leave the token empty when you change a connection to keep the saved one.
- **The address is fixed.** WeManageIt calls each provider at its own API address (`https://api.hetzner.cloud/v1` and `https://api.digitalocean.com/v2`). A connection has no address field, and the client refuses redirects and private addresses.
- **Read Servers in the Background** (on by default) reads the account every 5 minutes, and the catalog every 6 hours. **Read Now** reads both at once. Reading changes nothing at the provider.

### Which token to create

Give each token only what WeManageIt needs:

| Provider | Token |
| --- | --- |
| Hetzner Cloud | A project API token. **Read** is enough to list servers and prices. **Read & Write** is needed to create and delete servers. Use one token per project. |
| DigitalOcean | A custom-scoped personal access token with droplet read, create and delete; region, size and image read; and tag create and read. Nothing else. |

### Changes and rails

**Allow Changes** (create, resize, stop and start) and **Allow Destroy** are off for every new connection. An administrator turns them on per connection.

Before either can go on, every rail must be set:

- **Most Servers**: how many servers WeManageIt may have created on this connection at once.
- **Largest Size**: the most vCPUs and the most memory (GB) of one server.
- **Most Monthly Cost**: the estimated monthly cost of every server WeManageIt created here, together, in the provider's currency.

A rail of 0 allows nothing. Turning changes on, raising a rail or replacing the token asks you to sign in again if your last sign-in is not recent. Tightening never asks.

**Archive** stops reading the account and turns changes off. While WeManageIt still has servers it created on the connection, archiving is refused, so they are never left without the record that proves they are WeManageIt's.

## Servers

**Cloud → Servers** lists every server in the connected accounts. The **Kind** column says what WeManageIt knows about each one:

| Kind | Meaning |
| --- | --- |
| Managed | WeManageIt created it, and the tags at the provider agree with WeManageIt's record. |
| Agent Only | Found in the account, and linked to a Server whose agent runs on it. |
| Unmanaged | Found in the account; no agent WeManageIt knows of. |
| Unknown | Tagged as belonging to a WeManageIt installation (this one or another), but no record here proves it. Unknown servers are never changed or destroyed. |

A found server links to a Server through the inventory: by the cloud instance ID the agent reports, or else by its public address. A server the provider no longer lists is marked **Gone** and kept as history.

**Managed by IaC.** A server shows **Managed by IaC**, with its project, environment and resource address, when an [Infrastructure as Code](IAC.md#resources) environment's built-in state holds it (matched by the provider's server ID) **and** the provider's own labels or tags carry that environment's `wmi_environment_id` (from the `wmi_tags` variable). Only people with Read infrastructure as code who see the project get the badge; to others every server looks unmanaged. The **Infrastructure as Code** filter shows only those servers, or only the ones no environment manages (`wmi iac unmanaged`). It is a label only: Cloud's own actions on the server are unchanged, and changes to it belong in the configuration.

Names, tags, images and anything else read from a provider are treated as untrusted. They are shortened, stripped of control and direction-changing characters, and shown as plain text.

The estimated monthly cost comes from the provider's price for the server where it reports one (DigitalOcean), or else from the catalog price of its type at its location (Hetzner, before tax).

## Creating a server

**Create Server** (at the top of the page, when a connection allows changes and the kill switch is off) asks for a connection, a name, a size the rails allow, a location and an image, and shows the estimated monthly cost and what the connection has left.

- **The name** is a host name (lower-case letters, digits and hyphens). The new server's agent enrols under it, so no Server or cloud server may have it already.
- **The rails** are checked when you ask, and again just before the request is sent: the number of servers, the size, the estimated monthly cost with this server added, and a known price. Servers whose create is waiting, running or has an unknown outcome all count. A type with no known price at that location is refused, and so is a price from a catalog last read more than a day ago. At most 10 servers are created on a connection in an hour, counted when the creates are sent; a create past it fails without sending anything.
- **Checks**: you may be asked to sign in again; the change calendar is asked as for other changes, when you ask and again when the change runs (a freeze refuses it, and a change that waited for its approval into a freeze fails without sending anything); and when **Creating a server needs an approval** is on in Settings, it waits in Approvals until an administrator approves it.
- **Once**: only the active Core sends creates. Each create carries its request ID as a tag. Before the request goes out it is recorded as sending; if the answer is lost, the Core crashes or another Core takes over, WeManageIt looks the server up by that tag and never sends the create again. When nothing is found after 15 minutes the outcome is **Unknown**: the record keeps counting against the rails, a critical alert asks you to check the account, and if the server turns up later with its tags it is adopted. Tags can be edited by anyone with the provider's console, so a server found by tag is adopted only when it also has the requested name and the provider says it was created after the request was sent: a server that already existed, with copied tags, is never adopted and never destroyed.

### Enrolment

The new server boots with user data that installs the agent with a **single-use key**:

- The key enrols only a Server of that name, once, and expires after **Minutes to Enrol** (20 by default, at most 120). It is approved automatically.
- The cloud server is linked to its Server only once its own key has been used: a Server someone else adds under the same name while it boots is never taken for it.
- The user data writes it to a root-only file in memory, reads it into the installer and deletes the file. When Core's certificate is not publicly trusted, the script pins Core's authority by its digest, like the install command.
- The key is never in the provider's tags, WeManageIt's records, the audit trail, alerts or logs. Only its ID is kept, to revoke it.

When the agent does not enrol in time, the server is marked **Agent Did Not Enrol**, the key is revoked and an alert raised. The server is left running for you to look at; it is never destroyed for it. When a create fails, its key is revoked.

## Destroying a server

**Destroy Server** in a server's details is offered only for servers WeManageIt created (Managed), on connections that allow destroying, and needs the **Destroy Cloud Servers** right, which administrators do not hold by default. You type the server's name to confirm, may be asked to sign in again, and the change calendar and (when Settings ask) Approvals are asked as for a create.

WeManageIt never destroys:

- a server it did not create: one found in the account, or one marked Unknown;
- a server whose tags at the provider do not match WeManageIt's record (both this installation's ID and the record ID must match). This is checked on a fresh read from the provider when you ask and again just before the delete is sent; a mismatch sends nothing, raises a critical alert and stops treating the server as WeManageIt's;
- a server with delete protection at the provider, **Protect** on in WeManageIt, or data volumes attached;
- more than five servers per connection in an hour, together, counted when the destroys are sent (so changes approved at the same time cannot pass it).

Everything above, the kill switch, the change calendar and the connection's **Allow Destroy** are checked again from fresh records immediately before every delete is sent, including a delete sent again after the provider's answer was lost. A destroy only ever deletes the provider server it was asked and approved for.

**Protect** in a server's details marks a server WeManageIt created so that it is never destroyed through WeManageIt. Removing protection asks you to sign in again.

### Servers for recovery drills

A [recovery drill target](RECOVERY.md#what-drills-run-on) of the Ephemeral Cloud Server kind asks for a server for each
drill, as the person the drill runs as, and destroys it when the drill ends. Each goes through the same path as **Create
Server** and **Destroy Server**: the rails, the kill switch, the change calendar and Approvals all apply, and the audit
trail names the drill. The person needs both the Create and the Destroy Cloud Servers rights. A drill's server that was
not created yet when the drill ended is cancelled instead of destroyed. Such targets also carry their own
[cost caps](RECOVERY.md#cost-caps) per drill and per month, checked against this connection's catalog prices. A drill
removing the server it made for itself is exempt from the Change Calendar and the hourly destroy cap, and may be asked
for while Cloud is paused (nothing is sent until Cloud resumes); the audit entry records the exemption, and the destroy
Approval still applies. Any other server keeps every check.

## Resizing, stopping and starting a server

**Stop Server**, **Start Server** and **Resize Server** in a server's details are offered for servers WeManageIt created (Managed) on connections that allow changes, and need the **Create Cloud Servers** right. They are never offered for a server found in the account, an Unknown server, or a pool's server (change the pool instead).

- **Stop** asks the provider for a clean shutdown. Because it interrupts what runs on the server, you type the server's name to confirm and may be asked to sign in again.
- **Resize** works only on a stopped server, and keeps the disk as it is, so the server can be resized back. You choose a size within the connection's rails; the rails are checked with the new price in place of the old when you ask and again just before the resize is sent. While it waits, the server counts against the rails at the higher price, so a create meanwhile cannot take the room the resize needs. You type the server's name and may be asked to sign in again.
- **Start** powers a stopped server on.

The change calendar is asked as for a create, and **Resizing, stopping or starting a server needs an approval** in Cloud settings (on by default) sends each one to Approvals. A server has at most one change waiting at a time.

Just before each request is sent, WeManageIt reads the server from the provider again: its tags must still prove WeManageIt created it, and its state must still allow the change (a server started meanwhile is not resized). The kill switch, the connection, the change calendar and, for a resize, the rails are checked again too. When the provider's answer is lost, WeManageIt reads the server: a change already made is done and never sent again; otherwise it waits two minutes and sends it again after every check, at most three times, then fails and raises an alert.

## Pools

**Cloud → Pools** lists pools: servers of one size, location and image on one connection, kept between a least and a most number. Administrators add, change and archive pools; holders of View Cloud read them.

- **Its servers are its own.** A server belongs to a pool only when the pool itself asked for it: WeManageIt writes the pool on its own record when it asks for the server. The provider's `wmi-pool` tag is written too, for you to see in the provider's console, but anyone with that console can edit it, so WeManageIt never reads a server's pool from it. A server found in the account, or one someone tagged by hand, is never a pool's.
- **The cost at its most is checked before saving.** **Add Pool** and **Edit Pool** show what the pool would cost a month at its most servers, and what the connection's other pools (each at its most) and its servers outside pools already take of the rails. A pool whose most servers would pass a rail of the connection (number of servers, size, or estimated monthly cost), or whose price is unknown or was read more than a day ago, cannot be saved.
- **Its name** is a host name prefix of up to 32 characters; the pool's servers are named after it with a short suffix.
- **Archive** is refused while the pool still has servers.
- **Scales Through.** A pool scales through **Cloud** (it creates and destroys servers itself) or through **Infrastructure as Code**: choose an OpenTofu or Terraform environment that keeps its state in WeManageIt and the **Count Variable** that holds the number of servers. Such a pool never creates or destroys servers: it starts a plan of the environment with the new count as the person who last saved the pool, and the plan waits for its review, Approvals and the Change Calendar in [Infrastructure as Code](IAC.md#cloud-pools). Its servers are those the environment's state holds and whose labels carry the environment's `wmi_environment_id`; it decides nothing while the state is not indexed or disagrees with Cloud, while a plan or apply of the environment is pending (**Plan Waiting in IaC**), or after a plan for the same count changed nothing. The size, location and image still set the cost checked against the rails. The person saving it must be allowed to plan the environment and run on its runners; scaling in needs the connection to allow destroying servers and that person to hold **Destroy Cloud Servers**. The IaC target is shown only to people who may see the environment. A pool's backend cannot be changed once it is saved.
- Anything that lets a pool spend more, act sooner or more often, or act on its own asks you to sign in again: a higher mode (Propose or Act), turning scale-in on, more servers at most or at least or added at once, another size, location, image or metric, a lower **Scale Out Above** or higher **Scale In Below**, and a shorter **Signal Lasts**, wait or drain. Tightening never asks. Every change is audited (`cloud.pool.add`, `cloud.pool.change`, `cloud.pool.archive`) and listed in the pool's **Decisions**.

## Autoscaling

Each pool has a **mode**:

| Mode | What it does |
| --- | --- |
| **Off** (the default) | Nothing. The pool is a record of its servers and its cost. |
| **Simulate** | Decides as it would, and records in **Decisions** what it would do. It asks for nothing. |
| **Propose** | Asks for each change in **Approvals**; nothing runs until an administrator approves it. |
| **Act** | Asks for each change without an approval, within the connection's rails. When Settings ask for an approval of every create (or destroy), Act's creates (or destroys) wait in Approvals too. |

Propose and Act need a connection that allows changes, and turning either on asks you to sign in again.

**How it decides.** The active Core evaluates each pool about once a minute, after its reads of the providers:

- It reads the CPU or memory use of the pool's enrolled Servers from Monitoring's host metrics, over the pool's **Signal Lasts** window (10 minutes by default). Every Server must have enough samples (at least 80% of the window's minutes), its newest at most 3 minutes old. Values outside 0 to 100%, or all zero, are not trusted. Samples are dated by Core when it receives them, never by the Server's own clock, and at most each Server's newest 720 are read.
- The pool scales out only when **every** counted minute of the window is above **Scale Out Above**, and scales in only when every minute is below **Scale In Below**. The two are at least 20 points apart, so the pool does not swing between them. A spike or a dip changes nothing.
- It adds at most **Most Servers Added at Once** in one step, never past the most servers, and waits **Wait After a Scale-Out** before adding again. Below its least servers it adds them, a step at a time, without waiting for a signal.
- It waits while a change of the pool is waiting, running or new servers are still enrolling, and after a failed change.
- Every change goes through the same path as a person's: the kill switch, the change calendar (asked as an automatic change; a freeze stops it), the rails and the hourly caps, checked when it asks and again just before anything is sent. Its changes are audited as `autoscaler` (`cloud.pool.scale_out`).
- Just before a pool's create is sent (however long its approval took), the pool is checked again: it must still be in Propose or Act, not stopped, still ask for that size, location and image, and still be below its most servers without the new one. Otherwise the create fails and nothing is sent.
- Decisions are recorded before anything is asked for, in the same step, so a restart or a new active Core never asks twice. A decision not to act is recorded once, until its reason changes.

**When it stops.** The pool's autoscaler stops, raises **Cloud Provisioning Needs Attention** and waits for an administrator to press **Resume Autoscaling** in the pool's details (which asks you to sign in again and is audited as `cloud.pool.resume`) when:

- three changes in a row fail (after each failure it waits 5 minutes, then 10, then 20);
- a create's outcome is unknown, or one of its servers is marked Unknown (a critical alert);
- a new server's agent did not enrol;
- the price of its size is unknown or was read more than a day ago;
- it added or removed 6 servers in an hour (the anomaly brake);
- its connection is archived.

Editing the pool or changing its mode never resumes it. **Resume Autoscaling** acknowledges what stopped it: the changes the anomaly brake counted before the resume, and a lost or not enrolled server asked for before it, no longer stop the pool again (such a server keeps counting against the rails and the pool's size until it is gone). A new failure after the resume stops it again.

It also raises a warning, without stopping, when a signal asks for more but the pool is at its most servers or the connection's rails refuse more.

**What one Server can do to its pool.** The agent on a pool's server is controlled by whoever controls that machine, and it can report any use. One Server reporting 100% raises the pool's average by up to 100% divided by the number of Servers: in a small pool it can keep the pool from scaling in at all, or make it scale out, but only within the most servers, the step, the waits, the rails, the hourly caps and the anomaly brake. A Server that stops reporting keeps the whole pool from acting (its metrics are no longer complete). A Server reporting 0% can lower the average, but scale-in only ever removes a server that is itself empty, so it can never cause a busy server to be removed. A Server can make only itself look empty, never another.

**Scale-in** is off for every pool until an administrator who also holds **Destroy Cloud Servers** turns it on (which asks you to sign in again), and needs a connection that allows destroying. WeManageIt cannot move containers off a plain Server, so a pool never empties a server: it only removes one that is already empty.

- On a low signal (every minute of the window below **Scale In Below**), when the pool has more than its least servers and **Wait Before a Scale-In** has passed since its last scale-out or scale-in, it picks the newest server that is the pool's own and empty, and **drains** it: the server no longer counts in the signal, and is watched for **Drain For** (15 minutes by default).
- **The pool's own** means: WeManageIt created it for this pool, learned its provider ID from the create's own answer (not recovered from tags), it is enrolled and linked to its Server, not protected at the provider or in WeManageIt, and has no data volumes.
- **Empty** means its engine answered within the last 10 minutes with no containers, running or stopped, and no Docker volumes. A Server whose engine cannot be read is never empty.
- If anything appears on it, or scale-in is turned off, or the pool is turned to Off or Simulate, the drain ends (**Stopped Draining** in Decisions). If it stays empty, the pool asks for one destroy, which goes through **Destroying a server** above, with the hourly cap and Approvals when Settings ask for them (Propose always asks). It is audited as `cloud.pool.scale_in`.
- **The last check.** Just before the delete is sent, after the provider has confirmed the server's tags, WeManageIt reads the server's record again and asks its engine directly (not a cached answer): the pool must still scale in, not be stopped and be above its least servers, and the server must still be the pool's own enrolled server, drained, with an engine that answered within the last minute with no containers and no volumes. Otherwise nothing is sent. Only the DELETE itself follows that check. A server whose agent cannot be reached directly (for example one that only checks in) is therefore never removed by a pool.
- One server at a time, and never below the least servers.

**Caps.** At most 10 creates per connection in an hour, a person's and the autoscaler's together, counted when they are sent; at most 5 creates for every pool together in one round.

**Observe** reads `wmi_pool_size`, `wmi_pool_target`, `wmi_pool_max` and `wmi_pool_cost_per_hour` for each pool from Core's metrics.

### What Autoscaling Will Never Do

- It never acts on a pool whose mode is Off, and every pool starts Off.
- It never adds a server past the pool's most servers, or past any rail of the connection: number of servers, size, estimated monthly cost or a known price.
- It never acts on missing, old, out-of-range or all-zero metrics, or on a short spike.
- It never acts while the kill switch is on or the change calendar refuses the change.
- It never destroys a server unless an administrator turned scale-in on for that pool.
- It never destroys a server it did not create for that pool. A server found in the account, adopted from its tags, tagged by hand or added to another pool is never the pool's.
- It never destroys a server with containers (running or stopped), Docker volumes, data volumes or protection, or one whose engine it could not read in the last 10 minutes.
- It never destroys more than one server at a time, or goes below the pool's least servers.
- It never destroys a server because its agent did not enrol or its create's outcome is unknown. Those servers keep counting against the rails.
- It never sends a change that no longer fits the pool when it runs: a pool turned to Off or Simulate, stopped, given another size or already at its most servers sends nothing, however its approval was answered.
- It never removes a server on an old or cached answer: the server's engine is asked directly, after the provider's answer, immediately before the delete.
- It never sends a change twice after a restart or when another Core takes over.
- It never keeps going after repeated errors or an unknown outcome: it stops and tells you.
- It never resizes, stops or starts a server, and a pool's servers cannot be resized, stopped or started by hand either.
- It never acts on a housekeeping finding: an idle or stopped server is listed, not removed.

## Activity

**Cloud → Activity** lists every create, destroy, resize, stop and start with who asked, its state (Waiting for Approval, Queued, Sending, Checking at Provider, Done, Failed, Outcome Unknown, Rejected or Cancelled), who answered the approval, and the provider's answer. A change that has not started can be cancelled by the person who asked or an administrator.

## Housekeeping

**Cloud → Housekeeping** lists servers that are billed but may not be needed, with their estimated monthly cost:

- **Unknown Owner**: tagged as WeManageIt's, but no record here proves it.
- **Never Enrolled**: created by WeManageIt, but its agent never enrolled, or the create's outcome is unknown.
- **Not in Inventory**: found in the account with no WeManageIt agent.
- **Stopped, Still Billed**: stopped; Hetzner Cloud and DigitalOcean bill stopped servers.
- **Idle**: linked to a Server whose CPU averaged under 5% and never passed 20% over at least 12 hours of its newest readings (within the last week).

Housekeeping only reads WeManageIt's own records and the Server's metrics; it never calls the provider. WeManageIt never stops, resizes or destroys anything because of a finding: acting on one is your decision, through the server's own actions (for servers WeManageIt created) or the provider's console. Holders of View Cloud see only cloud servers linked to Servers they can read. `wmi cloud findings` prints the same list.

## Command line and assistants

`wmi cloud overview|servers|pools|activity|findings` reads Cloud from the command line (see [CLI](CLI.md)); the MCP server offers the same reads as tools. Neither changes anything.

## Catalog

**Cloud → Catalog** shows each connection's server types with their vCPUs, memory, disk and monthly and hourly price per location, plus its locations and images. **Within Rails** marks the sizes the connection's rails allow.

## Kill switch

**Cloud → Settings → Stop All Cloud Changes** stops everything that creates, resizes, stops or destroys a server, for every connection and the autoscaler, until it is turned off. Turning it on takes effect at once and never asks you to sign in again; turning it off does. Both are audited (`cloud.killswitch.on`, `cloud.killswitch.off`).

## Who can do what

| Who | What |
| --- | --- |
| Administrators | Everything: connections, rails, settings, the kill switch and pools. |
| View Cloud (`cloud.read`) | The Cloud page: connections (never their tokens), catalogs, rails and settings, pools and their decisions, and the cloud servers linked to Servers they can read. The filter is applied in the database query. |
| Create Cloud Servers (`cloud.provision`) | Create servers on connections that allow changes, within their rails; resize, stop and start servers WeManageIt created; protect servers; cancel their own waiting changes. Administrators hold it. |
| Destroy Cloud Servers (`cloud.destroy`) | Destroy servers WeManageIt created, as above, and (as an administrator) turn scale-in on for a pool. A separated right: administrators need it too. |

## Alerts

**Cloud Provisioning Needs Attention** (`cloud_provisioning`) is raised when a connection has failed to answer for an hour (it closes when the provider answers again), when a create, destroy, resize, stop or start is refused by the provider or not confirmed, when a create's outcome is unknown, when a server's tags no longer prove it is WeManageIt's, when a new server's agent did not enrol in time, and when a pool's autoscaler stops or is held at its most servers or by the rails. Send it to an Alerter or a notification route like any other alert.

## Audit

Every change is audited with who, what and the outcome, never the token: `cloud.provider.add`, `cloud.provider.change`, `cloud.provider.archive`, `cloud.provider.refresh`, `cloud.settings.change`, `cloud.killswitch.on`, `cloud.killswitch.off`, `cloud.server.create`, `cloud.server.destroy`, `cloud.server.resize`, `cloud.server.stop`, `cloud.server.start` (when asked), `cloud.server.protect`, `cloud.server.unprotect`, `cloud.operation.cancel`, `cloud.pool.add`, `cloud.pool.change`, `cloud.pool.archive` and `cloud.pool.resume`. The autoscaler's own actions are audited as `autoscaler`: `cloud.pool.scale_out`, `cloud.pool.scale_in` and `cloud.pool.stop`. When a change finishes, `cloud.server.create.done` (or `.failed`, `.unknown`) `cloud.server.destroy.done` (or `.failed`) and the same for resize, stop and start record the person who asked and the provider's answer.

## What a provider can see

The provider sees what its API is sent: the token, and for servers WeManageIt creates, their name, type, location, image and tags. The tags hold this installation's random ID, WeManageIt's record ID for the server, and the request ID. They never hold a key or a secret.

The provider also keeps a new server's **user data**, readable through its API and console and, on the server, by root and the metadata service. It holds Core's address, the server's name, Core's authority digest and the single-use enrolment key, which is useless once used or expired. It never holds a long-lived secret.
