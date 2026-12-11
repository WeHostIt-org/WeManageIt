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

**Allow Changes** (create, and later resize and stop) and **Allow Destroy** are off for every new connection. An administrator turns them on per connection.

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

Names, tags, images and anything else read from a provider are treated as untrusted. They are shortened, stripped of control and direction-changing characters, and shown as plain text.

The estimated monthly cost comes from the provider's price for the server where it reports one (DigitalOcean), or else from the catalog price of its type at its location (Hetzner, before tax).

## Catalog

**Cloud → Catalog** shows each connection's server types with their vCPUs, memory, disk and monthly and hourly price per location, plus its locations and images. **Within Rails** marks the sizes the connection's rails allow.

## Kill switch

**Cloud → Settings → Stop All Cloud Changes** stops everything that creates, resizes, stops or destroys a server, for every connection and the autoscaler, until it is turned off. Turning it on takes effect at once and never asks you to sign in again; turning it off does. Both are audited (`cloud.killswitch.on`, `cloud.killswitch.off`).

## Who can do what

| Who | What |
| --- | --- |
| Administrators | Everything: connections, rails, settings and the kill switch. |
| View Cloud (`cloud.read`) | The Cloud page: connections (never their tokens), catalogs, rails and settings, and the cloud servers linked to Servers they can read. The filter is applied in the database query. |

## Alerts

**Cloud Provisioning Needs Attention** (`cloud_provisioning`) is raised when a connection has failed to answer for an hour. It closes when the provider answers again. Send it to an Alerter or a notification route like any other alert.

## Audit

Every change is audited with who, what and the outcome, never the token: `cloud.provider.add`, `cloud.provider.change`, `cloud.provider.archive`, `cloud.provider.refresh`, `cloud.settings.change`, `cloud.killswitch.on` and `cloud.killswitch.off`.

## What a provider can see

The provider sees what its API is sent: the token, and for servers WeManageIt creates, their name, type, location, image and tags. The tags hold this installation's random ID, WeManageIt's record ID for the server, and the request ID. They never hold a key or a secret.
