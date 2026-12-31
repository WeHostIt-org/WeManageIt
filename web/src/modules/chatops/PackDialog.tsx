// Add Commands: a ready-made pack, or a file of commands from another place.
import { useRef, useState } from "react";
import { message } from "../../lib/api";
import { ErrorBox, Modal } from "../../components/ui";
import type { ChatOverview } from "./model";
import { fromFile, fromPack, missing, packs, taken, type Pack } from "./packs";
import type { OwnCommand, PanelView } from "./panel";

export default function PackDialog({
  view,
  data,
  onAdd,
  onClose,
}: {
  view: PanelView;
  data: ChatOverview;
  onAdd: (list: OwnCommand[]) => Promise<void>;
  onClose: () => void;
}) {
  const has = (p: Pack) => taken(p, view.draft.commands, view.builtIn);
  const free = (p: Pack) =>
    p.commands.map((c) => c.name).filter((n) => !has(p).includes(n));
  const known = packs
    .map((p) => ({
      ...p,
      // An edition without a module has none of its commands.
      commands: p.commands.filter((c) =>
        view.builtIn.some((b) => b.name === c.reply.split(" ")[0]),
      ),
    }))
    .filter((p) => p.commands.length > 0);
  const [pack, setPack] = useState<Pack | null>(known[0] ?? null),
    [names, setNames] = useState<string[]>(known[0] ? free(known[0]) : []),
    [channels, setChannels] = useState<string[]>([]),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const file = useRef<HTMLInputElement>(null);
  const choose = (p: Pack) => {
    setPack(p);
    setNames(free(p));
    setError("");
  };
  const list = pack?.commands.filter((c) => names.includes(c.name)) ?? [];
  const not = missing(list, channels, data.connections, view.builtIn);
  const all = data.connections.flatMap((c) =>
    c.channels.map((x) => ({ id: x.id, name: x.name, bot: c.name })),
  );
  return (
    <Modal title="Add Commands" onClose={onClose} medium>
      <div className="chatops-kinds" role="group" aria-label="Command pack">
        {known.map((p) => (
          <button
            key={p.name}
            type="button"
            aria-pressed={pack?.name === p.name}
            onClick={() => choose(p)}
          >
            <strong>{p.name}</strong>
            <small>{p.help}</small>
          </button>
        ))}
        <button
          type="button"
          aria-pressed={pack?.name === "From a File"}
          onClick={() => file.current?.click()}
        >
          <strong>From a File</strong>
          <small>Commands exported from another WeManageIt</small>
        </button>
        <input
          ref={file}
          type="file"
          accept=".json,application/json"
          aria-label="File of commands"
          hidden
          onChange={async (e) => {
            const f = e.target.files?.[0];
            e.target.value = "";
            if (!f) return;
            try {
              if (f.size > 1_000_000)
                throw new Error("The file is larger than 1 MB.");
              choose(fromFile(await f.text()));
            } catch (x) {
              setError(message(x));
            }
          }}
        />
      </div>
      <ErrorBox error={error} />
      {pack && (
        <fieldset className="chatops-checks chatops-pack">
          <legend>Commands</legend>
          {pack.commands.map((c) => (
            <label className="check" key={c.name}>
              <input
                type="checkbox"
                checked={names.includes(c.name)}
                disabled={has(pack).includes(c.name)}
                onChange={(e) =>
                  setNames(
                    e.target.checked
                      ? [...names, c.name]
                      : names.filter((n) => n !== c.name),
                  )
                }
              />
              <span>
                <span className="mono">/{c.name}</span>
                <small>
                  {c.help}
                  {has(pack).includes(c.name) && " · Already here"}
                  {c.off && " · Comes in turned off"}
                </small>
              </span>
            </label>
          ))}
        </fieldset>
      )}
      {pack?.commands.some((c) => c.off) && (
        <p className="muted chatops-note">
          Check what the commands that are off run here, then turn them on.
        </p>
      )}
      <fieldset className="chatops-checks chatops-pack">
        <legend>Channels</legend>
        {all.length === 0 && (
          <p className="muted chatops-note">
            No channel is listed yet. You can tick them later in each command.
          </p>
        )}
        {all.map((x) => (
          <label className="check" key={x.id}>
            <input
              type="checkbox"
              checked={channels.includes(x.id)}
              onChange={(e) =>
                setChannels(
                  e.target.checked
                    ? [...channels, x.id]
                    : channels.filter((id) => id !== x.id),
                )
              }
            />
            <span>
              {x.name}
              {data.connections.length > 1 && <small>{x.bot}</small>}
            </span>
          </label>
        ))}
      </fieldset>
      {not.length > 0 && (
        <div className="notice warning chatops-lacks" role="status">
          Allow these under Access too, or the commands are refused:
          <ul>
            {not.map((l) => (
              <li key={l}>{l}</li>
            ))}
          </ul>
        </div>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={busy || list.length === 0}
          onClick={async () => {
            setBusy(true);
            try {
              await onAdd(fromPack(list, channels, () => crypto.randomUUID()));
            } catch (x) {
              setError(message(x));
              setBusy(false);
            }
          }}
        >
          {list.length === 1 ? "Add 1 Command" : `Add ${list.length} Commands`}
        </button>
      </div>
    </Modal>
  );
}
