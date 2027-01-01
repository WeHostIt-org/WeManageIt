// The Access tab shows, for one bot, which channel takes which commands.
// What channels allow of the built-in commands changes at once; the
// administrators' own commands change with the draft.
import { useState } from "react";
import { api, message } from "../../lib/api";
import { Empty, ErrorBox, Field, TableWrap } from "../../components/ui";
import { Panel } from "../../components/workspace";
import type { Group } from "./CommandBuilder";
import type { SaveDraft } from "./CommandsTab";
import { body, draftOf, groupName, type ChatOverview } from "./model";
import type { PanelView } from "./panel";

type Pending = Record<string, boolean>;

export default function AccessTab({
  view,
  data,
  groups,
  save,
  onSaved,
}: {
  view: PanelView;
  data: ChatOverview;
  groups: Group[];
  save: SaveDraft;
  onSaved: (said: string) => void;
}) {
  const [id, setId] = useState(data.connections[0]?.id ?? ""),
    [pending, setPending] = useState<Pending>({}),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const c = data.connections.find((x) => x.id === id) ?? data.connections[0];
  if (!c || c.channels.length === 0)
    return (
      <Panel title="What Each Channel Allows">
        <Empty title="No Channels Yet">
          Add a connection and list its channels under Connections first.
        </Empty>
      </Panel>
    );
  const commandsOf = (g: string) =>
    view.builtIn.filter((b) => b.group === g).map((b) => b.name);
  const who = (ids: string[]) => {
    const names = [
      ...new Set(
        ids
          .filter(Boolean)
          .map(
            (g) => groups.find((x) => x.id === g)?.name ?? "A removed group",
          ),
      ),
    ];
    if (names.length === 0) return "Everyone linked";
    return ids.some((x) => !x)
      ? "Everyone linked, some only " + names.join(", ")
      : names.join(", ");
  };
  const cell = (key: string, now: boolean, label: string) => (
    <td key={key}>
      <input
        type="checkbox"
        aria-label={label}
        checked={pending[key] ?? now}
        disabled={busy}
        onChange={(e) => {
          const next = { ...pending };
          if (e.target.checked === now) delete next[key];
          else next[key] = e.target.checked;
          setPending(next);
        }}
      />
    </td>
  );
  const put = (list: string[], v: string, on: boolean) =>
    on ? [...new Set([...list, v])] : list.filter((x) => x !== v);
  async function store() {
    if (!c) return;
    const provider = data.providers.find((p) => p.name === c.provider);
    if (!provider) return;
    setBusy(true);
    try {
      const keys = Object.entries(pending).map(([k, on]) => {
        const [kind, what, channel] = k.split("|");
        return { kind, what, channel, on };
      });
      const built = keys.filter((k) => k.kind === "group"),
        own = keys.filter((k) => k.kind === "own");
      if (built.length > 0) {
        const d = draftOf(c);
        // draftOf leaves the channels' IDs out, in the same order.
        d.channels = d.channels.map((x, i) => ({
          ...x,
          commands: built
            .filter((k) => k.channel === c.channels[i].id)
            .reduce((l, k) => put(l, k.what, k.on), x.commands),
        }));
        await api("/chatops/connections/" + c.id, "PUT", body(d, provider));
      }
      if (own.length > 0)
        await save({
          ...view.draft,
          commands: view.draft.commands.map((x) => ({
            ...x,
            channels: own
              .filter((k) => k.what === x.id)
              .reduce((l, k) => put(l, k.channel, k.on), x.channels),
          })),
        });
      setPending({});
      setError("");
      onSaved(
        built.length === 0
          ? "Saved as a draft. Publish it to change chat."
          : own.length === 0
            ? "Access saved."
            : "Access saved. Your own commands change when you publish.",
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const count = Object.keys(pending).length;
  return (
    <>
      <Panel title="What Each Channel Allows" flush>
        <div className="toolbar" role="group" aria-label="Bot">
          <Field label="Bot">
            <select
              value={c.id}
              disabled={count > 0}
              onChange={(e) => setId(e.target.value)}
            >
              {data.connections.map((x) => (
                <option key={x.id} value={x.id}>
                  {x.name}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <TableWrap label="Commands by channel" grid>
          <table className="chatops-grid">
            <thead>
              <tr>
                <th scope="col">Command</th>
                {c.channels.map((x) => (
                  <th scope="col" key={x.id}>
                    {x.name}
                  </th>
                ))}
                <th scope="col">Who</th>
              </tr>
            </thead>
            <tbody>
              {data.groups.map((g) => (
                <tr key={g}>
                  <th scope="row">
                    {groupName(g)}
                    <small>{commandsOf(g).join(", ")}</small>
                  </th>
                  {c.channels.map((x) =>
                    cell(
                      `group|${g}|${x.id}`,
                      x.commands.includes(g),
                      `${groupName(g)} in ${x.name}`,
                    ),
                  )}
                  <td>
                    {who(
                      commandsOf(g).map(
                        (n) => view.draft.builtIn[n]?.group ?? "",
                      ),
                    )}
                  </td>
                </tr>
              ))}
              {view.draft.commands.map((o) => (
                <tr key={o.id}>
                  <th scope="row">
                    <span className="mono">/{o.name}</span>
                    <small>Your command{o.off ? ", off" : ""}</small>
                  </th>
                  {c.channels.map((x) =>
                    cell(
                      `own|${o.id}|${x.id}`,
                      o.channels.includes(x.id),
                      `/${o.name} in ${x.name}`,
                    ),
                  )}
                  <td>{who([o.group])}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      </Panel>
      <div className="sticky-actions chatops-save">
        <ErrorBox error={error} />
        <p>
          People always need permission in WeManageIt too.
          {data.groups.includes("run") &&
            " Which Actions and Procedures the run command may start is set under Connections."}
        </p>
        {count > 0 && (
          <button type="button" disabled={busy} onClick={() => setPending({})}>
            Reset
          </button>
        )}
        <button
          type="button"
          className="primary"
          disabled={busy || count === 0}
          onClick={() => void store()}
        >
          Save Access
        </button>
      </div>
    </>
  );
}
