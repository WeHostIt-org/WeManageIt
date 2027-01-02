# Support

WeManageIt is supported by its community, best effort. Nobody promises an answer or a time. This page says what is looked after and where to ask.

## Which versions get fixes

| Version | Bug fixes | Security fixes |
|---|---|---|
| The newest release | Yes | Yes |
| The last release of the major version before it | No | Serious ones, for 3 months after the new major version |
| Anything older | No | No: upgrade first |

Fixes come as a new release, not as patches to an old one. [Upgrades](UPGRADES.md#supported-upgrade-paths) says how to get to the newest from where you are.

## Release cadence

There is no fixed calendar. A release is made each time tested changes are merged to the released branch, often several in a week and sometimes none for a while. Version numbers follow what changed:

- **Patch**: fixes only.
- **Minor**: new features. Existing setups keep working.
- **Major**: something you must act on. The release notes start with it.

## What it is made for

| Part | Supported | Notes |
|---|---|---|
| Core's host | Linux on x86_64 and arm64 | Containers, or [native](NATIVE.md). Windows and macOS run it natively and get less testing |
| Docker Engine | 24.0 and later | Compose 2.20 and later |
| PostgreSQL | 18 | The Compose files bring it |
| Valkey | 9; Redis 7 and later work | The Compose files bring it |
| Agents | Core's version, and older ones | Agents newer than Core are not supported |
| Agent hosts | Linux with systemd on x86_64, arm64 and armv7 | Other [platforms](AGENT-SETUP.md#platforms) do backups |
| Windows agent hosts | Windows 10 (version 1809 and later), 11, Server 2019, 2022 and 2025 on amd64 and arm64 | See [Windows computers](WINDOWS.md). New, and not tried on real Windows computers yet |
| Kubernetes | The versions Kubernetes itself still supports | |
| Browsers | The newest two versions of Firefox, Chrome, Edge and Safari | |

## Where to ask

| You have | Go to |
|---|---|
| A question | The [guides](../README.md#documentation) and the [FAQ](FAQ.md), then an issue with the **Question** template |
| A bug | An issue with the **Bug** template. Add what `wmi admin self-check` prints |
| An idea | An issue with the **Feature** template |
| A security problem | [The security policy](../SECURITY.md), never a public issue |

Look for an existing issue first. Leave out passwords, tokens, addresses and names: logs often hold them.
