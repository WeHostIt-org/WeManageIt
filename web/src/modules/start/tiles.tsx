import { useState, type FormEvent } from "react";
import { ListState } from "../../components/ListState";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { appIcons } from "../appcatalog/icons";
import { hostOf, target, type Found, type Tile } from "./types";
import { TileIcon } from "./view";

const maxIcon = 32 * 1024;
const imageTypes =
  "image/png,image/jpeg,image/gif,image/webp,image/x-icon,.ico";
// newId names a tile until Core gives it an id. randomUUID does not exist
// over plain HTTP.
const newId = () =>
  "new-" +
  Array.from(crypto.getRandomValues(new Uint8Array(12)), (b) =>
    b.toString(16).padStart(2, "0"),
  ).join("");
const label = (s: string) => s.slice(0, 1).toUpperCase() + s.slice(1);

function readIcon(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    if (file.size > maxIcon)
      return reject(new Error("An icon is at most 32 KiB."));
    const r = new FileReader();
    r.onerror = () => reject(new Error("That file could not be read."));
    r.onload = () =>
      resolve(
        String(r.result).replace(
          "data:image/vnd.microsoft.icon;",
          "data:image/x-icon;",
        ),
      );
    r.readAsDataURL(file);
  });
}

/** TileDialog adds or changes one tile. */
export function TileDialog({
  tile,
  tenant,
  pageId = "",
  onClose,
  onDone,
}: {
  tile?: Tile;
  tenant: boolean;
  pageId?: string;
  onClose: () => void;
  onDone: (t: Tile) => void;
}) {
  const [t, setT] = useState<Tile>(
      tile ?? {
        id: newId(),
        title: "",
        url: "",
        note: "",
        icon: "",
        monitorId: "",
      },
    ),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const monitors = useList<{ id: string; name: string }[]>(
    tenant ? null : "/uptime/monitors",
  );
  const set = (x: Partial<Tile>) => setT({ ...t, ...x });
  const custom = t.icon.startsWith("data:");
  async function look() {
    setBusy(true);
    setError("");
    try {
      const r = await api<{
        reachable: boolean;
        title: string;
        icon: string;
        error: string;
      }>("/start/look", "POST", { url: t.url.trim(), pageId });
      if (!r.reachable)
        setError("Core could not open that address: " + r.error);
      else if (!r.icon) setError("That page has no icon a tile can use.");
      set({ title: t.title || r.title, icon: r.icon || t.icon });
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  function submit(e: FormEvent) {
    e.preventDefault();
    if (!target(t.url.trim()))
      return setError(
        "Enter a web address that starts with http:// or https://.",
      );
    onDone({ ...t, title: t.title.trim(), url: t.url.trim() });
  }
  return (
    <Modal title={tile ? "Edit " + tile.title : "Add Link"} onClose={onClose}>
      <form className="fleet-form" onSubmit={submit}>
        <ErrorBox error={error} />
        <Field label="Address">
          <input
            required
            placeholder="https://wiki.example.com"
            value={t.url}
            onChange={(e) => set({ url: e.target.value })}
          />
        </Field>
        <Field label="Title">
          <input
            required
            maxLength={80}
            value={t.title}
            onChange={(e) => set({ title: e.target.value })}
          />
        </Field>
        <Field label="Note">
          <input
            maxLength={200}
            value={t.note}
            onChange={(e) => set({ note: e.target.value })}
          />
        </Field>
        <div className="start-icon-field">
          <TileIcon tile={t} />
          <Field label="Icon">
            <select
              value={custom ? "custom" : t.icon}
              onChange={(e) =>
                e.target.value !== "custom" && set({ icon: e.target.value })
              }
            >
              <option value="">First letter</option>
              {custom && <option value="custom">Own image</option>}
              {Object.keys(appIcons).map((n) => (
                <option key={n} value={n}>
                  {label(n)}
                </option>
              ))}
            </select>
          </Field>
          {!tenant && (
            <button
              type="button"
              disabled={busy || !/^https?:\/\//.test(t.url.trim())}
              onClick={() => void look()}
            >
              {busy ? "Looking…" : "Get From Site"}
            </button>
          )}
        </div>
        <Field
          label="Upload an Icon"
          hint="PNG, JPEG, GIF, WebP or ICO, at most 32 KiB."
          helpDoc="startpage"
        >
          <input
            type="file"
            accept={imageTypes}
            onChange={(e) => {
              const f = e.target.files?.[0];
              if (f)
                readIcon(f).then(
                  (icon) => {
                    setError("");
                    setT((x) => ({ ...x, icon }));
                  },
                  (x: unknown) => setError(message(x)),
                );
            }}
          />
        </Field>
        {!tenant && (monitors.data?.length ?? 0) > 0 && (
          <Field
            label="State From"
            hint="The monitor whose state the tile shows. Automatic uses one that checks the same address."
            helpDoc="startpage"
          >
            <select
              value={t.monitorId}
              onChange={(e) => set({ monitorId: e.target.value })}
            >
              <option value="">Automatic</option>
              {t.monitorId &&
                !monitors.data?.some((m) => m.id === t.monitorId) && (
                  <option value={t.monitorId}>
                    A monitor that is not there
                  </option>
                )}
              {(monitors.data ?? []).map((m) => (
                <option key={m.id} value={m.id}>
                  {m.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary">{tile ? "Done" : "Add Link"}</button>
        </div>
      </form>
    </Modal>
  );
}

const kinds: Record<Found["kind"], string> = {
  app: "Installed app",
  container: "Container",
  webview: "Web view",
  monitor: "Monitor",
};

/** AddTiles offers what WeManageIt already knows an address of. */
export function AddTiles({
  have,
  onClose,
  onDone,
}: {
  have: string[];
  onClose: () => void;
  onDone: (tiles: Tile[]) => void;
}) {
  const read = useList<Found[]>("/start/discover");
  const [chosen, setChosen] = useState<string[]>([]),
    [search, setSearch] = useState("");
  const trim = (s: string) => s.replace(/\/$/, "");
  const there = new Set(have.map(trim));
  const list = (read.data ?? []).filter(
    (f) =>
      !there.has(trim(f.url)) &&
      `${f.title} ${f.url} ${f.where}`
        .toLowerCase()
        .includes(search.toLowerCase()),
  );
  return (
    <Modal title="Find Apps" onClose={onClose} medium>
      <Field label="Search">
        <input value={search} onChange={(e) => setSearch(e.target.value)} />
      </Field>
      <ListState
        read={read}
        loading="Looking for apps on your servers…"
        empty={
          <Empty title="Nothing Found">
            No app, web view or monitor with an address was found. Add a link
            instead.
          </Empty>
        }
      >
        {list.length === 0 ? (
          <Empty title="No Matches">
            Everything found is on this page already, or does not match.
          </Empty>
        ) : (
          <ul className="pick-list start-pick">
            {list.map((f) => (
              <li key={f.url}>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={chosen.includes(f.url)}
                    onChange={(e) =>
                      setChosen(
                        e.target.checked
                          ? [...chosen, f.url]
                          : chosen.filter((x) => x !== f.url),
                      )
                    }
                  />
                  <TileIcon tile={f} />
                  <span className="start-words">
                    <span className="start-title">{f.title}</span>
                    <span className="start-note">
                      {hostOf(f.url)}, {kinds[f.kind].toLowerCase()}
                      {f.where && ` on ${f.where}`}
                    </span>
                  </span>
                </label>
              </li>
            ))}
          </ul>
        )}
      </ListState>
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={chosen.length === 0}
          onClick={() =>
            onDone(
              (read.data ?? [])
                .filter((f) => chosen.includes(f.url))
                .map((f) => ({
                  id: newId(),
                  title: f.title.slice(0, 80),
                  url: f.url,
                  note: "",
                  icon: f.icon,
                  monitorId: f.monitorId,
                })),
            )
          }
        >
          {chosen.length === 0
            ? "Add"
            : `Add ${chosen.length} ${chosen.length === 1 ? "Tile" : "Tiles"}`}
        </button>
      </div>
    </Modal>
  );
}
