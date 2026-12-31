// Command packs: ready-made commands that run the built-in ones, and the
// file a set of commands is saved to and read from.
import { groupName, type ChatConnection } from "./model";
import {
  commandName,
  inputTypes,
  kindNames,
  newCommand,
  newInput,
  type BuiltInCommand,
  type CommandInput,
  type CommandKind,
  type OwnCommand,
} from "./panel";

const input = (
  name: string,
  type: CommandInput["type"],
  help: string,
  more: Partial<CommandInput> = {},
): CommandInput => ({
  ...newInput(1),
  name,
  type,
  help,
  required: true,
  ...more,
});

const container = input("container", "container", "As server/container");
const optional = { required: false };

/** starts are what a Built-In Command begins with once it is chosen: the
 * line it runs and the inputs the line names. */
export const starts: Record<string, [string, CommandInput[]]> = {
  status: [
    "status {name}",
    [input("name", "text", "A server or monitor", optional)],
  ],
  chart: [
    "chart {server} {metric} {time}",
    [
      input("server", "server", "Which server"),
      input("metric", "choice", "What to show", {
        choices: ["cpu", "memory", "disk", "load"],
        default: "cpu",
      }),
      input("time", "text", "How far back", { required: false, default: "6h" }),
    ],
  ],
  ack: ["ack {alert}", [input("alert", "number", "The alert's number")]],
  silence: [
    "silence {alert} {time}",
    [
      input("alert", "number", "The alert's number"),
      input("time", "text", "For how long", { required: false, default: "1h" }),
    ],
  ],
  resolve: [
    "resolve {alert}",
    [input("alert", "number", "The alert's number")],
  ],
  incident: [
    "incident {number}",
    [input("number", "number", "The incident's number", optional)],
  ],
  page: [
    "page {who} {message}",
    [
      input("who", "text", "An escalation policy or on-call schedule"),
      input("message", "text", "What is wrong"),
    ],
  ],
  restart: ["restart {container}", [container]],
  start: ["start {container}", [container]],
  stop: ["stop {container}", [container]],
  logs: ["logs {container}", [container]],
  deploy: ["deploy {stack}", [input("stack", "stack", "Which Stack")]],
  backup: ["backup {policy}", [input("policy", "text", "The backup policy")]],
  run: ["run {name}", [input("name", "text", "The Action or Procedure")]],
  approve: ["approve {approval}", [input("approval", "text", "Its ID")]],
  deny: [
    "deny {approval} {reason}",
    [
      input("approval", "text", "Its ID"),
      input("reason", "text", "Why", optional),
    ],
  ],
  issue: [
    "issue {project} {summary}",
    [
      input("project", "text", "The project's key"),
      input("summary", "text", "What it is about"),
    ],
  ],
  ask: ["ask {question}", [input("question", "text", "What to find out")]],
  killswitch: ["killswitch", []],
};

/** startOf is a Built-In Command's line and inputs. */
export const startOf = (name: string): Pick<OwnCommand, "reply" | "inputs"> => {
  const [reply, inputs] = starts[name] ?? [name, []];
  return { reply, inputs: inputs.map((i) => ({ ...i })) };
};

export type PackCommand = Pick<
  OwnCommand,
  "name" | "help" | "kind" | "target" | "reply" | "inputs"
> &
  Partial<Pick<OwnCommand, "confirm" | "wait" | "answer" | "off">>;

export type Pack = { name: string; help: string; commands: PackCommand[] };

const short = (
  name: string,
  help: string,
  reply: string,
  ...inputs: CommandInput[]
): PackCommand => ({
  name,
  help,
  kind: "shortcut",
  target: "",
  reply,
  inputs,
});

export const packs: Pack[] = [
  {
    name: "On-Call",
    help: "Who is on call, paging and incidents",
    commands: [
      short("who-is-on-call", "Who to reach now", "oncall"),
      short(
        "sos",
        "Page whoever is on call",
        "page {who} {message}",
        ...starts.page[1],
      ),
      short("problems", "Every open alert", "alerts"),
      short("incidents", "Every open incident", "incident"),
      short(
        "take",
        "Take an incident",
        "incident {number} acknowledge",
        input("number", "number", "The incident's number"),
      ),
      short(
        "fixed",
        "Resolve an incident",
        "incident {number} resolve {note}",
        input("number", "number", "The incident's number"),
        input("note", "text", "What fixed it", optional),
      ),
    ],
  },
  {
    name: "Web Hosting",
    help: "Check sites, deploy, read logs and back up",
    commands: [
      short(
        "site",
        "Is a site up?",
        "status {name}",
        input("name", "text", "The site's monitor, or a server"),
      ),
      short(
        "deploy",
        "Deploy a Stack again",
        "deploy {stack}",
        ...starts.deploy[1],
      ),
      short("bounce", "Restart a container", "restart {container}", container),
      short(
        "tail",
        "The end of a container's log",
        "logs {container}",
        container,
      ),
      short(
        "backup-now",
        "Run a backup policy now",
        "backup {policy}",
        ...starts.backup[1],
      ),
      short("outdated", "Images with an update", "updates"),
    ],
  },
  {
    name: "Game Servers",
    help: "Start, stop and check game servers in containers",
    commands: [
      short("game-start", "Start a game server", "start {game}", {
        ...container,
        name: "game",
      }),
      short("game-stop", "Stop a game server", "stop {game}", {
        ...container,
        name: "game",
      }),
      short("game-restart", "Restart a game server", "restart {game}", {
        ...container,
        name: "game",
      }),
      short("game-log", "The end of a game server's log", "logs {game}", {
        ...container,
        name: "game",
      }),
      short(
        "game-load",
        "How busy the machine is",
        "chart {server} cpu 6h",
        input("server", "server", "Which server"),
      ),
    ],
  },
];

/** taken are the pack's commands whose names cannot be added again. */
export const taken = (
  pack: Pack,
  own: OwnCommand[],
  builtIn: BuiltInCommand[],
) =>
  pack.commands
    .filter(
      (c) =>
        own.some(
          (o) => o.name.replaceAll("-", "_") === c.name.replaceAll("-", "_"),
        ) || builtIn.some((b) => b.name === c.name && !b.shared),
    )
    .map((c) => c.name);

/** fromPack makes a pack's commands the administrators' own. */
export const fromPack = (
  list: PackCommand[],
  channels: string[],
  id: () => string,
): OwnCommand[] =>
  list.map((c) => ({
    ...newCommand(id()),
    ...c,
    inputs: c.inputs.map((i) => ({ ...i })),
    channels,
  }));

/** groupsOf are the command groups a shortcut needs its channel to allow. */
export function groupsOf(c: PackCommand, builtIn: BuiltInCommand[]): string[] {
  if (c.kind !== "shortcut") return [];
  const words = c.reply.trim().split(/\s+/);
  const group = builtIn.find((b) => b.name === words[0])?.group;
  if (!group) return [];
  return words[0] === "incident" && words.length > 2
    ? [group, "incidents"]
    : [group];
}

/** missing says what the chosen channels do not allow yet, one line for each
 * channel. */
export const missing = (
  list: PackCommand[],
  channels: string[],
  connections: ChatConnection[],
  builtIn: BuiltInCommand[],
): string[] => {
  const need = [...new Set(list.flatMap((c) => groupsOf(c, builtIn)))];
  return connections
    .flatMap((c) => c.channels)
    .filter((x) => channels.includes(x.id))
    .map((x) => ({ x, not: need.filter((g) => !x.commands.includes(g)) }))
    .filter(({ not }) => not.length > 0)
    .map(({ x, not }) => `${x.name}: ${not.map(groupName).join(", ")}`);
};

const format = "wemanageit-chat-commands";

/** toFile writes commands without what belongs to this place: their IDs,
 * channels and groups. */
export const toFile = (list: OwnCommand[]): string =>
  JSON.stringify(
    {
      format,
      version: 1,
      commands: list.map(
        ({
          name,
          help,
          kind,
          target,
          reply,
          inputs,
          confirm,
          wait,
          answer,
        }) => ({
          name,
          help,
          kind,
          target,
          reply,
          inputs,
          confirm,
          wait,
          answer,
        }),
      ),
    },
    null,
    2,
  );

const record = (v: unknown): Record<string, unknown> =>
  v && typeof v === "object" && !Array.isArray(v)
    ? (v as Record<string, unknown>)
    : {};
const text = (v: unknown, most: number) =>
  typeof v === "string" ? v.slice(0, most) : "";

/** fromFile reads a set of commands. Only what is known is taken, and a
 * command that runs an Action, Procedure or Flow is off until someone looks
 * at what it runs here. Core checks all of it again when it is saved. */
export function fromFile(raw: string): Pack {
  let all: Record<string, unknown>;
  try {
    all = record(JSON.parse(raw));
  } catch {
    all = {};
  }
  if (all.format !== format || !Array.isArray(all.commands))
    throw new Error("This is not a file of chat commands.");
  if (all.version !== 1)
    throw new Error("This file is from a newer version of WeManageIt.");
  const commands = all.commands.slice(0, 80).map((v): PackCommand => {
    const c = record(v);
    const kind = Object.keys(kindNames).find((k) => k === c.kind) as
      CommandKind | undefined;
    const name = commandName(text(c.name, 100));
    if (!kind || !name)
      throw new Error("A command in this file cannot be read.");
    const runs = kind === "action" || kind === "procedure" || kind === "flow";
    const list = Array.isArray(c.inputs) ? c.inputs.slice(0, 10) : [];
    return {
      name,
      help: text(c.help, 100),
      kind,
      target: runs ? text(c.target, 36) : "",
      reply: runs ? "" : text(c.reply, 1500),
      inputs: list.map((x, n) => {
        const i = record(x);
        return {
          name: commandName(text(i.name, 32)) || "input" + (n + 1),
          help: text(i.help, 100),
          type: inputTypes.find(([t]) => t === i.type)?.[0] ?? "text",
          choices: Array.isArray(i.choices)
            ? i.choices.slice(0, 25).map((y) => text(y, 100))
            : [],
          default: text(i.default, 500),
          required: i.required === true,
          field: text(i.field, 100),
          sendId: i.sendId === true,
        };
      }),
      confirm:
        kind === "shortcut" || kind === "reply"
          ? ""
          : ((["app", "chat", "second"] as const).find(
              (x) => x === c.confirm,
            ) ?? ""),
      wait:
        typeof c.wait === "number" && Number.isInteger(c.wait) && c.wait > 0
          ? Math.min(c.wait, 3600)
          : 0,
      answer:
        (["person", "channel"] as const).find((x) => x === c.answer) ?? "",
      off: runs,
    };
  });
  if (commands.length === 0) throw new Error("This file has no commands.");
  return { name: "From a File", help: "", commands };
}
