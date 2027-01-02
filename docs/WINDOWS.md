# Windows computers

WeManageIt manages Windows 10 (version 1809 and later), Windows 11, and Windows Server 2019, 2022 and 2025, on 64-bit Intel, AMD and ARM processors. An agent on the computer connects out to WeManageIt over HTTPS: no port is opened on it, and WinRM is not used.

## Connect a computer

**Environments > Connect Environment > Windows Server or PC**, or **Devices > Add Device** with **Windows** as the system. Both show two ways, with the same single-use code:

- **PowerShell**: open PowerShell with **Run as administrator** on the computer and run the command. It downloads the installer script from WeManageIt and runs it from memory, so the computer's script policy does not stop it and no script file stays behind. The script checks the agent against the signed release before it starts it.
- **Installer (MSI)**: download it, open it and paste the code. Group Policy, Intune and other tools install it without a window:

  ```powershell
  msiexec /i wemanageit-agent-windows-amd64.msi /qn CODE=WMI1-...
  ```

  A code connects one computer, so each needs its own. The code is hidden in Windows Installer's log. The MSI is not signed with a Windows code signing certificate yet, so Windows warns about an unknown publisher when it is opened by hand.

When public authorities do not trust WeManageIt's certificate, both ways pin its own authority, as the Linux command does.

The agent then waits for approval in **Servers**, or in **Devices**, like any other.

## What is installed

| What | Where |
|---|---|
| The service **WeManageIt Agent** (`WeManageItAgent`), which starts with Windows, runs as LocalSystem and restarts after a failure | Services |
| The program | `%ProgramFiles%\WeManageIt Agent` |
| Identity, log (`agent.log`, at most two files of 10 MB) and, for the MSI, `setup.log` | `%ProgramData%\WeManageIt Agent`, which only administrators and the system can open |

`wemanageit-agent.exe service status` says whether the service runs. The agent refuses an identity file that other users of the computer could have changed.

## What you see

Each Windows computer has a page in **Devices**. **Show systems** in the list narrows it to Windows.

- **Overview**: how it stands, until when Microsoft gives it security updates, why a restart is needed, version and build, hardware, drives, battery and who is signed in.
- **Security**: Microsoft Defender or another antivirus and how old its definitions are, the firewall for each kind of network, BitLocker and whether a recovery password exists, Secure Boot, the TPM, User Account Control, Remote Desktop, SMB 1 and the local administrators.
- **Services** and **Software**, as Windows lists them. Software that a person installed only for themselves is not in the list.

A computer without Docker shows as **Online** in **Environments**, and its card opens its page in Devices.

The end dates come with WeManageIt and follow Microsoft's release pages. Windows 10 counts as supported longer only when the computer reports Extended Security Updates. What Windows does not answer reads **Not Known**.

A [policy](DEVICES.md#groups-and-policies) of the kind Security can ask for an antivirus that is on and up to date, a firewall on every network, and a version that Microsoft still updates.

A workstation reports only what was chosen when it was added. The names of its local administrators are left out unless it shares who is signed in.

The agent reads all this with PowerShell scripts that are part of it. WeManageIt cannot send it others this way.

## Updates

**Updates** on a computer's page uses the same [reviewed plans](HOSTS.md#reviewed-package-updates) as Linux servers. It needs **Host Management** for the computer and the agent's option to install updates.

1. **Check for Updates** asks Windows Update, or the WSUS server that the computer uses, what is missing. This can take minutes.
2. **Review Plan** keeps which updates, by KB number and revision, and what happens about a restart.
3. **Run Now** or **Run in the Next Window** installs exactly those. When Microsoft has replaced one since, it is not installed: check again and review a new plan.
4. After a restart, WeManageIt waits up to an hour, or longer when **Allow for a restart** says so, and checks that nothing of the plan is still missing.

Antivirus definitions are not listed, as Windows installs them itself. Previews and new versions of Windows are named but not installed from here. Updates cannot be simulated on Windows, and there is no undo from here. Installing hotpatches without a restart needs Azure Arc, which WeManageIt does not set up.

**History** is what Windows Update did before, with the reason for a failure.

### Who decides when

In **Devices > Groups > Set Hours**, a group says who decides when its Windows computers update:

- **Windows** (the default): nothing changes on the computer.
- **WeManageIt**: the agent turns automatic installing off with the Windows policy for it. From then on **nothing installs until somebody starts a patch run**, so use this only for computers that are patched from here.

WeManageIt does not take over a computer whose updates are managed by WSUS, Configuration Manager, Intune or Group Policy; its page says so under **Problem**. A computer in several groups is decided by WeManageIt when one of them says so. Setting the group back, or removing the agent, puts the previous setting back.

## Control

What runs on a computer is asked when you open it, and nothing of it is stored. Who may change the device sees it; every change is audited with its name. Changing something needs the agent's option **Host Scripts** or **Host Terminal**.

- **Services**: start, stop and restart them, and choose how they start.
- **Scheduled Tasks**: what each one runs, as whom, when, and how the last run ended. Run, stop, enable and disable them.
- **Processes**: processor share, memory and account, on servers only. **End Process** ends the one you saw: when Windows has given its number to another program since, nothing happens.
- **Event Logs**: any log, by level, time, event ID, source and text, on servers only. Reading stops at a limit; **Older Events** goes on from there.

The agent refuses to stop itself, to end a process that hosts services (stop the service instead), and to end one without which Windows stops. None of this shows for a personal device, and a workstation never shows its processes or event logs.

### Terminal

**Terminal** opens Windows PowerShell, PowerShell 7 or a Command Prompt as SYSTEM, for administrators of WeManageIt. Everything started in it ends with it. It needs the agent's option **Host Terminal**. See [Terminals](TERMINALS.md).

### Scripts

A PowerShell [Action on hosts](ACTIONS.md) runs on Windows too, with PowerShell 7 when it is installed and Windows PowerShell 5.1 otherwise. **Run As** is `root` or `system` for SYSTEM, `localservice` or `networkservice`; other accounts would need their password and are refused. The run fails when the script calls `exit` with another number than 0, or when its last program ended with one. What it started and left behind ends with it. Scripts in other languages are skipped on Windows.

### Files

**Files** shows the drives, then their folders ([Files](FILES.md)). It needs **Host Management** and, for changes, **Allow File Changes**. Closed are the places that hold Windows itself, its accounts and passwords, other people's keys and the agent's own files, also through links and short names. A replaced file keeps its access list. Windows has no Unix modes, so **Permissions** is not offered, and a file is not moved from one drive to another: copy it and delete the old one.

### Remote Desktop

WeManageIt opens the computer's own desktop in the browser, with no port open to the network:

1. Allow Remote Desktop in Windows (**Settings > System > Remote Desktop**).
2. Give the agent the option **Remote Desktop**. It lets Remote Access reach port 3389 of this computer and nothing else.
3. Save a [Remote Desktop Credential](REMOTE-ACCESS.md) whose allowed hosts include the computer's name in WeManageIt, in lower case.
4. In **Remote Connections**, add a connection to the server and choose **The Server's Own Desktop (RDP)**.

Access policies, approvals and recording cover it like every other desktop. Windows 10 and 11 show the desktop to one person at a time, so connecting locks the screen of who sits there. Home editions cannot be reached.

## Protect

### Backups

[Backup policies](BACKUP-POLICIES.md) back up folders and whole drives, such as `D:\Shares` or `C:\`. They need the agent's option **Backups**.

- The agent reads from a shadow copy, so files that are open, such as an Outlook data file, are saved as they were at that moment. When Windows cannot make one, the run continues without it and ends as **Incomplete**.
- The agent fetches restic, the backup program, itself and checks it against the checksum built into the agent.
- The page file, the hibernation file and other files that Windows makes again are left out of a whole drive.
- A backup of `C:\` brings back files. It is not an image of the computer: it does not make a new disk start Windows.

On ARM computers, files are read without a shadow copy.

### Vulnerabilities

[Vulnerabilities](VULNERABILITIES.md) scans Windows computers too, with **Host Management** on. Docker is not needed. **Security** on the computer's page shows the worst findings.

- **Windows and Microsoft Edge** are checked by their exact build against Microsoft's monthly security documents of the last two years. Each finding names the update that fixes it. Install it from [Updates](#updates).
- **Common programs**, such as Chrome, Firefox, 7-Zip, Git, VLC, PuTTY, WinSCP and Visual Studio Code, are checked against the National Vulnerability Database. WeManageIt sends it the program's name and version and nothing about the computer. Turn this off in the settings of Vulnerabilities. Programs it does not know are not checked, and neither are Microsoft Office, SQL Server and .NET.
- A new computer is scanned within minutes of its approval, and then with the full scan.
- A workstation that does not share its software is checked for Windows only.

Without internet access, upload Microsoft's documents under **Policy > Exploitation Data**.

### Firewall

The **Firewall** workspace shows the computer's rules, what listens on it and, when Windows logs them, the packets it dropped. With the agent's option **Firewall Rules**, [rule sets](FIREWALL.md#windows-firewall) apply to it too, and an unconfirmed change undoes itself.

### Security baseline

[Compliance](COMPLIANCE.md) checks Windows computers every day against **Windows hardening L1**: 30 settings, such as the password and lockout rules, User Account Control, SMB 1 and signing, Remote Desktop, Microsoft Defender, Windows Firewall and what the Security log records. Each finding says what to change. The checks only read. A setting that Windows does not answer does not count.

With [Assessments](ASSESSMENTS.md) on, the pack **Windows** runs the same checks.

### Sign-ins

With log collection on (**Observe**), a Windows server sends the events of its Security log about:

- failed sign-ins, and sign-ins at the computer or over Remote Desktop
- accounts that were created, deleted, locked out or given a new password
- new members of groups
- a changed audit policy and a cleared Security log

Each is one line that reads the same in every language of Windows, such as `Windows sign-in failed from 203.0.113.5 over the network (wrong password) for FRONT\bob`. Sign-ins to shared folders are left out. To keep the whole log, add the source **Windows Event Log** with the channel `Security`. Workstations never send their sign-ins by default.

[Detections](DETECTIONS.md#the-starter-pack) has starter rules for them: guessed passwords, a sign-in after failures, a new account, a new administrator, a cleared log and a new service. They are drafts until you enable them.

Windows records only what its audit policy asks for. The baseline says when sign-ins or account changes are missing from it.

## Accounts, roles and programs

Like the parts under [Control](#control), these are asked when you open them, nothing of them is stored, and each change is audited with its name. New accounts, passwords, roles, SQL Server backups and everything in Active Directory are for administrators of WeManageIt only. A password you type goes to the computer once; it is in no log and no record.

- **Accounts**: the local accounts and groups. Add, enable, disable, unlock and delete an account, give it a new password, and put it in a group or take it out. A domain controller has no local accounts.
- **Server Roles** (Windows Server): the roles and features, and what waits for a restart. Adding or removing one can take many minutes and goes on while you look at other pages. Adding Active Directory's role does not make the server a domain controller: that is still done on the server.
- **Program Updates**, on the **Software** page: programs with a newer version in winget or Chocolatey, updated one by one. Microsoft does not support winget for SYSTEM, as which the agent runs, so on some computers it finds nothing. Programs that somebody installed only for themselves are not seen.

A server also gets a page for each of these that it has:

| Page | Shows | Changes |
|---|---|---|
| **IIS** | Sites with their addresses and when their certificates end, and application pools | Start and stop a site or pool, recycle a pool |
| **Hyper-V** | Virtual machines with their state, memory, checkpoints and replication | Start, shut down, turn off, restart, save, pause and resume one, and make a checkpoint |
| **Active Directory**, on a domain controller | The domain, its controllers and whether they copy from each other, and people | Enable, disable and unlock somebody, set a password, change groups |
| **SQL Server** | Each instance with its databases, their state, size and last backup | Back a database up |

**Back Up Now** writes `WeManageIt-<database>.bak` to SQL Server's own backup folder and replaces the one it wrote before. It is a copy-only backup, so it does not disturb the chain of another backup tool. To keep versions of it elsewhere, add the folder to a [backup policy](#backups).

SQL Server may not let SYSTEM see or back up its databases; the page then says so. To allow it, run this in each instance:

```sql
ALTER SERVER ROLE sysadmin ADD MEMBER [NT AUTHORITY\SYSTEM];
```

## Docker

Where Docker runs, the agent reaches it through its named pipe, `\\.\pipe\docker_engine`, and containers, images, volumes and Stacks work as on Linux. Another address goes in the agent's `-socket` option.

- Windows Server runs Windows containers only. Docker does not support Docker Desktop, which runs Linux containers, on Windows Server.
- Docker Desktop runs only while somebody is signed in, unless it is set up otherwise, so Docker can be away while the computer is online.
- The container form is made for Linux containers and does not take Windows mount paths: use a Compose file for those.
- Restricting what the agent may do with Docker, and building images on the agent, are not available on Windows.

## Change what the agent may do

The options are set on the computer and not from WeManageIt, so somebody who takes over an account cannot give themselves more. **Change Agent Options** on the Server's card writes the PowerShell command that sets them. When the agent does not stay running with the new options, the previous ones go back.

## Make one on Proxmox

WeManageIt makes Windows machines from a Proxmox template, sets them up and installs the agent: see [Windows guests](PROXMOX-PROVISIONING.md#windows-guests).

## Upgrade

Agents upgrade from WeManageIt like those on Linux ([Upgrades](UPGRADES.md)): the agent checks the new program against the signed release, and the old one goes back when the new one does not connect. Opening a newer MSI updates the agent too and keeps its connection and options; an older one changes nothing.

## Remove the agent

In **Settings > Apps > Installed apps** when the MSI installed it. Otherwise, as an administrator:

```powershell
& "$env:ProgramFiles\WeManageIt Agent\wemanageit-agent.exe" service uninstall
```

The data in `%ProgramData%\WeManageIt Agent` stays. Revoke the server in WeManageIt too.
