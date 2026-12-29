# Distribution

This page records how WeManageIt is given out and why. Decided on 2026-12-17.

## Decisions

| Question | Decision |
|---|---|
| Licence | [AGPL-3.0-only](https://www.gnu.org/licenses/agpl-3.0.html), with every feature included |
| Going public | The source is public on [GitHub](https://github.com/WeHostIt-org/WeManageIt), kept in sync with GitLab, and the install instructions point there. The installer and packages are not published yet |
| Editions | The standalone apps are install profiles of one Core. There are no paid editions |
| Supporter key | Optional. It shows a badge and unlocks nothing ([Supporter key](SUPPORTER-KEY.md)) |
| Telemetry | WeManageIt never reports to its makers ([below](#telemetry)) |
| Support | Community, best effort ([Support](SUPPORT.md)) |
| Demo and docs address | Not chosen. Both are settings, and the docs use `example.com` |

## What a release contains

| Part | How it is protected |
|---|---|
| Images of Core, the runner, the agent and the standalone apps, for amd64 and arm64 | Signed by digest; the signed manifest names them |
| A software bill of materials and build provenance for each image | Attached to the image as attestations, under the signed digest |
| `wemanageit-install.sh` | Checksum and signature; names every image by digest |
| Agent packages (`.deb` and `.rpm`) | Listed in the signed `SHA256SUMS` |
| Desktop installers | Named in the signed manifest |

The installer, the agent packages and their signatures are made with each release and kept as artifacts of its pipeline (`release/files`). They are not attached to the release or uploaded anywhere: that is part of going public, below.

[Releases and images](RELEASES.md#check-a-release) shows how to check each part.

## Install profiles

| Profile | Installer | Compose file | Image |
|---|---|---|---|
| Everything | `--edition full` | `compose.yaml` | `server` |
| WeMonitorIt | `--edition status` | `compose.status.yaml` | `wemonitorit` |
| WeObserveIt | `--edition observe` | `compose.observe.yaml` | `weobserveit` |
| WeSecureIt | `--edition vulnerabilities` | `compose.vulnerabilities.yaml` | `wesecureit` |
| WeRecoverIt | `--edition backup` | `compose.backup.yaml` | `werecoverit` |

Moving from a standalone app to everything keeps the database: run the installer's `upgrade` with `--edition full`. [Editions](EDITIONS.md) says what happens to each part.

## Packages and how they update

| Package | Where | Updates |
|---|---|---|
| Installer | `deploy/install/install.sh` | `upgrade` with a newer copy of the script |
| Unraid templates | `deploy/unraid` | A new version and digest in the template, by hand |
| Proxmox container | `deploy/proxmox/wemanageit-lxc.sh` | The installer inside the container |
| Helm chart | `deploy/helm/wemanageit` | `helm upgrade` |
| Agent `.deb` and `.rpm` | `deploy/packages/agent` | Your own package repository, or Core's agent upgrades |

`scripts/package-repository.sh` makes a signed apt and yum repository from the agent packages, to serve from any web server of yours. It has two channels, `stable` and `testing`. [Install](INSTALL.md) describes each package.

## Telemetry

WeManageIt has no telemetry that reaches its makers, and none is planned. The source names no address of its makers, and an installation never reports to one by itself.

Two things can look like it, so they are named here:

- **The release check** asks the release feed once a day for the newest version. The feed is the one whoever built WeManageIt chose ([Releases](RELEASES.md#where-a-build-comes-from)); without one there is no check. It is a plain read without anything about your installation, and can be turned off or pointed at your own mirror ([Upgrades](UPGRADES.md)).
- **The usage report** under **Settings → Observability** is off and has no address. An administrator can enter a collector of their own, to count many installations they run.

The supporter key is checked offline and sends nothing.

## Before anything is made public

1. Read the report of the Git history's secret scan, and replace every credential it names.
2. Choose the addresses of the demo, the docs and the registry, and set them.
3. Decide who answers security reports, and enter the address in `SECURITY.md`.
4. Make the registry readable without an account, or mirror it.
5. Publish the release's files with their signatures (`wemanageit-install.sh`, `.sha256`, `.sig`, the packages, `SHA256SUMS`, `SHA256SUMS.sig`), and change `SECURITY.md` and this page to say so.
6. Remove `"published": false` from the pages that may be on the website ([Docs on the website](RELEASES.md#docs-on-the-website)). Check every statement on them about other products first.
