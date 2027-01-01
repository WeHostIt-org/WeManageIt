// The Command Builder makes one of the administrators' commands, or sets the
// rules of a built-in one. Saving changes the draft; chat changes when the
// draft is published.
import { useEffect, useMemo, useRef, useState } from "react";
import {
  ArrowLeft,
  FileCode2,
  ListChecks,
  MessageSquare,
  Plus,
  TerminalSquare,
  Trash2,
  Workflow,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { setLeaveGuard } from "../../lib/leave-guard";
import { confirmAction } from "../../components/ConfirmDialog";
import { Choice } from "../../components/Combobox";
import { ErrorBox, Field } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import { ChatPreview, useApp } from "./ChatPreview";
import type { ChatConnection, ChatOverview } from "./model";
import { startOf, starts } from "./packs";
import { useInTenant } from "./tenant";
import {
  commandName,
  fill,
  inputTypes,
  kindNames,
  lineWith,
  live,
  newInput,
  problems,
  sample,
  startDesign,
  type BuiltInCommand,
  type CommandInput,
  type CommandKind,
  type OwnCommand,
  type PanelConfig,
  type Rules,
} from "./panel";

export type Group = { id: string; name: string; everyone?: boolean };

const kindIcons = {
  action: FileCode2,
  procedure: ListChecks,
  flow: Workflow,
  reply: MessageSquare,
  shortcut: TerminalSquare,
};

const waits: [number, string][] = [
  [0, "None"],
  [30, "30 Seconds"],
  [60, "1 Minute"],
  [300, "5 Minutes"],
  [900, "15 Minutes"],
  [3600, "1 Hour"],
];

type Target = {
  id: string;
  name: string;
  access?: string;
  inputSchema?: { properties?: Record<string, { type?: unknown }> };
};

/** useTargets reads what commands of a kind can run. */
function useTargets(kind: CommandKind) {
  const [lists, setLists] = useState<
      Partial<Record<CommandKind, Target[] | "failed">>
    >({}),
    asked = useRef(new Set<string>());
  useEffect(() => {
    if (kind === "reply" || kind === "shortcut" || asked.current.has(kind))
      return;
    asked.current.add(kind);
    api<Target[]>(`/${kind}s${kind === "action" ? "?schemas=1" : ""}`)
      .then((l) => setLists((had) => ({ ...had, [kind]: l })))
      .catch(() => setLists((had) => ({ ...had, [kind]: "failed" })));
  }, [kind]);
  return lists[kind];
}

export function WhoAndWhere({
  rules,
  onChange,
  connections,
  groups,
  own,
}: {
  rules: Rules;
  onChange: (r: Partial<Rules>) => void;
  connections: ChatConnection[];
  groups: Group[];
  own: boolean;
}) {
  const tenant = useInTenant();
  return (
    <Panel title="Who and Where">
      <div className="form-grid">
        <fieldset className="chatops-checks">
          <legend>Channels</legend>
          {connections.every((c) => c.channels.length === 0) && (
            <p className="muted chatops-note">
              No channel is listed yet. Add one under Connections.
            </p>
          )}
          {connections.map((c) =>
            c.channels.map((x) => (
              <label className="check" key={x.id}>
                <input
                  type="checkbox"
                  checked={rules.channels.includes(x.id)}
                  onChange={(e) =>
                    onChange({
                      channels: e.target.checked
                        ? [...rules.channels, x.id]
                        : rules.channels.filter((id) => id !== x.id),
                    })
                  }
                />
                <span>
                  {x.name}
                  {connections.length > 1 && <small>{c.name}</small>}
                </span>
              </label>
            )),
          )}
          {!own && (
            <p className="muted chatops-note">
              With none ticked, every channel that allows it under Access takes
              it.
            </p>
          )}
        </fieldset>
        {!tenant && (
          <Field
            label="WeManageIt Group"
            hint="This can only narrow who uses it. People also need permission for what it runs."
            keepHint
          >
            <select
              value={rules.group}
              onChange={(e) => onChange({ group: e.target.value })}
            >
              <option value="">Everyone Linked</option>
              {groups
                .filter((g) => !g.everyone)
                .map((g) => (
                  <option key={g.id} value={g.id}>
                    {g.name}
                  </option>
                ))}
              {rules.group && !groups.some((g) => g.id === rules.group) && (
                <option value={rules.group}>A removed group</option>
              )}
            </select>
          </Field>
        )}
      </div>
      <Roles
        chosen={rules.roles}
        connections={connections}
        onChange={(roles) => onChange({ roles })}
      />
    </Panel>
  );
}

type Role = { id: string; name: string; server: string };

/** Roles narrow a command to Discord roles, where there is a Discord bot. */
function Roles({
  chosen,
  connections,
  onChange,
}: {
  chosen: string[];
  connections: ChatConnection[];
  onChange: (ids: string[]) => void;
}) {
  const [list, setList] = useState<Role[] | null>(null),
    [problem, setProblem] = useState("");
  const discord = connections.some((c) => c.provider === "discord");
  useEffect(() => {
    if (!discord) return;
    api<{ roles: Role[]; problem: string }>("/chatops/roles")
      .then((x) => {
        setList(x.roles);
        setProblem(x.problem);
      })
      .catch((e) => {
        setList([]);
        setProblem(message(e));
      });
  }, [discord]);
  if (!discord && chosen.length === 0) return null;
  const servers = new Set(list?.map((r) => r.server));
  const all = [
    ...(list ?? []),
    ...chosen
      .filter((id) => !list?.some((r) => r.id === id))
      .map((id) => ({ id, name: "Role " + id, server: "" })),
  ];
  return (
    <fieldset className="chatops-checks chatops-picks">
      <legend>Discord Roles</legend>
      <p className="muted chatops-note">
        On Discord, people need one of the ticked roles. With none ticked, any
        role will do.
      </p>
      {discord && !list && <p className="muted">Reading the roles…</p>}
      {all.map((r) => (
        <label className="check" key={r.id}>
          <input
            type="checkbox"
            checked={chosen.includes(r.id)}
            onChange={(e) =>
              onChange(
                e.target.checked
                  ? [...chosen, r.id]
                  : chosen.filter((id) => id !== r.id),
              )
            }
          />
          <span>
            {r.name}
            {servers.size > 1 && r.server && <small>{r.server}</small>}
          </span>
        </label>
      ))}
      {problem && (
        <p className="notice warning">
          Some roles could not be read. {problem}
        </p>
      )}
    </fieldset>
  );
}

export function SafetyAndAnswer({
  rules,
  onChange,
  confirms,
  standard,
}: {
  rules: Rules;
  onChange: (r: Partial<Rules>) => void;
  /** confirms says that the command asks for a confirmation. */
  confirms: boolean;
  standard: "person" | "channel";
}) {
  const visible = (rules.answer || standard) === "channel";
  return (
    <Panel title="Safety and Answer">
      <div className="form-grid">
        {confirms && (
          <Field label="Confirm">
            <select
              value={rules.confirm}
              onChange={(e) =>
                onChange({ confirm: e.target.value as Rules["confirm"] })
              }
            >
              <option value="">As the Connection Says</option>
              <option value="app">In WeManageIt</option>
              <option value="chat">With a Button in Chat</option>
              <option value="second">A Second Person Presses the Button</option>
            </select>
          </Field>
        )}
        <Field label="Wait Between Uses">
          <select
            value={rules.wait}
            onChange={(e) => onChange({ wait: Number(e.target.value) })}
          >
            {waits.map(([v, l]) => (
              <option key={v} value={v}>
                {l}
              </option>
            ))}
            {!waits.some(([v]) => v === rules.wait) && (
              <option value={rules.wait}>{rules.wait} Seconds</option>
            )}
          </select>
        </Field>
        <Field label="Who Sees the Answer">
          <select
            value={rules.answer}
            onChange={(e) =>
              onChange({ answer: e.target.value as Rules["answer"] })
            }
          >
            <option value="">
              Default (
              {standard === "channel" ? "The Channel" : "Only the Person"})
            </option>
            <option value="person">Only the Person</option>
            <option value="channel">The Channel</option>
          </select>
        </Field>
      </div>
      {confirms && rules.confirm === "second" && (
        <p className="muted chatops-note">
          The bot asks in the channel. Anyone there who may use the command,
          other than who asked, can confirm it. It still runs as who asked. On
          Mattermost it is refused, because nothing proves who presses.
        </p>
      )}
      {confirms && rules.confirm === "chat" && (
        <p className="notice warning" role="note">
          Whoever holds a linked chat account can then run this without signing
          in to WeManageIt.
        </p>
      )}
      {visible && (
        <p className="notice warning" role="note">
          Everyone in the channel reads the answer, also people without an
          account here.
        </p>
      )}
    </Panel>
  );
}

function Inputs({
  command: c,
  target,
  errors,
  onChange,
}: {
  command: OwnCommand;
  target?: Target;
  errors: Record<string, string>;
  onChange: (inputs: CommandInput[]) => void;
}) {
  const tenant = useInTenant();
  const known = Object.keys(target?.inputSchema?.properties ?? {});
  const free = known.filter(
    (k) => !c.inputs.some((i) => (i.field || i.name) === k),
  );
  const change = (n: number, x: Partial<CommandInput>) =>
    onChange(c.inputs.map((i, k) => (k === n ? { ...i, ...x } : i)));
  if (c.kind === "reply" || c.kind === "procedure")
    return (
      <Panel title="Inputs">
        <p className="muted chatops-note">
          {c.kind === "reply"
            ? "A saved reply needs no inputs."
            : "Procedures take no inputs. Use an Action or a Flow for a command that asks for something."}
        </p>
      </Panel>
    );
  return (
    <Panel
      title="Inputs"
      action={
        c.inputs.length < 10 && (
          <button
            type="button"
            onClick={() =>
              onChange([...c.inputs, newInput(c.inputs.length + 1)])
            }
          >
            <Plus size={15} aria-hidden="true" /> Add Input
          </button>
        )
      }
    >
      {free.length > 0 && c.inputs.length < 10 && (
        <p className="chatops-suggest">
          {target?.name} also takes{" "}
          {free.slice(0, 6).map((k) => (
            <button
              key={k}
              type="button"
              aria-label={"Add the input " + k}
              onClick={() => {
                const t = target?.inputSchema?.properties?.[k]?.type;
                onChange([
                  ...c.inputs,
                  {
                    ...newInput(1),
                    name: commandName(k) || "input" + (c.inputs.length + 1),
                    field: commandName(k) === k ? "" : k,
                    type:
                      t === "number" || t === "integer"
                        ? "number"
                        : t === "boolean"
                          ? "boolean"
                          : "text",
                  },
                ]);
              }}
            >
              <Plus size={14} aria-hidden="true" /> {k}
            </button>
          ))}
        </p>
      )}
      {c.inputs.length === 0 && (
        <p className="muted chatops-note">
          The command asks for nothing. Add an input for each value it needs.
        </p>
      )}
      {c.inputs.map((i, n) => (
        <fieldset className="chatops-channel" key={n}>
          <legend>{i.name || "New Input"}</legend>
          <div className="form-grid">
            <Field label="Name" error={errors["input" + n]}>
              <input
                value={i.name}
                maxLength={32}
                onChange={(e) =>
                  change(n, { name: commandName(e.target.value) })
                }
              />
            </Field>
            <Field label="Type">
              <select
                value={i.type}
                onChange={(e) =>
                  change(n, {
                    type: e.target.value as CommandInput["type"],
                    default: "",
                  })
                }
              >
                {inputTypes
                  .filter(
                    ([v]) => !tenant || (v !== "website" && v !== "stack"),
                  )
                  .map(([v, l]) => (
                    <option key={v} value={v}>
                      {l}
                    </option>
                  ))}
              </select>
            </Field>
            {i.type === "choice" && (
              <Choices input={i} onChange={(x) => change(n, x)} />
            )}
            <Field label="Default (Optional)">
              {i.type === "boolean" ? (
                <select
                  value={i.default}
                  onChange={(e) => change(n, { default: e.target.value })}
                >
                  <option value="">None</option>
                  <option value="yes">Yes</option>
                  <option value="no">No</option>
                </select>
              ) : i.type === "choice" ? (
                <select
                  value={i.default}
                  onChange={(e) => change(n, { default: e.target.value })}
                >
                  <option value="">None</option>
                  {i.choices.map((v) => (
                    <option key={v}>{v}</option>
                  ))}
                </select>
              ) : (
                <input
                  value={i.default}
                  maxLength={500}
                  onChange={(e) => change(n, { default: e.target.value })}
                />
              )}
            </Field>
            <Field label="Description (Optional)">
              <input
                value={i.help}
                maxLength={100}
                onChange={(e) => change(n, { help: e.target.value })}
              />
            </Field>
            {c.kind !== "shortcut" && (
              <Field
                label={
                  c.kind === "flow"
                    ? "Flow Input It Fills"
                    : "Argument It Fills"
                }
                hint="Leave empty when it has the same name."
              >
                <input
                  value={i.field}
                  maxLength={100}
                  placeholder={i.name}
                  onChange={(e) => change(n, { field: e.target.value })}
                />
              </Field>
            )}
          </div>
          <label className="check">
            <input
              type="checkbox"
              checked={i.required}
              onChange={(e) => change(n, { required: e.target.checked })}
            />
            Required
          </label>
          {live(i.type) && c.kind !== "shortcut" && (
            <label className="check">
              <input
                type="checkbox"
                checked={i.sendId}
                onChange={(e) => change(n, { sendId: e.target.checked })}
              />
              Pass the ID instead of the name
            </label>
          )}
          <button
            type="button"
            className="destructive"
            aria-label={"Remove the input " + i.name}
            onClick={() => onChange(c.inputs.filter((_, k) => k !== n))}
          >
            <Trash2 size={15} aria-hidden="true" /> Remove Input
          </button>
        </fieldset>
      ))}
    </Panel>
  );
}

/** Choices keeps what is typed, so a comma can be written before the next
 * choice. */
function Choices({
  input,
  onChange,
}: {
  input: CommandInput;
  onChange: (x: Partial<CommandInput>) => void;
}) {
  const [text, setText] = useState(input.choices.join(", "));
  return (
    <Field label="Choices" hint="Separated by commas, up to 25.">
      <input
        value={text}
        onChange={(e) => {
          setText(e.target.value);
          const choices = [
            ...new Set(
              e.target.value
                .split(",")
                .map((x) => x.trim())
                .filter(Boolean),
            ),
          ];
          onChange({
            choices,
            default: choices.includes(input.default) ? input.default : "",
          });
        }}
      />
    </Field>
  );
}

type TryResult = {
  ok: boolean;
  steps: { what: string; ok: boolean; message: string }[];
};

/** TryItAs checks a person's access to a saved command, running nothing. */
function TryItAs({
  id,
  dirty,
  data,
}: {
  id: string;
  dirty: boolean;
  data: ChatOverview;
}) {
  const [link, setLink] = useState(data.links[0]?.id ?? ""),
    [channel, setChannel] = useState(""),
    [result, setResult] = useState<TryResult | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const person = data.links.find((l) => l.id === link);
  const channels =
    data.connections.find((c) => c.name === person?.connection)?.channels ?? [];
  const chosen = channels.find((c) => c.id === channel) ?? channels[0];
  return (
    <Panel title="Try It As">
      <p className="help-text">
        Checks a person's access as things are now. Nothing runs.
      </p>
      {data.links.length === 0 ? (
        <p>Nobody has linked a chat account yet.</p>
      ) : (
        <>
          <div className="form-grid">
            <Field label="Person">
              <select
                value={link}
                onChange={(e) => {
                  setLink(e.target.value);
                  setResult(null);
                }}
              >
                {data.links.map((l) => (
                  <option key={l.id} value={l.id}>
                    {l.username} ({l.connection})
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Channel">
              <select
                value={chosen?.id ?? ""}
                onChange={(e) => {
                  setChannel(e.target.value);
                  setResult(null);
                }}
              >
                {channels.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name}
                  </option>
                ))}
              </select>
            </Field>
          </div>
          <button
            type="button"
            disabled={busy || dirty || !chosen}
            onClick={async () => {
              setBusy(true);
              try {
                setResult(
                  await api<TryResult>("/chatops/config/try", "POST", {
                    command: id,
                    link,
                    channel: chosen?.id,
                    values: {},
                  }),
                );
                setError("");
              } catch (e) {
                setError(message(e));
              } finally {
                setBusy(false);
              }
            }}
          >
            Try It
          </button>
          {dirty && (
            <p className="muted chatops-note">
              Save the draft first to try it.
            </p>
          )}
          <ErrorBox error={error} />
          {result && !dirty && (
            <div role="status" className="chatops-tried">
              <Status tone={result.ok ? "good" : "bad"}>
                {result.ok ? "Would Be Allowed" : "Refused"}
              </Status>
              <ul className="plain-list">
                {result.steps.map((s) => (
                  <li key={s.what}>
                    <Status tone={s.ok ? "good" : "bad"}>{s.what}</Status>
                    {s.message && <small>{s.message}</small>}
                  </li>
                ))}
              </ul>
            </div>
          )}
        </>
      )}
    </Panel>
  );
}

const example = (i: CommandInput) =>
  i.default ||
  {
    server: "example-server",
    website: "example.com",
    container: "example-server/web",
    stack: "shop",
    number: "3",
    boolean: "yes",
    choice: i.choices[0] ?? "…",
    text: "…",
  }[i.type];

function Preview({
  name,
  command: c,
  builtIn,
  targetName,
  draft,
  all,
}: {
  name: string;
  command: Rules & Partial<OwnCommand>;
  builtIn?: BuiltInCommand;
  targetName: string;
  draft: PanelConfig;
  all: BuiltInCommand[];
}) {
  const { app, light, pick } = useApp();
  const inputs = builtIn || c.kind === "reply" ? [] : (c.inputs ?? []);
  const line = lineWith(
    { reply: c.reply ?? "" },
    Object.fromEntries(inputs.map((i) => [i.name, example(i)])),
  );
  const behind =
    c.kind === "shortcut" && !builtIn
      ? all.find((b) => b.name === line.split(" ")[0])
      : undefined;
  const runs = builtIn
    ? builtIn.waits
    : c.kind === "shortcut"
      ? !!behind?.waits
      : c.kind !== "reply";
  const kind = kindNames[c.kind ?? "action"][0];
  const said = inputs.map((i) =>
    i.type === "text" || i.type === "number"
      ? i.name
      : i.name + " " + example(i),
  );
  const design = (of: "confirm" | "answer", title: string, body: string) => {
    const d = draft.messages[of];
    const values = {
      ...sample(of),
      ".title": title,
      ".body": body,
      ".command": name,
    };
    const start = startDesign(of);
    const text = fill(d?.text || start.text, values);
    return {
      title: fill(d?.title || start.title, values),
      // What is confirmed is always said, whatever the design says.
      lines: (of === "confirm" && !text.includes(body)
        ? text + "\n" + body
        : text
      ).split("\n"),
      color: d?.color,
    };
  };
  const what = builtIn
    ? builtIn.name === "restart"
      ? "Restart the container web on example-server."
      : "Run the Action Example."
    : behind
      ? line.charAt(0).toUpperCase() + line.slice(1) + "."
      : `Run the ${kind} ${targetName || "…"}${said.length ? " with " + said.join(", ") : ""}.`;
  const seen = (c.answer || draft.defaults.answer) === "channel";
  const asked = "alex used " + name;
  return (
    <Panel title="Preview" action={pick}>
      <p className="chat-typed mono" data-app={app}>
        {name}{" "}
        {inputs.map((i) => (
          <span key={i.name}>
            {i.name}: {example(i)}
          </span>
        ))}
      </p>
      {runs && (
        <>
          <p className="muted chatops-note">Then it asks</p>
          <ChatPreview
            app={app}
            light={light}
            asked={asked}
            only={c.confirm !== "second"}
            message={{
              ...design("confirm", "Confirm First", what),
              buttons:
                c.confirm === "app"
                  ? [{ label: "Cancel" }, { label: "Confirm in WeManageIt" }]
                  : [{ label: "Confirm", tone: "danger" }, { label: "Cancel" }],
            }}
          />
        </>
      )}
      <p className="muted chatops-note">
        {runs ? "Then it answers" : "It answers"}
      </p>
      <ChatPreview
        app={app}
        light={light}
        asked={asked}
        only={!seen}
        message={
          builtIn && !runs
            ? design("answer", builtIn.help, "The answer appears here.")
            : behind && !runs
              ? design("answer", behind.help, "The answer appears here.")
              : behind
                ? design("answer", "Done", `Did ${line}.`)
                : c.kind === "reply" && !builtIn
                  ? design("answer", c.help || "…", c.reply || "…")
                  : design("answer", "Done", `Started ${targetName || "…"}.`)
        }
      />
    </Panel>
  );
}

export default function CommandBuilder({
  start,
  builtIn,
  isNew = false,
  draft,
  all,
  data,
  groups,
  onSave,
  onDelete,
  onClose,
}: {
  /** start is the command as the draft has it; for a built-in one, its
   * rules alone matter. */
  start: OwnCommand;
  builtIn?: BuiltInCommand;
  isNew?: boolean;
  draft: PanelConfig;
  all: BuiltInCommand[];
  data: ChatOverview;
  groups: Group[];
  onSave: (c: OwnCommand) => Promise<void>;
  onDelete?: () => Promise<void>;
  onClose: () => void;
}) {
  const [c, setC] = useState(start),
    [saved, setSaved] = useState(start),
    [stored, setStored] = useState(!isNew),
    [shown, setShown] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const tenant = useInTenant();
  const list = useTargets(builtIn ? "reply" : c.kind);
  const target = Array.isArray(list)
    ? list.find((t) => t.id === c.target)
    : undefined;
  const dirty = JSON.stringify(c) !== JSON.stringify(saved) || !stored;
  const wrong = useMemo(
    () => (builtIn ? {} : problems(c, draft.commands, all)),
    [c, draft.commands, all, builtIn],
  );
  const errors: Record<string, string> = shown ? wrong : {};
  const dirtyRef = useRef(false);
  dirtyRef.current = JSON.stringify(c) !== JSON.stringify(saved);
  const name = builtIn ? "/wmi " + builtIn.name : "/" + (c.name || "command");
  const ask = () =>
    confirmAction({
      title: "Leave Without Saving?",
      body: `Your changes to ${name} are lost.`,
      confirmLabel: "Discard Changes",
      danger: true,
    });
  useEffect(
    () =>
      setLeaveGuard({
        dirty: () => (dirtyRef.current ? ["the command"] : []),
        ask: (_names, proceed, stay) =>
          void ask().then((yes) => (yes ? proceed() : stay())),
      }),
    // The guard reads the latest state through dirtyRef.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  );
  const set = (x: Partial<OwnCommand>) => setC((was) => ({ ...was, ...x }));
  async function save() {
    setShown(true);
    if (Object.keys(wrong).length > 0) {
      setError("Some fields need another look.");
      return;
    }
    setBusy(true);
    try {
      await onSave(c);
      setSaved(c);
      setStored(true);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="chatops-builder">
      <button
        type="button"
        className="text-button chatops-back"
        onClick={async () => {
          if (!dirtyRef.current || (await ask())) onClose();
        }}
      >
        <ArrowLeft size={16} aria-hidden="true" /> Commands
      </button>
      <h2>{stored ? "Edit " + name : "New Command"}</h2>
      <div className="chatops-two">
        <div className="chatops-stack">
          {builtIn ? (
            <Panel title="Command">
              <p className="mono">/wmi {builtIn.usage}</p>
              <p>{builtIn.help}</p>
            </Panel>
          ) : (
            <>
              <Panel title="Name">
                <div className="form-grid">
                  <Field
                    label="Command"
                    hint="Small letters, numbers and dashes. People type it after a slash."
                    error={errors.name}
                  >
                    <input
                      className="mono"
                      maxLength={32}
                      value={c.name}
                      onChange={(e) =>
                        set({ name: commandName(e.target.value) })
                      }
                    />
                  </Field>
                  <Field
                    label="Description"
                    hint="Shown in the chat app's list of commands."
                    error={errors.help}
                  >
                    <input
                      maxLength={100}
                      value={c.help}
                      onChange={(e) => set({ help: e.target.value })}
                    />
                  </Field>
                </div>
              </Panel>
              <Panel title="What It Does">
                <div
                  className="chatops-kinds"
                  role="group"
                  aria-label="What it does"
                >
                  {(tenant
                    ? (["reply", "shortcut"] as const)
                    : (Object.keys(kindNames) as CommandKind[])
                  ).map((k) => {
                    const Icon = kindIcons[k];
                    return (
                      <button
                        key={k}
                        type="button"
                        aria-pressed={c.kind === k}
                        onClick={() =>
                          k !== c.kind &&
                          set({
                            kind: k,
                            target: "",
                            // A line and its inputs go together, and a
                            // reply is no line.
                            reply: "",
                            confirm: k === "shortcut" ? "" : c.confirm,
                            inputs:
                              k === "action" || k === "flow"
                                ? c.kind === "shortcut"
                                  ? []
                                  : c.inputs
                                : [],
                          })
                        }
                      >
                        <Icon size={18} aria-hidden="true" />
                        <strong>{kindNames[k][0]}</strong>
                        <small>{kindNames[k][1]}</small>
                      </button>
                    );
                  })}
                </div>
                {c.kind === "reply" ? (
                  <Field label="Reply" error={errors.reply}>
                    <textarea
                      rows={4}
                      maxLength={1500}
                      value={c.reply}
                      onChange={(e) => set({ reply: e.target.value })}
                    />
                  </Field>
                ) : c.kind === "shortcut" ? (
                  <div className="form-grid">
                    <Field label="Built-In Command">
                      <select
                        value={c.reply.trim().split(/\s+/)[0]}
                        onChange={(e) => set(startOf(e.target.value))}
                      >
                        <option value="">Choose one</option>
                        {all
                          .filter(
                            (b) => starts[b.name] || !b.usage.includes(" "),
                          )
                          .map((b) => (
                            <option key={b.name} value={b.name}>
                              {b.name}: {b.help}
                            </option>
                          ))}
                      </select>
                    </Field>
                    <Field
                      label="What It Runs"
                      hint="An input's name in braces stands for its value. Fixed words can stay as they are, such as start example-server/web."
                      keepHint
                      error={errors.reply}
                    >
                      <input
                        className="mono"
                        maxLength={500}
                        value={c.reply}
                        onChange={(e) => set({ reply: e.target.value })}
                      />
                    </Field>
                  </div>
                ) : list === "failed" ? (
                  <p role="status">
                    {kindNames[c.kind][0]}s could not be read. They may not be
                    available here.
                  </p>
                ) : (
                  <Field
                    label={kindNames[c.kind][0]}
                    error={errors.target}
                    hint={
                      list && list.length === 0
                        ? `There is no ${kindNames[c.kind][0]} yet.`
                        : undefined
                    }
                  >
                    <Choice
                      value={c.target}
                      placeholder={list ? "Choose one" : "Loading…"}
                      options={(list ?? []).map((t) => ({
                        value: t.id,
                        label: t.name,
                      }))}
                      onChange={(id) => set({ target: id })}
                    />
                  </Field>
                )}
              </Panel>
              <Inputs
                command={c}
                target={target}
                errors={errors}
                onChange={(inputs) => set({ inputs })}
              />
            </>
          )}
          <WhoAndWhere
            rules={c}
            onChange={set}
            connections={data.connections}
            groups={groups}
            own={!builtIn}
          />
          {!builtIn && c.channels.length === 0 && (
            <p className="muted chatops-note">
              No channel is ticked, so nobody can use it yet.
            </p>
          )}
          <SafetyAndAnswer
            rules={c}
            onChange={set}
            confirms={
              builtIn
                ? builtIn.waits
                : c.kind !== "reply" && c.kind !== "shortcut"
            }
            standard={draft.defaults.answer}
          />
          {!builtIn && c.kind === "shortcut" && (
            <p className="muted chatops-note">
              The channel must allow the built-in command too, and it is
              confirmed as that one is.
            </p>
          )}
          <div className="sticky-actions chatops-save">
            <ErrorBox error={error} />
            <p>
              {stored && !dirty
                ? "Saved as a draft. Chat changes when you publish."
                : "Saving keeps a draft. Chat changes when you publish."}
            </p>
            {onDelete && stored && (
              <button
                type="button"
                className="destructive"
                disabled={busy}
                onClick={() => void onDelete()}
              >
                <Trash2 size={15} aria-hidden="true" /> Delete Command
              </button>
            )}
            <button
              type="button"
              className="primary"
              disabled={busy || !dirty}
              onClick={() => void save()}
            >
              Save Draft
            </button>
          </div>
        </div>
        <div className="chatops-side">
          <Preview
            name={name}
            command={c}
            builtIn={builtIn}
            targetName={target?.name ?? ""}
            draft={draft}
            all={all}
          />
          {stored && (
            <TryItAs
              id={builtIn ? builtIn.name : c.id}
              dirty={dirty}
              data={data}
            />
          )}
        </div>
      </div>
    </div>
  );
}
