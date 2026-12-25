# Frequently asked questions

## Installing

**What does it need?** A Linux host with Docker, 2 GB of memory and 5 GB of disk at the least. [Installing](INSTALL.md) has the details.

**Can I try it without connecting anything?** Yes, with [sample data](SAMPLE-DATA.md).

**Can I run only a part of it?** There are four [standalone apps](EDITIONS.md): uptime and status pages, observability, vulnerabilities, and backups. You can move to everything later on the same database. In the full WeManageIt, [Sections](SECTIONS.md) hide what you do not use.

**Does it work without internet access?** Mostly. Images, vulnerability data, plugin downloads and the release check need a source. Each can come from a mirror of your own or be left out.

**Where is the setup token?** In Core's log, until the first administrator exists: `docker compose logs app`.

## Data and privacy

**Does it report anything to its makers?** No, never. The release check reads the newest version number and sends nothing about you, and can be turned off. [Distribution](DISTRIBUTION.md#telemetry) says more.

**Where is my data?** In your PostgreSQL database, Core's data volume and the backup repositories you set up. Nowhere else.

**What must I back up?** The database and `master.key`. Without the key, stored secrets cannot be read. See [Disaster recovery](DISASTER-RECOVERY.md).

**I lost `master.key`. What now?** The rest of the data is intact, but every stored password and token has to be entered again. Nobody can recover them for you.

## Security

**Does an agent need an open port?** No. It connects to Core.

**What can Core do on a server?** What the agent's options on that server allow, and Core cannot change them. [Agent setup](AGENT-SETUP.md#what-the-agents-options-do-and-do-not-protect) says what each option means.

**How do I know a release is genuine?** Images and installers are signed. [Releases](RELEASES.md#check-a-release) shows how to check.

**I found a vulnerability.** Please report it privately, as the [security policy](../SECURITY.md) says.

## Cost

**What does it cost?** Nothing. There are no paid editions or features. A [supporter key](SUPPORTER-KEY.md) is a thank-you and unlocks nothing.

**May I use it at work, or sell hosting with it?** Yes, under the AGPL-3.0. If you change it and let others use it over a network, you have to offer them your changed source.

**Can I buy support?** No. [Support](SUPPORT.md) is by the community.

## Everyday use

**I forgot the administrator's password.** Reset it on Core's host. `docker compose exec app wmi admin --help` lists the commands ([CLI](CLI.md)).

**Something is wrong. Where do I start?** `docker compose exec app wmi admin self-check`, then Core's log.

**Can two Cores share a database?** For [high availability](HIGH-AVAILABILITY.md), yes. Otherwise each installation needs its own.
