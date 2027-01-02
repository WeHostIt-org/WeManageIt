# Devices

**Infrastructure > Devices** lists every computer with an agent, servers and workstations alike: what it is, whether it keeps your policies, how far its updates are, who uses it, and when its warranty ends.

It manages Linux computers, and [Windows computers](WINDOWS.md) since their agent was added; Remote Assistance is for Linux only. [Other operating systems](#other-operating-systems) says how others can follow.

Core runs nothing on a device by itself. Updates are reviewed before they are installed, scripts go through Approvals, and nobody sees a screen unless the person at it says yes.

## Add a Device

1. Choose **Add Device** and give it a name.
2. Choose the **Profile**: a **Workstation** is a computer somebody works on, a **Server** is everything else.
3. Say whether it belongs to the company or to the person using it, and who that is.
4. Choose what the agent may do and report. The device decides this through its agent's options, so Core cannot change it later.
5. Run the command on the computer. Its code works once and expires, after 24 hours unless **Settings** says otherwise.
6. An administrator approves the device in **Servers**. Until then Core asks it nothing.

**Unused Install Codes** lists codes nobody used yet. **Remove** makes a code useless.

### People adding their own workstation

**People Add Their Own Workstation** in **Settings** lets anybody who signs in make a code for themselves. It is off at first. Such a code adds one workstation, for the person who made it. It cannot turn on scripts or terminals and cannot set tags, and the device still waits for approval. One person holds 5 unused codes at most.

## What a Device Reports

Read once a day, or as often as **Settings** says, and when you choose **Read Now**:

- system, kernel, start time, and whether a restart is needed and why
- vendor, model, serial number, processor, memory, disks and battery
- whether the disks are encrypted and Secure Boot is on
- on Windows also the edition and version, drives, BitLocker, TPM, Microsoft Defender or another antivirus, the firewall, local administrators and Remote Desktop: see [Windows](WINDOWS.md)
- installed packages, services, who is signed in, and network addresses, if the device shares them

A part the device does not share, or could not read, says so. It never shows as empty. What a device reports is cut to a size limit and cleaned before it is stored, because a device could send anything.

## Privacy

A workstation is a computer somebody sits at, so its agent shows Core less than a server's:

| | Always | Only when shared | Never |
| --- | --- | --- | --- |
| Workstation | Hardware, system, security state, waiting updates | Installed software, services, who is signed in, addresses, configuration files for Compliance, containers | Files, browsing, keystrokes, location, screenshots |

- Installed software and services are shared unless you choose otherwise. The other parts are not.
- `-share` on the device lists what it shares. Core cannot add to it.
- A workstation refuses every kind of work that is not listed as fit for one, also work a later version of Core may ask for.
- Files stay closed: the file manager, transfers and file integrity checks do not work on a workstation.
- Updates, scripts, terminals, backups and assistance each need an option of their own on the device.
- Who is signed in is shown only to people who manage the device.

### Personal devices

A **personal** device, workstation or server, is given only this work, whoever or whatever in Core asks:

- its inventory, without services, sign-ins and addresses: Core drops those even if the agent sends them
- its state: uptime, whether it needs a restart, its name and machine identity, the size and use of its disks, and load, memory and disk use
- a check which updates wait for it, which installs nothing
- remote assistance, after the person at it says yes on its screen
- upgrades of the agent itself

Everything else is refused. That covers installing updates and software, restarts, scripts, terminals, tunnels, remote desktops and jumps through it, files, containers and stacks, backups and restores, builds, reading configuration files for Compliance, network discovery, uptime checks from it, and collecting logs and metrics. Work a later version adds is refused too until it is on this list.

- Core checks this when work is requested and again when the agent takes it. The agent refuses the same work itself as soon as Core has told it that the device is personal, and remembers that after a restart. An agent older than this release relies on Core's checks.
- When a company device becomes personal, Core at once forgets services, sign-ins and addresses, cancels scripts, package updates and patch runs that wait for it, and ends running tasks, terminals and file transfers.
- A script run that waits for approval and was also meant for other devices has to be started again without this one.
- Only an administrator makes a personal device the company's.

Tell people what their device reports. The device's page shows it under **What Core May See and Do**, and on the device `systemctl cat wemanageit-agent` shows the options.

## Devices That Are Often Away

A laptop is not always on. A workstation's agent checks in now and then instead of staying connected.

- The page keeps the last report and says how old it is.
- **Read Now** on a device that is away waits for it: Core reads it when it connects.
- Reports that are due, patch runs and scripts of a policy with **Ask to run it on devices that missed it** also catch up then.
- A policy does not call a device compliant from an old report. After the days you choose, its result is **Not Known**.

## Groups and Policies

Groups are the groups of [Fleets](FLEETS.md), made by hand or from tags. **Groups** shows how each one stands, and **Set Hours** says when its devices may be updated.

A policy belongs to groups and says how each of their devices stands:

| Kind | Asks |
| --- | --- |
| Software | Which packages must be installed, with a lowest version if you like, and which must not |
| Security | Encrypted disks, Secure Boot, no waiting security update, no waiting restart; on Windows also an antivirus that is on and up to date, a firewall on every network, and a version that Microsoft still updates |
| Baseline | The device still matches its approved [Compliance](COMPLIANCE.md) baseline |
| Script | An [Action](ACTIONS.md) that runs on Server hosts has succeeded there in its deployed version |

A result is **Compliant**, **Violation**, **Not Known** or **Does Not Apply**. **Not Known** means that there is no recent evidence, and it is never counted as compliant.

A policy changes nothing on a device. **Run on Devices That Missed It** in a script policy's results asks for a run of its Action. That run waits for its approval as any other, and goes to devices you manage. Personal devices are left out.

With **Ask to run it on devices that missed it** Core asks by itself when a device that was away comes back. Once somebody rejects that run, Core does not ask for the same version of the script on that device again. A new version is asked for, and you can still run it by hand.

## Patch Runs

A patch run updates groups one after another, so the first group shows whether the updates are good.

1. Choose the groups in order, security updates or all of them, and when to restart.
2. **Review** lists each device, with why some are left out.
3. Somebody else approves the run, unless **Approve Patch Runs** is off in **Settings**.
4. Each group is updated in its hours, a few devices at once.

The next group starts only when no device of the group before is still being updated and at least one succeeded. A device that is away does not hold the others up; it is updated if it comes back before the run ends. The run stops after the number of failures you choose. **Stop** leaves every device that has not started as it is.

Each device's update is one of [Hosts](HOSTS.md): Core checks the packages again, holds the reviewed versions, runs the Procedure you chose around it, respects the backup gate and the Change Calendar, and keeps the evidence. A device with changes that were not in the plan fails instead of installing them. Linux package managers cannot undo every update, so keep a backup or snapshot of what matters.

People signed in to a workstation are told 5 minutes before it restarts.

## Remote Assistance

Somebody who manages a device can ask the person at it to share their screen. It is off until **Allow Remote Assistance** is on in **Settings** and the device's agent has the option.

1. **Ask to Help** on the device's **Remote Assistance** tab needs a reason and a recent sign-in.
2. A window on the device shows who asks, why, for how long, whether they can use the mouse and keyboard, and whether the session is recorded. No answer is a no.
3. After a yes, a window and a bar with **Stop Sharing** say who sees the screen and until when. The bar stays on top of everything; the person at the device can drag it elsewhere. Closing either ends the session, and so does anything that hides the bar or keeps covering it.
4. **Open Screen** shows it on the page. Only the person who asked can open it, and only once: closing the page ends the session. Ask again to continue.

A session ends when its time is up, when either side ends it, when the person who asked loses access to the device, or when assistance is turned off. Questions, answers and ends are in the audit log. A recording is kept with the other [session recordings](REMOTE-ACCESS.md), and a session can be recorded only if the question said so.

It needs:

- write permission on the device and [Terminal](TERMINALS.md) access to its Server
- the graphical gateway of [Remote Access](REMOTE-ACCESS.md)
- on the device: the agent as a systemd service, `x11vnc`, `zenity` or `kdialog`, and an X11 session. Wayland does not let one program show another's screen.

The screen reaches Core through the agent's own connection. The program that serves it listens on no port: the agent hands it one connection, so no other user or program on the device can connect, and it asks for a password made for that session besides.

The agent checks what the other side sends. Without permission to use the mouse and keyboard none of it passes, clicks never reach the bar, and no clipboard or file is passed.

## Lifecycle

**Lifecycle** lists owner, status, purchase, warranty and cost centre of each device, and which warranties end soon. **Download CSV** saves what is shown.

These facts are written down in the [Inventory](INVENTORY.md): **Open** goes to the device's page there, which also has notes, documents and links to [Work](WORK.md) tickets. CSV imports work there too.

## Who Can Do What

| | Who |
| --- | --- |
| See a device, its policies and its lifecycle facts | Read permission on its Server |
| Read it now, change who uses it, ask for its screen | Write permission on its Server |
| Add devices | Administrators, and everybody for their own workstation when self-service is on |
| Policies, group hours, patch runs, settings | Administrators |

[Tenants](TENANTS.md) do not have this page: it works with the platform's agents, groups and gateway.

## Command Line and API

- `wmi devices` lists devices, reads them, makes install codes and stops patch runs: see [CLI](CLI.md#devices).
- The API is under `/api/devices`: see [API](API.md#devices).
- MCP clients have `wmi_devices_list` and `wmi_devices_policies`, which only read.

## Other Operating Systems

[Windows](WINDOWS.md) has an agent. Agents for macOS and mobile systems are not part of this release. The parts below are made so that they can be added without changing Core's pages, policies or records.

**How Core talks to a device.** Core sends typed commands with a version: `capabilities.read`, `inventory.read`, `ownership.write`, `assist.start`, `assist.read` and `assist.stop`. No command carries a shell command line. The agent answers which commands it knows, in which version, whether each would run now, and why not. An agent that gets a newer version than it speaks says so, and Core asks again in the older one. An inventory names nothing that only one system has; the rest goes in free attributes.

**What each system needs.**

| | macOS | Mobile |
| --- | --- | --- |
| Runs as | A launch daemon, signed and notarised | Not an agent: the system's own management protocol and a push certificate |
| Inventory | `system_profiler` and installer receipts | What the protocol reports |
| Encryption | FileVault | Reported by the system |
| Updates | `softwareupdate` | The system's update command |
| Scripts | `zsh` through Actions | None |
| Assistance | Needs the person to allow Screen Recording once | None |

**In which order.**

1. macOS inventory, policies and updates.
2. Scripts and assistance there, each with its own security review.
3. Mobile systems, as a separate service, because they need a vendor account and accept no agent.

Each step needs signed builds and updates of the agent for that system, tests on real versions of it, and the privacy rules above.
