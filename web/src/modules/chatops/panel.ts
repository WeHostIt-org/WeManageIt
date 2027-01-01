// The control panel's document (docs/CHATOPS.md, internal/modules/chatops
// config.go): own commands, rules of the built-in ones, message designs and
// defaults. Everything is edited as a draft and changes chat when published.
import type { ChatConnection } from "./model";

export type Rules = {
  off: boolean;
  channels: string[];
  group: string;
  /** roles are Discord roles, by ID; on Discord a person needs one. */
  roles: string[];
  confirm: "" | "app" | "chat" | "second";
  wait: number;
  answer: "" | "person" | "channel";
};

export type InputType =
  | "text"
  | "number"
  | "boolean"
  | "choice"
  | "server"
  | "website"
  | "container"
  | "stack";

export type CommandInput = {
  name: string;
  help: string;
  type: InputType;
  choices: string[];
  default: string;
  required: boolean;
  field: string;
  sendId: boolean;
};

export type CommandKind =
  "action" | "procedure" | "flow" | "reply" | "shortcut";

export type OwnCommand = Rules & {
  id: string;
  name: string;
  help: string;
  kind: CommandKind;
  target: string;
  /** reply is a saved reply's text, or the line a shortcut runs, such as
   * "restart {container}". */
  reply: string;
  inputs: CommandInput[];
};

export type ButtonKind =
  "ack" | "silence" | "resolve" | "command" | "linked" | "runbook";

export type DesignButton = { kind: ButtonKind; label: string; target: string };

export type Design = {
  title: string;
  text: string;
  color: string;
  show: string[];
  compact: boolean;
  buttons: DesignButton[];
};

export type MessageKind = "alert" | "resolved" | "answer" | "confirm" | "error";

export type PanelConfig = {
  commands: OwnCommand[];
  builtIn: Record<string, Rules>;
  messages: Partial<Record<MessageKind, Design>>;
  defaults: { answer: "person" | "channel"; timeZone: string };
  /** public is the status command anyone in the chat may use. */
  public: { on: boolean; page: string; channels: string[] };
};

export type ConfigChange = {
  kind: string;
  id: string;
  name: string;
  what: string;
};

export type BuiltInCommand = {
  name: string;
  group: string;
  usage: string;
  help: string;
  waits: boolean;
  /** shared says that a command of your own may have its name. */
  shared: boolean;
};

export type Told = {
  connection: string;
  provider: string;
  ok: boolean;
  message: string;
};

export type PanelView = {
  version: number;
  draft: PanelConfig;
  published: PanelConfig;
  changes: ConfigChange[];
  draftBy: string;
  draftAt: string | null;
  number: number;
  publishedBy: string;
  publishedAt: string | null;
  builtIn: BuiltInCommand[];
  told?: Told[];
};

export type ConfigVersion = {
  number: number;
  publishedBy: string;
  publishedAt: string;
  changes: ConfigChange[];
};

export const kindNames: Record<CommandKind, [string, string]> = {
  action: ["Action", "Runs one script"],
  procedure: ["Procedure", "Runs steps in order"],
  flow: ["Flow", "For branches and conditions"],
  reply: ["Saved Reply", "Posts text you write"],
  shortcut: ["Built-In Command", "Runs one with your name and inputs"],
};

export const inputTypes: [InputType, string][] = [
  ["text", "Text"],
  ["number", "Number"],
  ["boolean", "Yes or No"],
  ["choice", "Fixed List"],
  ["server", "Live List: Servers"],
  ["website", "Live List: Websites"],
  ["container", "Live List: Containers"],
  ["stack", "Live List: Stacks"],
];

export const live = (t: InputType) =>
  ["server", "website", "container", "stack"].includes(t);

export const messageNames: Record<MessageKind, string> = {
  alert: "Alert Opened",
  resolved: "Alert Resolved",
  answer: "Command Answer",
  confirm: "Confirmation",
  error: "Error",
};

/** colorNames are the accents, with the color each chat app shows. */
export const colorNames: [string, string, string][] = [
  ["red", "Red", "#da373c"],
  ["amber", "Amber", "#f0b232"],
  ["green", "Green", "#23a55a"],
  ["cyan", "Cyan", "#00cbea"],
  ["gray", "Gray", "#80848e"],
];

export const buttonNames: Record<ButtonKind, string> = {
  ack: "Acknowledge",
  silence: "Silence 1 Hour",
  resolve: "Resolve",
  command: "Your Command",
  linked: "Linked Runbook",
  runbook: "Start Runbook",
};

/** buttonLabel is what a button says until it is given words of its own. */
export const buttonLabel = (k: ButtonKind) =>
  k === "linked" ? buttonNames.runbook : buttonNames[k];

export const plainRules = (): Rules => ({
  off: false,
  channels: [],
  group: "",
  roles: [],
  confirm: "",
  wait: 0,
  answer: "",
});

export const newInput = (n: number): CommandInput => ({
  name: "input" + n,
  help: "",
  type: "text",
  choices: [],
  default: "",
  required: false,
  field: "",
  sendId: false,
});

export const newCommand = (
  id: string,
  make?: { kind: CommandKind; target: string; name: string },
): OwnCommand => ({
  ...plainRules(),
  id,
  name: make ? commandName(make.name) : "",
  help: make ? make.name.slice(0, 100) : "",
  kind: make?.kind ?? "action",
  target: make?.target ?? "",
  reply: "",
  inputs: [],
});

/** commandName makes typed text a name chat apps take. */
export const commandName = (s: string) =>
  s
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, "-")
    .replace(/^[^a-z]+/, "")
    .slice(0, 32);

/** startDesign is what a kind of message starts from: the standard one,
 * written as a design. */
export const startDesign = (kind: MessageKind): Design => {
  const d: Design = {
    title: "{{.title}}",
    text: "{{.body}}",
    color: "",
    show: [],
    compact: false,
    buttons: [],
  };
  switch (kind) {
    case "alert":
      return {
        ...d,
        color: "red",
        show: ["server", "level", "opened"],
        buttons: (["ack", "silence", "resolve", "linked"] as const).map(
          (k) => ({ kind: k, label: buttonLabel(k), target: "" }),
        ),
      };
    case "resolved":
      return {
        ...d,
        title: "Resolved: {{.title}}",
        color: "green",
        show: ["server", "opened"],
      };
    case "answer":
      return { ...d, color: "cyan" };
    case "confirm":
      return { ...d, color: "amber" };
  }
  return { ...d, color: "gray" };
};

/** fields are what a kind's title and text can name. */
export const fields = (kind: MessageKind): [string, string][] =>
  kind === "alert" || kind === "resolved"
    ? [
        [".title", "Title"],
        [".body", "Text"],
        [".severity", "Level"],
        [".subject.name", "Server"],
        [".receivedAt", "Time"],
      ]
    : [
        [".title", "Title"],
        [".body", "Text"],
        [".user", "Person"],
        [".command", "Command"],
      ];

/** sample is what the preview puts in the fields. */
export const sample = (kind: MessageKind): Record<string, string> => {
  switch (kind) {
    case "alert":
    case "resolved":
      return {
        ".title": "Disk space is low",
        ".body": "/var is 91% full.",
        ".severity": "critical",
        ".subject.name": "example-server",
        ".receivedAt": "Jan 5, 2:14 PM",
      };
    case "confirm":
      return {
        ".title": "Confirm First",
        ".body": "Restart the container web on example-server.",
        ".user": "alex",
        ".command": "restart",
      };
    case "error":
      return {
        ".title": "Not Done",
        ".body": "You do not have permission for this operation",
        ".user": "alex",
        ".command": "restart",
      };
  }
  return {
    ".title": "Status",
    ".body": "Servers: 4 available, 0 offline",
    ".user": "alex",
    ".command": "status",
  };
};

/** fill writes the plain fields of a template. Core writes the rest; the
 * preview leaves functions as they are typed. */
export const fill = (template: string, values: Record<string, string>) =>
  template.replace(
    /\{\{\s*(\.[\w.]+)\s*\}\}/g,
    (all, name: string) => values[name] ?? all,
  );

export type NamedChannel = {
  id: string;
  name: string;
  bot: string;
  provider: string;
};

/** channelsOf lists every channel of every connection, with its bot. */
export const channelsOf = (connections: ChatConnection[]): NamedChannel[] =>
  connections.flatMap((c) =>
    c.channels.map((x) => ({
      id: x.id,
      name: x.name,
      bot: c.name,
      provider: c.provider,
    })),
  );

/** channelWords say where a command works. */
export function channelWords(
  ids: string[],
  all: NamedChannel[],
  own: boolean,
): string {
  if (!own && ids.length === 0) return "Every channel that allows it";
  const names = all.filter((c) => ids.includes(c.id)).map((c) => c.name);
  if (names.length === 0) return "No channel";
  if (names.length === all.length && all.length > 1) return "All channels";
  return names.length > 3
    ? `${names.slice(0, 3).join(", ")} and ${names.length - 3} more`
    : names.join(", ");
}

/** answerWords say who sees a command's answer. */
export const answerWords = (r: Rules, d: PanelConfig["defaults"]) =>
  (r.answer || d.answer) === "channel" ? "The channel" : "Only the person";

/** withCommand puts a command into a draft, in place of the one with its ID. */
export const withCommand = (d: PanelConfig, c: OwnCommand): PanelConfig => ({
  ...d,
  commands: d.commands.some((x) => x.id === c.id)
    ? d.commands.map((x) => (x.id === c.id ? c : x))
    : [...d.commands, c],
});

/** withoutCommand takes a command out, with the alert buttons that ran it. */
export const withoutCommand = (d: PanelConfig, id: string): PanelConfig => ({
  ...d,
  commands: d.commands.filter((x) => x.id !== id),
  messages: Object.fromEntries(
    Object.entries(d.messages).map(([k, m]) => [
      k,
      { ...m, buttons: m.buttons.filter((b) => b.target !== id) },
    ]),
  ),
});

/** lineProblem is what is wrong with the line a shortcut runs, or "". */
export function lineProblem(c: OwnCommand, builtIn: BuiltInCommand[]): string {
  const word = c.reply.trim().split(/\s+/)[0];
  if (!word) return "Choose the built-in command it runs.";
  if (!builtIn.some((b) => b.name === word))
    return `${word} is not a built-in command.`;
  const named = [...c.reply.matchAll(/\{([a-z][a-z0-9_-]*)\}/g)].map(
    (m) => m[1],
  );
  const unknown = named.find((n) => !c.inputs.some((i) => i.name === n));
  if (unknown) return `Add an input named ${unknown}, or take it out.`;
  const unused = c.inputs.find((i) => !named.includes(i.name));
  return unused ? `Write {${unused.name}} where its value goes.` : "";
}

/** lineWith puts example values into the line a shortcut runs. */
export const lineWith = (
  c: Pick<OwnCommand, "reply">,
  values: Record<string, string>,
) => c.reply.replace(/\{([a-z][a-z0-9_-]*)\}/g, (all, n) => values[n] ?? all);

/** problems are what stops a command from being saved, by the field. */
export function problems(
  c: OwnCommand,
  others: OwnCommand[],
  builtIn: BuiltInCommand[],
): Record<string, string> {
  const out: Record<string, string> = {};
  const same = (a: string, b: string) =>
    a.replaceAll("-", "_") === b.replaceAll("-", "_");
  if (!/^[a-z][a-z0-9_-]{0,31}$/.test(c.name))
    out.name = "Use small letters, numbers and dashes, starting with a letter.";
  else if (
    builtIn.some((b) => b.name === c.name && !b.shared) ||
    ["wmi", "help", "link", "unlink", "whoami", "confirm", "cancel"].includes(
      c.name,
    )
  )
    out.name = `/${c.name} is built in. Choose another name.`;
  else if (others.some((o) => o.id !== c.id && same(o.name, c.name)))
    out.name = `There is a /${c.name} already.`;
  if (!c.help.trim()) out.help = "Say in a few words what it does.";
  if (c.kind === "reply") {
    if (!c.reply.trim()) out.reply = "Write the reply.";
  } else if (c.kind === "shortcut") {
    const line = lineProblem(c, builtIn);
    if (line) out.reply = line;
  } else if (!c.target && !c.off) out.target = "Choose what it runs.";
  const seen: string[] = [];
  c.inputs.forEach((i, n) => {
    if (!/^[a-z][a-z0-9_-]{0,31}$/.test(i.name) || seen.includes(i.name))
      out["input" + n] =
        "Give each input its own name of small letters, numbers and dashes.";
    else if (i.type === "choice" && i.choices.length === 0)
      out["input" + n] = "Write the choices, separated by commas.";
    seen.push(i.name);
  });
  return out;
}

/** makeIn is what a Make a Chat Command link asks for
 * (#ChatOps?make=action:<id>). */
export function makeIn(
  hash: string,
): { kind: CommandKind; target: string } | null {
  if (!/^#ChatOps\?/.test(hash)) return null;
  const v = new URLSearchParams(hash.split("?")[1]).get("make") ?? "";
  const m = /^(action|procedure|flow):([0-9a-f-]{36})$/.exec(v);
  return m ? { kind: m[1] as CommandKind, target: m[2] } : null;
}

export const makeHash = (kind: CommandKind, id: string) =>
  `#ChatOps?make=${kind}:${id}`;

export const panelTabs = [
  "overview",
  "connections",
  "commands",
  "messages",
  "posts",
  "access",
  "activity",
] as const;
export type PanelTab = (typeof panelTabs)[number];

/** tabIn is the tab an address names; a confirmation link opens Overview. */
export function tabIn(hash: string): PanelTab {
  const t = new URLSearchParams(hash.split("?")[1] ?? "").get("tab");
  return panelTabs.find((x) => x === t) ?? "overview";
}
