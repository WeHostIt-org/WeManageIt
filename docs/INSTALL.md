# Installing WeManageIt

WeManageIt is Core, PostgreSQL and Valkey, plus an agent on each server it manages. This page is the way in: choose how to run Core, check the download, install, and make the first administrator.

## Choose how to run it

| Way | For | Where it is described |
|---|---|---|
| **Installer** | One Linux host with Docker. It checks the host, makes the secrets, and upgrades with a way back | [Below](#install-with-the-installer) |
| Docker Compose by hand | You want to keep the file yourself | [Introduction](../README.md#quick-start) |
| Proxmox VE | A container on a Proxmox node | [Below](#proxmox-ve) |
| Unraid | The Docker page of an Unraid server | [Below](#unraid) |
| Synology and TrueNAS | Compose on a NAS | [Below](#synology-and-truenas) |
| Kubernetes | The Helm chart or plain manifests | [Deploying Core](DEPLOYMENT.md#kubernetes-manifests) |
| Docker Swarm, AWS Fargate | Clusters | [Deploying Core](DEPLOYMENT.md) |
| No containers | A service on Linux, Windows or macOS | [Native installation](NATIVE.md) |

The Compose files, the Helm chart, the manifests, the templates and the scripts named here are in the [public GitHub repository](https://github.com/WeHostIt-org/WeManageIt). Get them all with `git clone https://github.com/WeHostIt-org/WeManageIt.git`.

Several Cores for one installation are in [High availability](HIGH-AVAILABILITY.md).

## What you need

- x86_64 or arm64, 2 GB of memory (4 GB or more is better) and 5 GB of free disk (20 GB or more is better).
- Docker Engine 24.0 or later with the Compose plugin 2.20 or later.
- One free port, 9387 unless you choose another. Browsers and agents reach Core on it over HTTPS.
- A name or address people and servers can reach Core at. A public name can get a certificate by itself.
- The right time on every machine.

## Check what you downloaded

A release's pipeline makes `wemanageit-install.sh`, its checksum `wemanageit-install.sh.sha256` and its signature `wemanageit-install.sh.sig`. They are not attached to releases yet ([Releases](RELEASES.md#check-a-release)), so ask whoever gives you the installer for all three. The installer names every image by digest and holds the Compose files, so checking this one file covers all of it. Read it, then check it:

```sh
sha256sum -c wemanageit-install.sh.sha256
cosign verify-blob --key release-signing.pub --insecure-ignore-tlog=true --signature wemanageit-install.sh.sig wemanageit-install.sh
```

`release-signing.pub` is [`internal/releasekey/release-signing.pub`](https://github.com/WeHostIt-org/WeManageIt/blob/main/internal/releasekey/release-signing.pub) in the GitHub repository. The checksum alone shows that the download is whole. Only the signature shows who made it. Do not pipe a download straight into a shell: nothing could be checked then.

## Install with the installer

```sh
sudo sh wemanageit-install.sh check
sudo sh wemanageit-install.sh install --hostnames wmi.example.com,192.0.2.10
```

`check` looks at the host and changes nothing. `install` runs the same checks first and stops when one fails. It then asks who may reach WeManageIt. The default is this host only, for a proxy on it. `--listen` answers without being asked.

| Check | It is a problem when | It warns when |
|---|---|---|
| System | Not Linux, or not x86_64 or arm64 | |
| Docker | Missing, not running, or older than 24.0; Compose older than 2.20 | |
| Disk | Less than 5 GB free where Docker keeps its data | Less than 20 GB |
| Memory | Less than 2 GB | Less than 4 GB |
| Port | Something else listens on it | |
| Names | | A name does not resolve yet, or none was given |
| Time | | The clock is not synchronised |
| Listening address | | Every address (`0.0.0.0`), or this host only with a Let's Encrypt name |

What it does, all of it in `/opt/wemanageit` (`--dir` changes that) and Docker:

1. Makes two random passwords in `.secrets`, readable by root only. There are no default passwords.
2. Writes `.env` with the choices you made, and `compose.yaml`.
3. Pulls the images by digest and starts them. For a private registry, run `docker login` first.
4. Waits until Core is ready and prints the address. The setup token appears once, on your terminal only: it is never in the output you may keep as a log. Without a terminal the installer says how to read it from Core's own log.

Running it again finishes an interrupted install and never replaces a password. It sends nothing anywhere, and no environment variable changes what it does.

It runs as root and reads its settings from `--dir`, so it refuses a directory, or a file of its own in it, that is a link, belongs to somebody other than root, or can be written by others.

| Option | What it does |
|---|---|
| `--edition NAME` | `full`, or a standalone app: `status`, `observe`, `vulnerabilities` or `backup` ([Editions](EDITIONS.md)) |
| `--hostnames NAMES` | Names and addresses for Core's own certificate |
| `--acme-domain NAME` | A certificate from Let's Encrypt, with `--acme-email` ([TLS](TLS.md)) |
| `--listen ADDRESS` | The address of this host other machines and agents reach WeManageIt at, or `0.0.0.0` for all of them. Without it only this host can. To change it later, run `install` again |
| `--port PORT` | Another HTTPS port |
| `--sftp-port PORT` | Another port for [File Sharing](FILE-SHARING.md) over SFTP, 2222 by default. Nothing answers on it until SFTP is turned on. The full edition only |
| `--docker-socket` | Core may use this host's Docker engine, to manage its containers and for in-app upgrades. **That is as much as root on this host**, for everyone who administers WeManageIt. Off by default: manage the host with an agent, or not at all, and upgrade with the installer |
| `--no-docker-socket` | Takes that access away again |
| `--keep-backups N` | How many backups from before upgrades stay in `before-upgrade`, 5 by default |
| `--registry ADDRESS` | Images from your own copy of the registry. Their digests are not checked then, unless the address is the release's |

## First run

Open the address. Core asks for the setup token and then goes through:

1. **Administrator.** Choose the name and password. The token stops working.
2. **Address.** Set the public address under **Settings → General → Workspace**. Agents, links in messages and single sign-on use it.
3. **Single sign-on**, if you have a provider: [Authentication](AUTHENTICATION.md).
4. **Your first server**: **Infrastructure → Environments → Connect Environment** gives a command for it. [Agents](#agents) has the other ways.
5. **Backups.** Copy the vault key somewhere safe and turn on Core's own backup ([Disaster recovery](DISASTER-RECOVERY.md)).

To look around before you connect anything, use [sample data](SAMPLE-DATA.md).

## Check an installation

```sh
sudo sh wemanageit-install.sh status
```

This lists the containers and runs `wmi admin self-check`, which looks at the database, the vault key, Valkey, the disk, the backups and the certificate and says what is wrong ([CLI](CLI.md)). Its exit code is 1 when something is.

## Upgrade and go back

Get the new release's installer, check it as above, and run:

```sh
sudo sh wemanageit-install.sh upgrade
```

It pulls the new images, tries the database migrations on a copy of your database, saves a backup in `before-upgrade`, and only then starts the new version. When the trial or the backup fails, nothing has changed. The copy is removed again however the trial ends, also when you stop it. `--skip-trial` leaves out the trial, for a database too large to copy. After a successful upgrade the oldest backups go, so that five stay (`--keep-backups`).

```sh
sudo sh wemanageit-install.sh rollback
```

puts back the version and the data from before the last upgrade. What was recorded since then is lost. It asks first.

[Upgrades](UPGRADES.md) lists the supported paths, the other ways to upgrade and what each release needs.

## Uninstall

```sh
sudo sh wemanageit-install.sh uninstall
```

removes the containers and keeps the data, so `install` brings everything back. To delete the data too:

```sh
sudo sh wemanageit-install.sh uninstall --remove-data
```

This deletes the database, the vault key, the passwords and the backups from before upgrades. It cannot be undone. Files the installer did not make stay.

Before you do that:

- Remove the agent from each server ([below](#remove-an-agent)). An agent left running keeps trying to connect.
- Containers and Stacks that WeManageIt started keep running. They belong to Docker, not to Core.
- Backup repositories stay where they are. Without their passwords nobody can read them, so save the passwords first.
- Pulled images stay in Docker until you remove them.

For Compose by hand, `docker compose down --volumes` deletes the volumes; delete `.secrets` yourself. For Helm, `helm uninstall` keeps the data volume, because it holds the vault key; delete the claim yourself.

## Agents

Each server needs an agent and an onboarding key, made in Core. The key works once by default and is deleted from the server after enrolment.

| Server | How |
|---|---|
| Linux with systemd | The command from **Connect Environment**, which carries the key ([Agent setup](AGENT-SETUP.md#install-command)) |
| Debian, Ubuntu, Fedora, RHEL and others | The [apt or rpm package](#agent-packages) |
| Docker host | The same command with `--method docker` |
| Kubernetes | [The agent's manifest](AGENT-SETUP.md#asynchronous-agents-and-kubernetes) |
| macOS, Windows, routers | A binary, for backups ([Platforms](AGENT-SETUP.md#platforms)) |

An Ansible collection, a Terraform provider and a GitLab CI component come with a release of their own; use them for many servers at once.

### Agent packages

A release's pipeline makes `wemanageit-agent_<version>_<arch>.deb` (amd64, arm64, armhf) and `wemanageit-agent-<version>-1.<arch>.rpm` (x86_64, aarch64, armv7hl), listed in its signed `SHA256SUMS`.

```sh
sha256sum --ignore-missing -c SHA256SUMS
sudo apt install ./wemanageit-agent_1.4.2_amd64.deb        # Debian, Ubuntu
sudo dnf install ./wemanageit-agent-1.4.2-1.x86_64.rpm     # Fedora, RHEL
sudo wemanageit-agent-setup --core https://wmi.example.com
```

The last command asks for the onboarding key. It never takes the key as an option, because other users could see it. Give `--ca-fingerprint` when Core has its own certificate; **Settings → Security → HTTPS Certificate** shows it.

**Update channel.** Choose one:

- **From Core** (the usual way). **Settings → Updates & Platform → Versions** upgrades agents one server at a time. The package manager still lists the version it installed.
- **From your package manager.** Put the packages in a repository of your own and upgrade agents with the rest of the system. Upgrade Core first, since agents newer than Core are not supported.

Both can be used on one server: a package never replaces a newer agent with an older one, and puts the earlier agent back when the new one does not stay running.

There is no public apt or rpm repository yet. `scripts/package-repository.sh` makes a signed one from the packages, with your own key, for a web server you run.

### Remove an agent

```sh
sudo apt purge wemanageit-agent                                   # Debian, Ubuntu
sudo wemanageit-agent-setup --forget && sudo dnf remove wemanageit-agent   # rpm
```

For a server connected with the install command:

```sh
sudo systemctl disable --now wemanageit-agent
sudo rm -rf /etc/wemanageit /etc/systemd/system/wemanageit-agent.service /etc/systemd/system/wemanageit-agent.service.d
sudo rm -f /usr/local/bin/wemanageit-agent /usr/local/bin/wemanageit-agent.previous /var/lib/wemanageit-agent/identity.json
sudo systemctl daemon-reload
```

`/var/lib/wemanageit-agent/projects` holds the files of Git Stacks that run from it. Move those Stacks before you delete it. Then revoke the server in Core, under **Servers**.

## Proxmox VE

[`deploy/proxmox/wemanageit-lxc.sh`](https://github.com/WeHostIt-org/WeManageIt/blob/main/deploy/proxmox/wemanageit-lxc.sh) makes an unprivileged Debian container on a Proxmox VE node, installs Docker from Debian's own packages, and runs the release's installer in it. Copy it, `wemanageit-install.sh` and the installer's checksum to the node, read them, and try it without changing anything:

```sh
sh wemanageit-lxc.sh --installer ./wemanageit-install.sh --hostnames wmi.example.com --dry-run
sh wemanageit-lxc.sh --installer ./wemanageit-install.sh --hostnames wmi.example.com
```

It asks before it makes anything, and says that WeManageIt will answer on every address of the container; `--listen` narrows that. The container's Docker engine stays out of WeManageIt's reach unless you give `--docker-socket`. The script never touches a container that exists, and sets no password: open the container from the node with `pct enter`. `--help` lists the options for the disk, memory, network and storage.

Docker in a container shares the node's kernel. For stronger separation, make a virtual machine and use the installer in it. Connecting the node itself to WeManageIt is in [Proxmox](PROXMOX.md).

## Unraid

[`deploy/unraid`](https://github.com/WeHostIt-org/WeManageIt/tree/main/deploy/unraid) has templates for Core, PostgreSQL, Valkey and the agent.

1. Copy the `.xml` files to `/boot/config/plugins/dockerMan/templates-user`.
2. Make a network once: `docker network create wemanageit`.
3. Make the two passwords as files that only root can read. They are never in a template or in a container's settings:

   ```sh
   umask 077
   mkdir -p /mnt/user/appdata/wemanageit/secrets
   for name in db_password valkey_password; do
     [ -s "/mnt/user/appdata/wemanageit/secrets/$name" ] || openssl rand -hex 32 > "/mnt/user/appdata/wemanageit/secrets/$name"
   done
   ```

4. In the templates of Core and the agent, replace `registry.example.com/wemanageit`, `VERSION` and `DIGEST` in the repository with those in your release's notes.
5. On the **Docker** page choose **Add Container** and take the templates in this order: `wemanageit-postgres`, `wemanageit-valkey`, `wemanageit`. Core's template asks for the port. Everyone who can reach the Unraid server can reach that port.
6. Open the log of `wemanageit` for the setup token.

The database has no network: Core reaches it through a socket in a Docker volume. The templates leave out the bundled runner; scripts then run on a Docker server you choose.

Data goes to `/mnt/user/appdata/wemanageit`. Core's template does not give it the Unraid server's Docker engine. To manage the server's own containers, use the agent's template. Or add a path to Core's template with `/var/run/docker.sock` on both sides. **Either is as much as root on the Unraid server.**

Upgrade by changing the version and the digest in the template's repository field, after a backup.

The templates are checked against the Compose file by a test and were not tried on an Unraid server.

## Synology and TrueNAS

Both run the Compose file. Neither has a package of its own.

**Synology** (DSM 7.2 or later, x86_64 or arm64 models with Container Manager): make a shared folder, put `compose.yaml` and `.secrets` in it as in the [Quick Start](../README.md#quick-start), and make a project from the folder in Container Manager. DSM's Docker is older than the installer accepts on some models, so the installer may stop there while Compose by hand works. Keep the database on an internal volume, not on a share mounted from elsewhere.

**TrueNAS** (24.10 or later): **Apps → Discover Apps → Custom App → Install via YAML** takes the Compose file. Use absolute paths on a dataset for `.secrets` and the volumes. Older TrueNAS versions ran apps on Kubernetes and are not described here.

These two were written from the products' documentation and not tested on them.

## Support

WeManageIt is supported by its community, as time allows. [Support](SUPPORT.md) says which versions get fixes and where to ask.
