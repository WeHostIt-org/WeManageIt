# Proxmox provisioning

Provisioning creates Proxmox VE guests that come up ready to use: named, addressed and configured by a profile, with the WeManageIt agent if the profile includes it. It also checks guests made outside WeManageIt against a profile, and can bring them in line. Open a cluster on **Infrastructure → Proxmox** and choose its **Provisioning** tab. Only administrators use it.

Nothing is configured for you. WeManageIt ships no default profile or step: the example below is a starting point to copy.

## Steps and the Step Library

A step is one thing a guest needs: a package, a file, a service, a user, a cloud-init fragment, or a call to another WeManageIt module. The **Step Library** keeps them:

- **Typed** and **Custom Shell** steps have an **Apply** script and a **Check** script, both POSIX shell, run as root on the guest. Check exits 0 when the step is already in place; Apply runs only when it is not, so running a profile twice changes nothing the second time.
- **Cloud-Init** steps are cloud-config merged into a virtual machine's user-data.
- **Integration** steps run in WeManageIt (**Runs On** WeManageIt) through a hook another module offers, such as installing the WeManageIt agent with a one-time enrolment. A step whose module is not configured shows **Disabled** with the reason, and is skipped.
- **Parameters** are what a step asks for, each with a label, a type (`text`, `number`, `list`, `select`, `checkbox`, `multiselect` or `secret`), a default and a hint. A `checkbox` gives `yes` or `no`; a `multiselect` gives the ticked `options`, separated by spaces. A secret parameter's value is sealed in the vault and never shown again.
- **Operating Systems** and **Roles** limit where a step runs; empty means everywhere.

**Start From a Template** fills a new step from a blank pattern with placeholders and nothing filled in: SSH hardening, firewall (nftables), packages, DNS, time zone, unattended upgrades, QEMU guest agent, users and keys, break-glass password, the WeManageIt agent, NetBird, Tailscale, the CrowdSec agent, Fail2ban, custom shell, cloud-init and an Ansible playbook.

### Built-in steps: updates and packages

Two steps are always in the library. Pick them in a profile's **Choose a step**; there is nothing to add first. They are marked **Built In**, cannot be edited or removed, and a new version of WeManageIt updates them in every profile. They work on Debian and Ubuntu.

- **Update packages during setup** brings every installed package up to date once, and notes that on the guest (`/var/lib/wemanageit/updated-during-setup`), so running the profile again does not update it again. It never turns on automatic updates; use the **Unattended upgrades** template for those. New kernels are installed, and no package is removed. With **Restart Afterwards If an Update Needs It** (on by default), a guest that WeManageIt is creating restarts a minute after its last step when an update needs it. A guest that already exists, or one set up with a command from the **Bootstrap** tab, is never restarted: the step's result says when a restart is due.
- **Install packages** installs what you tick, and any other Debian package named under **More Packages**. **Docker Engine and Compose** comes from Docker's own repository (`download.docker.com`), so the guest must reach it. A guest that already has a `docker` command keeps the one it has, and the step stops rather than remove a package that is in the way. **QEMU Guest Agent** is left out of LXC containers.

Steps run in the order of the profile. Put **DNS**, and whatever else the guest needs to reach the internet, before these two, and the updates before the packages.

Both show as missing on a guest that was set up before they were in its profile. **Apply Profile** then runs them there once, which updates that guest's packages.

### The CrowdSec agent step

The **CrowdSec agent** pattern joins a guest to a central CrowdSec Local API, instead of running one on every guest. The guest gets its login in one of two ways.

**Registered beforehand**, for a few guests or a strict list of machines:

1. On the machine with the Local API, register the guest first, with a password you choose: `cscli machines add web-01 --password '<password>' -f /dev/null`. (`-f /dev/null` keeps that machine's own credentials file as it is.)
2. In the profile, set the step's **Local API URL** and **Machine Password**. **Machine Name** is the guest's name unless you change it. To give each guest its own password, type it in the create wizard.

**Auto-registration token**, for guests that come and go. Both sides need a CrowdSec release that knows it (`cscli lapi register --help` lists `--token`):

1. On the machine with the Local API, turn on `api.server.auto_registration` in `/etc/crowdsec/config.yaml.local`: `enabled: true`, a `token` of at least 32 characters, and the `allowed_ranges` your guests register from, as narrow as you can. Restart CrowdSec there.
2. In the profile, leave **Machine Password** blank and set **Auto-Registration Token**. The guest registers itself under **Machine Name** and is accepted at once.

The token is one reusable secret for all your guests: anyone who has it and an address in the allowed ranges can register a machine. WeManageIt keeps it sealed in the vault, but it is in the bootstrap script each guest fetches and runs, in readable form, and on `cscli`'s command line while the guest registers. So root on any guest may have seen it. Keep `allowed_ranges` down to the network your guests are on, change the token on the Local API and in the profile from time to time and whenever it may have leaked, and remove machines you do not know with `cscli machines delete`. Where that is too open, register each guest beforehand instead. A machine name registers only once: when you make a guest again under the same name, delete the old machine first with `cscli machines delete`. When both a password and a token are set, the password is used.

The step installs CrowdSec, writes the machine login to `/etc/crowdsec/local_api_credentials.yaml` (readable by root only; the file it replaces is kept beside it once as `local_api_credentials.yaml.before-wemanageit`), turns off the guest's own Local API in `/etc/crowdsec/config.yaml.local`, checks that the central Local API accepts the login, and restarts CrowdSec. If it cannot, the step's result says why: the login was refused, or CrowdSec's last log lines. A `config.yaml.local` with settings of your own is never overwritten; the step asks you to add the line. If CrowdSec's repository does not have the guest's release yet, the system's own package is installed.

Put the step after the one that connects the guest to your private network, if the Local API is only reached there. A step added to your library from an older version of this pattern keeps its old script, which could not register the guest or had no token: add the step again from the template and use it in your profiles.

Ansible is optional: the Ansible playbook template runs a playbook on the guest if you want it. WeManageIt does not need it.

## Variables

Steps use variables as `{{name}}`; `{{name|q}}` quotes the value for the shell. Values come from, in order:

1. the values given in the create wizard,
2. the step's values in the profile,
3. the profile's variables,
4. the shared variables in **Settings**,
5. the step's parameter defaults, which may use the built-in names, such as `{{guest.name}}`.

Built in: `guest.name`, `guest.ip`, `guest.vmid`, `node`, `role` and `profile.version`. A step that uses a variable with no value is skipped, and the dry run says which. A step parameter that is not **Required** may be left blank: the step then runs without it, such as the DNS step without a search domain. A profile whose steps use a variable nothing gives shows **No value** in the list.

Built-in names cannot be given in the wizard. Secret values are sealed in the vault. They are masked in dry runs, diffs and exports, never written to Activity, and only the bootstrap script a guest fetches once holds them. A name that holds a secret at any level stays masked, whatever a later level or the wizard gives it, and an empty secret in the wizard keeps the profile's value.

Cloud-init steps cannot use secrets: their user-data is a file on the node until the guest's first boot. Put secrets in script steps.

## Profiles

A profile is an ordered list of steps with their values, and variables. **Includes** puts other profiles' steps first, so a baseline can be shared.

- Saving a profile needs a recent sign-in, and every save keeps a version (**Versions**).
- **Show Changes** compares your edit with the saved profile, line by line, secrets masked.
- **Dry Run** renders the whole script for an example guest, secrets masked, and runs nothing.
- **Export** gives YAML without secret values; **Import YAML** reads it back. Secrets must be entered again after an import. With **Replace**, the import first shows each step it would change with its diff, and only replaces the versions shown; each replaced step is recorded in Activity with its diff, as every step save is.
- Step, profile and network names are unique within a tenant, and each tenant has its own settings and shared variables.
- A create request keeps the profile and its steps as they were when it was made, so a later edit never changes what an approved plan runs.
- **Outbound Path** says how the profile's guests should reach out: **Through an Uplink**, **Internal Only**, or no expectation. [Network Paths](NETWORK-PATHS.md) reports a guest whose way out differs (**Differs from profile**).

### Example: a Debian baseline

Copy this into **Import YAML**, then fill in the placeholders. It is an example only: check every value against your own policy.

```yaml
profile:
  name: debian-baseline
  description: Example baseline for Debian guests
  variables:
    - name: ntp
      value: ntp.example.org
    - name: admin_user
      value: ops
  steps:
    - step: time-sync
    - step: admin-user
    - step: ssh-hardening
steps:
  - name: time-sync
    kind: typed
    apply: |
      apt-get install -y chrony
      echo "server {{ntp}} iburst" > /etc/chrony/sources.d/wmi.sources
      systemctl restart chrony
    check: grep -q {{ntp|q}} /etc/chrony/sources.d/wmi.sources
    os: [debian]
  - name: admin-user
    kind: typed
    apply: useradd -m -s /bin/bash -G sudo {{admin_user|q}}
    check: id {{admin_user|q}}
  - name: ssh-hardening
    kind: typed
    apply: |
      printf 'PasswordAuthentication no\nPermitRootLogin no\n' > /etc/ssh/sshd_config.d/10-wmi.conf
      systemctl reload ssh
    check: grep -q '^PasswordAuthentication no' /etc/ssh/sshd_config.d/10-wmi.conf
```

## Settings

- **Naming Pattern** names new guests from the same variables, such as `{{role}}-{{node}}-{{guest.vmid}}`. A name typed in the wizard wins.
- **WeManageIt Address** is where guests report; **WeManageIt IP Address**, when set, is used by guests whose resolver does not work yet.
- **Snippet Storage** and **Snippet Directory**: Proxmox storage with the snippets content type and its path on the nodes, for cloud-init user-data.
- **Node Agents**: the Server whose WeManageIt agent runs on each node. Provisioning writes snippets and runs `pct exec` through it.
- **Shared Variables** for every profile.
- **Alert when a managed guest drifts from its profile** and **Alert when a guest is unmanaged**, both off by default.

## Templates

**Templates** builds a virtual machine template from a cloud image: the node downloads the image (an https address and its SHA-256 or SHA-512 checksum, both required), creates a virtual machine that imports it as its disk, adds a cloud-init drive and converts it to a template. Each template shows its age, and **Rebuild Due** after 30 days; **Rebuild** builds it again from the same image address and checksum. Building needs a recent sign-in and passes the [Change Calendar](CHANGE-CALENDAR.md).

The two storages need the right content types, set in Proxmox under **Datacenter**, **Storage**, the storage, **Edit**, **Content**:

- **Image Storage** (such as `local`) holds the downloaded image and needs **Import**. The Import content type needs Proxmox VE 8.4 or newer.
- **Disk Storage** holds the template's disk and its cloud-init drive and needs **Disk image**. It must exist on the node: a single server set up without LVM may have no `local-lvm`, and then `local` with **Disk image** ticked works.

WeManageIt checks both before it starts and says which storage lacks what. The download from **Storage** checks the same for the content type chosen.

**When a build fails**, the execution's log shows the step that failed and Proxmox's own reason after "Proxmox answered". Common reasons are a storage without the content type above, a storage that does not exist on the node, a guest ID already in use, and too little free space on the disk storage. Fix the cause in Proxmox, then build again. A build that failed after the download leaves its image on the image storage; the next build of the same name removes that one file first and downloads and checks the image again.

## Networks and addresses

The **Networks** tab is the address registry. A network has a CIDR, a gateway, DNS servers, a search domain, reserved ranges (never given out), pools (where guests get addresses), and the bridge or SDN VNet and VLAN tag guests join. Networks may not overlap, and a gateway or range outside the network is refused. The create wizard also refuses a gateway outside the guest's network.

**Addresses** lists what is recorded, with the next free address of each pool; **Record Address** records one by hand, or takes the next free one. The create wizard records the address it gives a guest, and refuses a static address already recorded.

## Creating a guest

**Create** asks for the kind (virtual machine or LXC container), profile, template (a virtual machine template, or a container template such as `local:vztmpl/debian-12-standard_12.7-1_amd64.tar.zst`), node, storage, bridge and VLAN, cores, memory and disk, tags, name, address (DHCP, static, or the next free address of a pool), SSH keys and extra cloud-init, for a Windows template whether to install the agent ([Windows guests](#windows-guests)), **Console Login** (off by default, see [below](#console-login)), **Backup Job** (administrators: a Proxmox backup job from the Backups tab), and **Expose**: internal only (the default), or an app published through a connected proxy, private behind a sign-in or public with a reason ([Expose through the proxy](PROXMOX.md#expose-through-the-proxy)). The exposure is checked, rights included, before anything is made, and applied once the guest exists.

**Dry Run** shows the plan: each action in order, the address, the profile's steps and which are skipped (a step WeManageIt runs, such as the agent enrolment, shows **Runs at Create**: it makes its values, such as `agent.install`, when the guest fetches its script, so the dry run does not count them as missing), warnings (another guest with the same name, no agent on the node) and the bootstrap script with secrets masked. To create, type the guest's name; creating needs a recent sign-in and passes the Change Calendar. It runs as an execution:

1. Ask Proxmox for the next free guest ID, and render the bootstrap and the cloud-init user-data. A profile that cannot render fails here, before anything is made.
2. Clone the template (virtual machine) or create the container. Only then is the guest recorded with its profile and address.
3. Set cores, memory, network, address, SSH keys and tags; grow the disk.
4. Virtual machines: write the cloud-init user-data as a snippet through the node's agent (sent base64-encoded, so nothing in it reaches the shell), which runs the bootstrap on first boot. The snippet is deleted and `cicustom` cleared once the bootstrap reports it finished. Without snippet storage or a node agent, WeManageIt runs the bootstrap through the QEMU guest agent once the guest is up, so the template must already have `qemu-guest-agent` installed. Stock cloud images, such as Debian's genericcloud, do not: Proxmox's own cloud-init sets only users, keys and the network, so nothing installs it, and after 10 minutes the execution shows the command to run in the guest by hand. For guests set up without a hand, set a snippet storage in the provisioning settings and map the node to the Server whose agent runs on it.
5. Containers: run the bootstrap with `pct exec` through the node's agent.
6. Start the guest. With the **WeManageIt agent** step in the profile, the guest enrols as a Server with Host Management on. Approve it on the **Servers** page; the inventory then links a virtual machine to it by its machine identity. Until it is linked, the guest's **Onboarding** tab says what is missing.
7. With a **Backup Job**, add the guest's ID to that job's list of guests (passing the Change Calendar when the creation is asked for, audited as `proxmox.backupjob.save` with the list before and after). A job for every guest covers it already, and a job for a pool is left alone with a warning to add the guest to the pool in Proxmox. The plan says which; a job that cannot take the guest is reported in the execution and the guest is kept. To back up its files through WeManageIt too, add the Server to a backup policy as for any Server.

Template builds and creates on a cluster run one at a time, so two never take the same guest ID. **Recent Creations** lists each request and its execution. A lost agent task ends as outcome unknown, never as a success.

### Console login

A new guest has no password, so its console is of no use when the network or SSH fails. Tick **Console Login** when you create it, and WeManageIt makes a random password for it and keeps it, sealed, as the guest's break-glass password. Nobody sees it at creation: it is not in the plan, the execution's log or Activity. Read it with **Reveal Break-Glass Password** on the guest's **Onboarding** tab, which names the account to sign in with:

| Guest                                            | Account                                                                    |
| ------------------------------------------------ | -------------------------------------------------------------------------- |
| Container                                        | `root`                                                                     |
| Virtual machine with a profile and snippet storage | `root`, set by cloud-init 22.3 or newer; the snippet holds only its bcrypt hash |
| Windows virtual machine                          | `Administrator`, the built-in administrator                                |
| Any other virtual machine                        | The template's cloud-init user, or the image's own user, such as `debian`  |

It does not turn on password sign-in over SSH; the image's own setting stays. A profile with a break-glass step replaces the password with a new one for `root` once the guest reports the step applied it. The [Create Proxmox Guest](flow-nodes/create-proxmox-guest.md) step of a Flow does not offer it.

### Windows guests

A template whose system in Proxmox is a Windows one (**Options > OS Type**) makes a Windows guest. Profiles, SSH keys and cloud-init are for Linux, so the form refuses them for it. Instead, WeManageIt sets the guest up through the QEMU guest agent once Windows is up:

1. Wait until Windows has finished its own setup, up to 45 minutes. When the guest agent does not answer within 10 minutes, the execution says so and leaves the guest as the template made it.
2. Set the password of the built-in administrator, with **Console Login**. Sign in as `Administrator`, or what that account is called in the language of Windows; the execution names it.
3. Set the address and DNS servers, unless the address is from DHCP.
4. Extend drive C: to the disk's new size. A recovery partition behind C: stands in the way of that, so leave it out of the template or put it first.
5. Name the computer after the guest. Windows takes names of up to 15 characters.
6. With **Install the WeManageIt Agent**, install it with Host Management, Host Scripts, the terminal and Windows updates on. Approve it on the **Servers** page, as any Server. This needs Core's public HTTPS address in Settings.
7. Restart, for the name.

What one of these steps could not do is in the execution, and the others still run. Passwords and the agent's key never appear on a command line in the guest. The guest keeps the template's kind of network card and disk, because Windows has the drivers for those. Creating on the same cluster waits until the setup has ended.

To make the template:

1. Install Windows in a virtual machine, with the [VirtIO drivers](https://pve.proxmox.com/wiki/Windows_VirtIO_Drivers) for its disk and network card. Windows 11 and Server 2025 also want UEFI and a TPM.
2. Install the VirtIO guest tools, which bring the QEMU guest agent, and turn **QEMU Guest Agent** on under **Options**.
3. Install the updates and programs that every guest should have, but not the WeManageIt agent.
4. Run `C:\Windows\System32\Sysprep\sysprep.exe /generalize /oobe /shutdown /unattend:C:\unattend.xml`, with an answer file that skips the questions of the first start. Without one, Windows waits for somebody at its console. Without Sysprep, every guest has the same identity, which Active Directory and WSUS do not take.
5. Convert the machine to a template.

## The bootstrap script

The bootstrap is one idempotent shell script per guest. It fetches with a one-time enrolment token (valid 24 hours, fetched once), runs each step's check and, where needed, its apply, and reports each result to WeManageIt. Reports carry the token in a header read from a file only root can read, never on a command line; the step names come from the script WeManageIt rendered, and the script's last report spends the token, so later reports are refused.

Each step runs in a shell of its own: `exit` ends only that step, `set -e` stops it at its first failing command, and a failed step is reported while the rest carry on. A variable or directory a step sets is not there for the next one; use the profile's variables for that.

The command that fetches the script is careful, because a guest runs it unattended on its first boot. It keeps trying for about five minutes while the network, the resolver or WeManageIt is not up yet, installs `curl` on Debian when it is missing, and runs only a complete script made by WeManageIt, never a proxy's error or sign-in page. When it gives up, it says why on its output (for a virtual machine, `/var/log/cloud-init-output.log`), in the system log under `wemanageit` and on the guest's console.

**When a guest's steps never ran**, **Recent Creations** and the guest's **Onboarding** tab say so:

| Shown                  | Means                                                                           | Do                                                                                                                                                              |
| ---------------------- | ------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Script Not Fetched** | The guest did not ask for its script within 15 minutes of its creation.         | Look at the guest's console: it has no network, or cannot reach the **WeManageIt Address**. Then make a new command with **Bootstrap** and run it in the guest. |
| **Script Failed**      | The guest asked, but WeManageIt could not make the script; the reason is shown. | Fix the reason. The guest's own command still works, as nothing was given out.                                                                                  |
| **Script Unfinished**  | The guest fetched its script but did not report the end within 2 hours.         | Read the results that did arrive, and the guest's log.                                                                                                          |

**Bootstrap** makes the one-line command to run as root on a guest of a cluster: it needs a recent sign-in, the guest must be in the cluster's inventory, and its node and kind come from the cluster. Steps that run in WeManageIt (a break-glass password, an agent enrolment) are skipped by such a command unless WeManageIt is creating that guest. **Checks only** reports what is in place and changes nothing.

## Onboarding, adoption and drift

Each guest has an **Onboarding** tab: its profile and version, and each step's last check. For a guest made outside WeManageIt:

- **Dry Run** renders the profile's script for the guest, secrets masked.
- **Run Checks** runs only the checks, needs a recent sign-in, and does not mark the guest managed or bind it to the profile.
- **Apply Profile** runs the steps; type the guest's name. It needs a recent sign-in and passes the Change Calendar. The guest is bound to the profile once the run succeeds. Neither runs while another operation on the guest is waiting or running.

Both run through the agent of the guest's Server. A guest without a linked Server is reached through Proxmox instead, so the profile that installs the agent can run: a virtual machine through its QEMU guest agent (it must be installed and running, and the cluster's API token needs the right to use it), a container with `pct exec` through its node's agent (**Node Agents** in Settings). When neither works, the error says what is missing.

**Unmanaged** lists guests (not templates) that no profile created or adopted. When on in Settings, the drift alert (warning, one per guest) is raised when a reported check failed and resolved when every check passes, and the unmanaged alert (info, one per cluster) is raised by the cluster poll while it has unmanaged guests.

**Reveal Break-Glass Password** appears when a profile or **Console Login** set one, and shows the account it is for. It needs an administrator, a recent sign-in and a written reason of 10 characters or more, and is recorded in Activity as `proxmox.guest.breakglass.reveal` with the reason. Each person can reveal 5 an hour, and the answer is never cached. A new password replaces the stored one only once the guest reports the step applied it. Removing the cluster removes its passwords.

## Safety

- Administrators only; permissions and rights never raise anyone to these routes, and plugins can never be granted them.
- Saving steps, profiles and settings, creating guests, building templates and applying a profile need a recent sign-in.
- Creating, building and applying pass the Change Calendar as `proxmox.provisioning.<action>` and are recorded in Activity under the same name, never with secret values.
- One operation at a time per guest.

## API

Everything on the tab is in the API (`/api/proxmox-provisioning/…`, `POST /api/proxmox/<cluster>/provision`, `…/templates`, `…/guests/<vmid>/onboarding`, `…/adopt`), so scripts can provision too; `POST /api/proxmox/<cluster>/provision/plan` answers the plan and never creates anything. See the [API reference](API.md).

- **Flows**: the [Create Proxmox Guest](flow-nodes/create-proxmox-guest.md) node plans the guest, asks an administrator other than whoever started the run to approve its whole plan with a recent sign-in, then creates it as the person the run acts as. That Approval stands in for the recent sign-in; Core re-plans and refuses any difference from what was approved, and the Change Calendar is asked before and when it runs. A Flow creates guests internal only: publishing one through a proxy is done from its page.
- **MCP**: AI clients get read tools only, `wmi_proxmox_plan_guest` (the plan, creating nothing) and `wmi_proxmox_list_provisions` (recent creations), in the **Proxmox** domain. No AI tool creates a guest ([MCP](MCP.md)).

## Verification

`TestProxmoxWindowsGuest` in `internal/server` makes a Windows guest on a simulated Proxmox VE and runs its setup script in PowerShell 7 with stand-ins for Windows; it has not run on a real Windows guest.

`TestProxmoxProvisioning` in `internal/server` builds a profile, dry-runs it (also with overrides that try to unmask a secret or replace built-in names), exports and imports it (with a reviewed replace), gives a pool address, refuses a gateway outside the network, plans and creates a virtual machine against a simulated Proxmox VE, fetches a bootstrap script once, records its reports through the header, refuses reports after the last, and checks that adoption checks bind nothing and wait for other operations. `internal/modules/proxmox` also tests secret masking across overrides, the cloud-init merge, refusing secrets in cloud-init, and that snippet content never reaches the shell. `internal/modules/proxmox` tests rendering, variables, secrets masking, the bootstrap script and the address registry; `web/src/modules/proxmox/provisioning/model.test.ts` covers the forms' checks. All tests use a simulated Proxmox VE; nothing here is verified against a live cluster.
