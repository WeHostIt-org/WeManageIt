// The Commands tab lists the administrators' commands and the built-in ones,
// and opens the Command Builder.
import { useState } from "react";
import { Download, PackagePlus, Plus } from "lucide-react";
import ActionGroup from "../../components/ActionGroup";
import { confirmAction } from "../../components/ConfirmDialog";
import { Empty, TableWrap } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { targetTitle } from "../../lib/target";
import CommandBuilder, { type Group } from "./CommandBuilder";
import PackDialog from "./PackDialog";
import { toFile } from "./packs";
import type { ChatOverview } from "./model";
import { useInTenant } from "./tenant";
import {
  answerWords,
  channelWords,
  channelsOf,
  commandName,
  kindNames,
  newCommand,
  plainRules,
  withCommand,
  withoutCommand,
  type BuiltInCommand,
  type OwnCommand,
  type PanelConfig,
  type PanelView,
  type Rules,
} from "./panel";

export type SaveDraft = (draft: PanelConfig) => Promise<PanelView>;

export type Open =
  { own: OwnCommand; isNew: boolean } | { builtIn: BuiltInCommand } | null;

const sections: [string, string[]][] = [
  ["Status", ["status", "observe", "oncall"]],
  ["Alerts", ["alerts", "alert-actions", "page"]],
  [
    "Changes",
    [
      "containers",
      "power",
      "logs",
      "deploy",
      "backups",
      "run",
      "approvals",
      "issues",
      "ask",
      "killswitch",
    ],
  ],
];

const rulesOnly = (c: OwnCommand): Rules => ({
  off: c.off,
  channels: c.channels,
  group: c.group,
  roles: c.roles,
  confirm: c.confirm,
  wait: c.wait,
  answer: c.answer,
});

export default function CommandsTab({
  view,
  data,
  groups,
  open,
  onOpen,
  save,
  act,
}: {
  view: PanelView;
  data: ChatOverview;
  groups: Group[];
  open: Open;
  onOpen: (o: Open) => void;
  save: SaveDraft;
  act: (fn: () => Promise<string>) => Promise<void>;
}) {
  const [q, setQ] = useState(""),
    [adding, setAdding] = useState(false);
  const draft = view.draft,
    tenant = useInTenant();
  // A tenant's commands reply or run a built-in one.
  const start = (): OwnCommand => ({
    ...newCommand(crypto.randomUUID()),
    ...(tenant ? { kind: "shortcut" as const } : {}),
  });
  const all = channelsOf(data.connections);
  const changed = (id: string) => view.changes.some((c) => c.id === id);
  if (open && "builtIn" in open)
    return (
      <CommandBuilder
        key={open.builtIn.name}
        builtIn={open.builtIn}
        start={{
          ...newCommand(""),
          ...(draft.builtIn[open.builtIn.name] ?? plainRules()),
        }}
        draft={draft}
        all={view.builtIn}
        data={data}
        groups={groups}
        onClose={() => onOpen(null)}
        onSave={async (c) => {
          await save({
            ...draft,
            builtIn: { ...draft.builtIn, [open.builtIn.name]: rulesOnly(c) },
          });
        }}
      />
    );
  const remove = async (c: OwnCommand) => {
    const ok = await confirmAction({
      title: targetTitle("Delete", { kind: "Command", names: ["/" + c.name] }),
      body: "It leaves the draft, with the alert buttons that run it. Chat keeps it until you publish.",
      confirmLabel: "Delete Command",
      danger: true,
    });
    if (ok)
      await act(async () => {
        await save(withoutCommand(draft, c.id));
        onOpen(null);
        return `/${c.name} is deleted from the draft.`;
      });
  };
  if (open)
    return (
      <CommandBuilder
        key={open.own.id}
        start={open.own}
        isNew={open.isNew}
        draft={draft}
        all={view.builtIn}
        data={data}
        groups={groups}
        onClose={() => onOpen(null)}
        onDelete={() => remove(open.own)}
        onSave={async (c) => {
          await save(withCommand(draft, c));
        }}
      />
    );
  const hit = (...text: string[]) =>
    text.join(" ").toLowerCase().includes(q.trim().toLowerCase());
  const own = draft.commands.filter((c) =>
    hit("/" + c.name, c.help, kindNames[c.kind][0]),
  );
  const turn = (name: string, on: boolean, next: PanelConfig) =>
    act(async () => {
      await save(next);
      return `${name} is ${on ? "on" : "off"} in the draft.`;
    });
  const row = (
    key: string,
    name: string,
    help: string,
    runs: string,
    rules: Rules,
    isOwn: boolean,
    edit: () => void,
    onTurn: (off: boolean) => void,
    more: { label: string; danger?: boolean; onSelect: () => void }[],
  ) => (
    <tr key={key}>
      <th scope="row">
        <span className="mono">{name}</span>
        <small>
          {help}
          {changed(key) && " · Not published yet"}
        </small>
      </th>
      <td>{runs}</td>
      <td>{channelWords(rules.channels, all, isOwn)}</td>
      <td>{answerWords(rules, draft.defaults)}</td>
      <td>
        <label className="check chatops-switch">
          <input
            type="checkbox"
            role="switch"
            aria-label={name + " is on"}
            checked={!rules.off}
            onChange={(e) => onTurn(!e.target.checked)}
          />
          {rules.off ? "Off" : "On"}
        </label>
      </td>
      <td>
        <ActionGroup
          target={name}
          main={[{ label: "Edit", onSelect: edit }]}
          more={more}
        />
      </td>
    </tr>
  );
  const head = (
    <thead>
      <tr>
        <th scope="col">Command</th>
        <th scope="col">What It Runs</th>
        <th scope="col">Channels</th>
        <th scope="col">Who Sees the Answer</th>
        <th scope="col">State</th>
        <th scope="col">Actions</th>
      </tr>
    </thead>
  );
  const fresh = () => onOpen({ own: start(), isNew: true });
  const shown = sections
    .map(
      ([title, groupsIn]) =>
        [
          title,
          view.builtIn.filter(
            (b) => groupsIn.includes(b.group) && hit("/wmi " + b.name, b.help),
          ),
        ] as const,
    )
    .filter(([, l]) => l.length > 0);
  return (
    <>
      <div className="toolbar" role="group" aria-label="Commands">
        <input
          type="search"
          aria-label="Search commands"
          placeholder="Search Commands"
          value={q}
          onChange={(e) => setQ(e.target.value)}
        />
        {draft.commands.length > 0 && (
          <button
            type="button"
            onClick={() => {
              const url = URL.createObjectURL(
                new Blob([toFile(draft.commands)], {
                  type: "application/json",
                }),
              );
              const a = document.createElement("a");
              a.href = url;
              a.download = "chat-commands.json";
              a.click();
              setTimeout(() => URL.revokeObjectURL(url));
            }}
          >
            <Download size={16} aria-hidden="true" /> Export Commands
          </button>
        )}
        <button type="button" onClick={() => setAdding(true)}>
          <PackagePlus size={16} aria-hidden="true" /> Add a Pack
        </button>
        <button type="button" className="primary" onClick={fresh}>
          <Plus size={16} aria-hidden="true" /> New Command
        </button>
      </div>
      {adding && (
        <PackDialog
          view={view}
          data={data}
          onClose={() => setAdding(false)}
          onAdd={async (list) => {
            await save({ ...draft, commands: [...draft.commands, ...list] });
            setAdding(false);
          }}
        />
      )}
      <Panel title="Your Commands" flush={own.length > 0}>
        {own.length === 0 ? (
          <Empty
            title={
              draft.commands.length === 0
                ? "No Commands of Your Own"
                : "No Matches"
            }
          >
            {draft.commands.length === 0
              ? "Make one, or add a pack of ready-made commands and change them as you like."
              : "None of your commands fits the search."}
          </Empty>
        ) : (
          <TableWrap label="Your commands">
            <table>
              {head}
              <tbody>
                {own.map((c) =>
                  row(
                    c.id,
                    "/" + c.name,
                    c.help,
                    kindNames[c.kind][0],
                    c,
                    true,
                    () => onOpen({ own: c, isNew: false }),
                    (off) =>
                      void turn(
                        "/" + c.name,
                        !off,
                        withCommand(draft, { ...c, off }),
                      ),
                    [
                      {
                        label: "Duplicate",
                        onSelect: () =>
                          onOpen({
                            own: {
                              ...c,
                              id: crypto.randomUUID(),
                              name: commandName(c.name + "-copy"),
                            },
                            isNew: true,
                          }),
                      },
                      {
                        label: "Delete Command",
                        danger: true,
                        onSelect: () => void remove(c),
                      },
                    ],
                  ),
                )}
              </tbody>
            </table>
          </TableWrap>
        )}
      </Panel>
      {shown.map(([title, list]) => (
        <Panel key={title} title={title} flush>
          <TableWrap label={title + " commands"}>
            <table>
              {head}
              <tbody>
                {list.map((b) => {
                  const rules = draft.builtIn[b.name] ?? plainRules();
                  return row(
                    b.name,
                    "/wmi " + b.name,
                    b.help,
                    "Built In",
                    rules,
                    false,
                    () => onOpen({ builtIn: b }),
                    (off) =>
                      void turn("/wmi " + b.name, !off, {
                        ...draft,
                        builtIn: {
                          ...draft.builtIn,
                          [b.name]: { ...rules, off },
                        },
                      }),
                    [],
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        </Panel>
      ))}
    </>
  );
}
