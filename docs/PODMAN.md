# Podman

WeManageIt manages Podman through Podman's Docker-compatible API, the same way it manages Docker. It needs API 1.41 or later, which Podman 3.4 and later provide; Podman 4.x or 5.x is recommended.

## Connecting

- **Core on the Podman host:** add an environment with the local socket: `unix:///run/podman/podman.sock` for rootful Podman (`systemctl enable --now podman.socket`), or `unix:///run/user/<uid>/podman/podman.sock` for rootless Podman (`systemctl --user enable --now podman.socket`). Mount that socket into the Core container at the same path. Docker's own rootless socket, `unix:///run/user/<uid>/docker.sock`, is accepted too. Other local socket paths are refused.
- **Agent servers:** start the agent with `-socket /run/podman/podman.sock` (or the rootless path), and give the agent's user access to the socket.
- **Over TLS:** Podman has no built-in TLS listener. Use an agent instead of exposing the socket over the network.

Core reads `/version` when it connects. A Podman engine is shown as **Podman \<version\> (Docker API \<version\>)** on the environment card, in the server header and in health (`engine: "Podman"`). Engines reporting an API older than 1.41 are refused with an explanation.

## What works the same way

Containers (create, edit, redeploy, start, stop, restart, pause, kill, duplicate, remove, logs, inspection, statistics, terminals and commands), images, volumes, networks, registry credentials for pulls, Compose stacks through `docker compose` against the Podman socket, Git deployments, moves, backups of volumes, vulnerability scans, and environment security restrictions.

## Differences handled

| Difference | What WeManageIt does |
| --- | --- |
| Podman's default network is called `podman`, not `bridge`. | `podman` is listed as predefined and cannot be removed, like `bridge`, `host` and `none`. |
| Podman's Docker-compatible API has no BuildKit. | Image builds on a Podman engine use `docker build` with BuildKit off, whatever builder the build names, and say so in the build output. Build secrets need BuildKit, so builds with secrets fail with an explanation; build them on a Docker engine. Buildx-only flags such as `--platform` lists may not work. |
| Statistics omit some fields, such as reclaimable cache. | Missing values are left out of the calculation rather than read as zero. |

## Not handled

- **Pods:** Podman's own pod API (`/libpod`) is not used, so pods are not managed as a unit. Their containers appear and are managed individually.
- **Quadlets and systemd units** are not read or written.
- **Rootless limits:** rootless Podman cannot publish ports below 1024 unless the host allows it, and bind mounts may need `:Z` SELinux labels on Fedora and RHEL. Use **Additional docker run options** or the Compose file for those.
- **`podman-compose`** is not used; Compose runs with the `docker compose` plugin against the Podman socket.

## Verification

`internal/server` `TestContainerOperations` connects to an engine answering as Podman 5.2 and checks: health reports Podman, the `podman` network is predefined and cannot be removed, an engine reporting API 1.40 is refused with the Podman message, and Podman sockets are accepted while other socket paths are not. `internal/imagebuild` `TestLegacyBuild` checks the classic build without BuildKit and the refusal of secrets.

Live acceptance (`PODMAN-LIVE`) still requires real rootful and rootless Podman 4 and 5 hosts: containers, Compose stacks, builds, statistics, terminals and backups.
