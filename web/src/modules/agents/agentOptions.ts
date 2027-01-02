// The agent's opt-in options, as the Change Agent Options dialog and the
// New Server dialog show them. They are switched on from the server, never
// by WeManageIt, so a compromised account cannot give itself more access
// (docs/AGENT-SETUP.md). Core writes the command that changes them
// (POST /api/agents/{id}/options-command); ids are the agent's flag names,
// as it reports them.

export type Risk =
  "Runs Commands" | "Root Access" | "Reads Every File" | "Reaches Your Network";

export type AgentOption = {
  id: string;
  name: string;
  about: string;
  // risk is always shown; riskOff only while the option is not ticked
  // (Restrict Docker, whose absence gives WeManageIt root through Docker).
  risk?: Risk;
  riskOff?: Risk;
  // plural names take "are" ("Backups are not enabled").
  plural?: boolean;
  // systemdOnly options need the system service, not a container.
  systemdOnly?: boolean;
  // windowsOnly options are the Windows service's alone.
  windowsOnly?: boolean;
  // windows is what it does on Windows when that differs, or false when a
  // Windows agent does not have it.
  windows?: string | false;
  // windowsName is its name on Windows, when that differs too.
  windowsName?: string;
  // implies are options ticking this one also needs.
  implies?: string[];
  // install is the field of POST /api/agents/install that sets it on a
  // new Server; options without one are not offered there.
  install?: string;
  // suggested options are marked Suggested in the New Server dialog.
  suggested?: boolean;
};

export const agentOptions: AgentOption[] = [
  {
    id: "host-root",
    name: "Host Management",
    about:
      "Browse the Server's files, disks and installed packages, read-only.",
    risk: "Reads Every File",
    install: "hostManagement",
    windows:
      "Read the computer's hardware, disks, programs, services, tasks and Event Logs, and its security state.",
  },
  {
    id: "backups",
    name: "Backups",
    about:
      "Back up folders and Docker volumes with restic, to repositories set in WeManageIt.",
    plural: true,
    install: "backups",
    suggested: true,
    windows:
      "Back up folders with restic, files that are open included, to repositories set in WeManageIt.",
  },
  {
    id: "backup-commands",
    name: "Backup Commands",
    about:
      "Run backup hooks, database dumps and recovery checks as the agent's user. Includes Backups.",
    risk: "Runs Commands",
    plural: true,
    implies: ["backups"],
    install: "backupCommands",
    windows:
      "Run backup hooks and database dumps in PowerShell as SYSTEM. Includes Backups.",
  },
  {
    id: "machine-backups",
    name: "Machine Images",
    about:
      "Image every file system or whole disk, with the disk layout for bare-metal restores. Includes Backups.",
    risk: "Reads Every File",
    plural: true,
    systemdOnly: true,
    implies: ["backups"],
    install: "machineBackups",
    windows: false,
  },
  {
    id: "builds",
    name: "Image Builds",
    about:
      "Build Docker images here, including their pre-build commands. Refused while Docker is restricted.",
    risk: "Runs Commands",
    plural: true,
    install: "builds",
    windows: false,
  },
  {
    id: "projects",
    name: "Git Stack Files",
    about:
      "Deploy Git Stacks and Compose projects with their repository's files, so relative paths work.",
    plural: true,
    systemdOnly: true,
    install: "projects",
    windows: false,
  },
  {
    id: "terminal",
    name: "Host Terminal",
    about: "Administrators open root shells on this Server from Terminals.",
    risk: "Root Access",
    systemdOnly: true,
    install: "terminal",
    windows: "Administrators open PowerShell on this computer from Terminals.",
  },
  {
    id: "os-updates",
    name: "OS Updates",
    about:
      "Upgrade packages and restart services or the Server from reviewed plans. Includes Host Management.",
    risk: "Root Access",
    plural: true,
    systemdOnly: true,
    implies: ["host-root"],
    install: "osUpdates",
    windows:
      "Install Windows updates and restart the computer, from reviewed plans. Includes Host Management.",
  },
  {
    id: "host-scripts",
    name: "Host Scripts",
    about:
      "Administrators run scripts on this Server, outside the agent's sandbox, as root or the users set on the Server.",
    risk: "Root Access",
    plural: true,
    systemdOnly: true,
    install: "hostScripts",
    windows:
      "Administrators run PowerShell scripts here, as SYSTEM or the accounts set on the computer.",
  },
  {
    id: "compliance-tools",
    name: "Compliance Tools",
    about:
      "Run Lynis, OpenSCAP and kube-bench as root when they are installed. Includes Host Management.",
    risk: "Root Access",
    plural: true,
    systemdOnly: true,
    implies: ["host-root"],
    install: "complianceTools",
    windows: false,
  },
  {
    id: "uptime",
    name: "Uptime Checks",
    about:
      "Check Status monitors from this Server too, so outages are confirmed from more than one place.",
    plural: true,
    install: "uptime",
  },
  {
    id: "network-probes",
    name: "Network Probes",
    about:
      "Measure latency, loss and jitter to the other Servers and targets of Network Quality groups.",
    plural: true,
    install: "networkProbes",
  },
  {
    id: "tunnel",
    name: "SSH Logins",
    about:
      "sshd trusts WeManageIt's short-lived SSH certificates, reached through the agent.",
    plural: true,
    systemdOnly: true,
    install: "sshCertificates",
    windowsName: "Remote Desktop",
    windows:
      "Remote Access opens this computer's own desktop, through its port 3389 and nothing else.",
  },
  {
    id: "file-connector",
    name: "LAN File Sharing",
    about:
      "Present File Sharing shares to this Server's own network over NFS, read-only.",
    systemdOnly: true,
    install: "fileConnector",
    windows: false,
  },
  {
    id: "plugin-relay",
    name: "Plugin Relay",
    about:
      "Let installed plugins reach the hosts they declare through this Server.",
    install: "pluginRelay",
  },
  {
    id: "jump",
    name: "Jump Connections",
    about:
      "Remote Access connections reach hosts on this Server's network through the agent, on the jump ports and networks below (private addresses only unless the networks name others). Never this Server itself or cloud metadata addresses.",
    risk: "Reaches Your Network",
    plural: true,
  },
  {
    id: "system-roots",
    name: "Trust System Authorities",
    about:
      "Also trust the system's certificate authorities for WeManageIt's HTTPS, as while it moves to a public certificate.",
    plural: true,
  },
  {
    id: "firewall-manage",
    name: "Firewall Rules",
    about:
      "Write WeManageIt's own Windows Firewall rules, which are undone when a change is not confirmed in time.",
    plural: true,
    windowsOnly: true,
    implies: ["host-root"],
    install: "firewallRules",
  },
  {
    id: "docker-restricted",
    name: "Restrict Docker",
    about:
      "Refuse privileged containers, host paths, host namespaces, devices, Docker plugins and image builds from WeManageIt.",
    riskOff: "Root Access",
    install: "dockerRestricted",
    suggested: true,
    windows: false,
  },
];

const byId = new Map(agentOptions.map((o) => [o.id, o]));
export const optionById = (id: string) => byId.get(id);

// withImplied adds the options the given ones need (Machine Images needs
// Backups, OS Updates needs Host Management).
export function withImplied(ids: Iterable<string>): Set<string> {
  const out = new Set<string>();
  const add = (id: string) => {
    if (out.has(id)) return;
    out.add(id);
    optionById(id)?.implies?.forEach(add);
  };
  for (const id of ids) add(id);
  return out;
}

// impliedBy is the ticked options that need id, so it cannot be unticked
// while they are ticked.
export function impliedBy(id: string, ticked: Set<string>): AgentOption[] {
  return agentOptions.filter(
    (o) => ticked.has(o.id) && o.implies?.includes(id),
  );
}

/** Preset is a starting set of options for a new Server. */
export type Preset = {
  id: string;
  name: string;
  about: string;
  options: string[];
};

// presets are what the New Server dialog offers before Advanced. Each keeps
// Docker restricted.
export const presets: Preset[] = [
  {
    id: "containers",
    name: "Containers Only",
    about: "Containers, images, volumes and networks.",
    options: ["docker-restricted"],
  },
  {
    id: "backups",
    name: "Containers and Backups",
    about: "Also backs up folders and volumes, and runs Status checks.",
    options: ["docker-restricted", "backups", "uptime"],
  },
  {
    id: "server",
    name: "Server Management",
    about:
      "Also reads the Server's files and packages, and installs OS updates as root.",
    options: [
      "docker-restricted",
      "backups",
      "uptime",
      "host-root",
      "os-updates",
      "projects",
    ],
  },
];

// windowsPresets are those of a Windows computer, which has no Docker to
// manage.
export const windowsPresets: Preset[] = [
  {
    id: "details",
    name: "System Details Only",
    about: "Reads the computer. Nothing on it can be changed from here.",
    options: ["host-root"],
  },
  {
    id: "windows",
    name: "Windows Management",
    about:
      "Also installs Windows updates, backs up folders and runs Status checks.",
    options: ["host-root", "os-updates", "backups", "uptime"],
  },
];

/** presetOf is the preset these options are, or undefined (Custom). */
export const presetOf = (ticked: Set<string>, list: Preset[] = presets) =>
  list.find(
    (p) =>
      p.options.length === ticked.size && p.options.every((o) => ticked.has(o)),
  );

// available reports whether an option can be set for an install method:
// in a container only the options compose.yaml can carry, on Windows those
// its agent has.
export const available = (o: AgentOption, method: string) =>
  method === "windows"
    ? o.windows !== false
    : !o.windowsOnly &&
      !(o.systemdOnly && (method === "docker" || method === "kubernetes"));

/** optionName is an option's name on a server set up this way. */
export const optionName = (o: AgentOption, method: string) =>
  (method === "windows" && o.windowsName) || o.name;

/** aboutOption is what an option does on a server set up this way. */
export const aboutOption = (o: AgentOption, method: string) =>
  (method === "windows" && o.windows) || o.about;

export type Tag = { label: string; tone: "good" | "warn" | "bad" | "neutral" };

// tags are what a row of the list shows: its state against what the agent
// reports (current; null when the agent does not report), and its risk.
export function optionTags(
  o: AgentOption,
  ticked: boolean,
  current: Set<string> | null,
  opts: { method?: string; onboarding?: boolean } = {},
): Tag[] {
  const tags: Tag[] = [];
  if (opts.method && !available(o, opts.method))
    return [
      {
        label:
          opts.method === "windows"
            ? "Not on Windows"
            : "Needs the System Service",
        tone: "neutral",
      },
    ];
  if (opts.onboarding) {
    if (o.suggested) tags.push({ label: "Suggested", tone: "good" });
  } else if (!current) {
    tags.push({ label: "Unknown", tone: "neutral" });
  } else if (current.has(o.id)) {
    tags.push(
      ticked
        ? { label: "On Now", tone: "good" }
        : { label: "Will Turn Off", tone: "warn" },
    );
  } else if (ticked) {
    tags.push({ label: "Will Turn On", tone: "warn" });
  }
  // Risky options are tagged whether ticked or not; Restrict Docker only
  // while unticked.
  const risk = o.risk ?? (ticked ? undefined : o.riskOff);
  if (risk) tags.push({ label: risk, tone: "bad" });
  return tags;
}

// Block is a refusal because an option is off on the server.
export type Block = { options: string[]; title: string };

// The phrases that introduce the flags a refusal names, as agents and Core
// write them: "Restart the agent with -backups", "restart it with
// -uptime", "Upgrade the agent and start it with -builds", "not started
// with -file-connector", "need the WeManageIt agent with -host-root and
// -os-updates", "Only agents with -uptime", "runs on an agent with
// -uptime".
const blockPattern =
  /\b(?:restart(?:s)? (?:the agent|it)|start it|started|(?:the WeManageIt |an |the )?agents?) with ((?:-[a-z][a-z-]*)(?:(?:,| and| or|,? and) -[a-z][a-z-]*)*)/i;

// parseBlock reads which agent options a refusal asks for, or null when it
// is not one. Options another named one includes are left out of the
// title ("-host-root and -os-updates" is OS Updates).
export function parseBlock(text: string | null | undefined): Block | null {
  if (!text) return null;
  const m = blockPattern.exec(text);
  if (!m) return null;
  const ids = [...m[1].matchAll(/-([a-z][a-z-]*)/g)]
    .map((f) => f[1])
    .filter((id) => byId.has(id));
  if (!ids.length) return null;
  const main = ids.filter(
    (id) => !ids.some((other) => byId.get(other)?.implies?.includes(id)),
  );
  const named = main.map((id) => byId.get(id)!);
  const title =
    named.map((o) => o.name).join(" and ") +
    (named.length > 1 || named[0].plural ? " are" : " is");
  return { options: [...new Set(ids)], title };
}

// blockText is the plain explanation of a block on a server.
export const blockText = (b: Block, server?: string) =>
  `${b.title} not enabled on ${server || "this Server"}. This is switched on from the server, not from WeManageIt.`;
