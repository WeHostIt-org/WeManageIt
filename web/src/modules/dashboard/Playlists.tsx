import { useEffect, useRef, useState } from "react";
import { Pause, Play, SkipBack, SkipForward, Square } from "lucide-react";
import { api, message } from "../../lib/api";
import { Field } from "../../components/ui";
import { dashboardHash, hashParams } from "./model";
import { durationMs } from "./time";
import { nextStop, playlistOf } from "./chrome";

export type PlaylistItem = {
  type: "dashboard_by_uid" | "dashboard_by_tag";
  value: string;
};
export type Playlist = {
  id: string;
  uid: string;
  name: string;
  interval: string;
  items: PlaylistItem[];
};
type Stop = { id: string; uid: string; name: string };

const base = "/api/dashboard-playlists";

// startHref opens the first dashboard of a playlist in kiosk mode.
export const startHref = (p: Playlist, stops: Stop[], kiosk = true) => {
  const q = new URLSearchParams({ playlist: p.uid, pi: "0" });
  if (kiosk) q.set("kiosk", "");
  return stops[0] ? dashboardHash(stops[0].uid, q) : "";
};

// Playlists lists, edits and starts playlists (the Manage page's tab).
// Operators and administrators may change them; the server refuses others.
export function Playlists({ canEdit = true }: { canEdit?: boolean }) {
  const [list, setList] = useState<Playlist[] | null>(null),
    [editing, setEditing] = useState<Playlist | null>(null),
    [error, setError] = useState("");
  const load = () =>
    api<Playlist[]>(base)
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, []);
  const start = async (p: Playlist, kiosk: boolean) => {
    try {
      const r = await api<{ dashboards: Stop[] }>(
        `${base}/${encodeURIComponent(p.uid)}/dashboards`,
      );
      if (!r.dashboards.length) {
        setError(`${p.name} has no dashboard you can open.`);
        return;
      }
      location.hash = startHref(p, r.dashboards, kiosk);
    } catch (e) {
      setError(message(e));
    }
  };
  return (
    <div className="dg-playlists">
      <p className="help-text">
        A playlist shows dashboards in turn, for wall screens. Each viewer sees
        only the dashboards they may open. Press Escape to leave kiosk mode.
      </p>
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
      {canEdit && !editing && (
        <button
          type="button"
          onClick={() =>
            setEditing({
              id: "",
              uid: "",
              name: "",
              interval: "5m",
              items: [{ type: "dashboard_by_tag", value: "" }],
            })
          }
        >
          New Playlist
        </button>
      )}
      {editing && (
        <PlaylistForm
          value={editing}
          onCancel={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
      {list && !list.length && !editing && (
        <p className="help-text">No playlists yet.</p>
      )}
      <ul className="dg-playlist-list">
        {list?.map((p) => (
          <li key={p.id}>
            <div>
              <strong>{p.name}</strong>
              <span className="help-text">
                {p.items.length} {p.items.length === 1 ? "item" : "items"},
                every {p.interval}
              </span>
            </div>
            <button type="button" onClick={() => void start(p, true)}>
              <Play size={16} aria-hidden="true" /> Play in Kiosk Mode
            </button>
            <button type="button" onClick={() => void start(p, false)}>
              Play
            </button>
            {canEdit && (
              <>
                <button type="button" onClick={() => setEditing(p)}>
                  Edit
                </button>
                <button
                  type="button"
                  onClick={() => {
                    if (!confirm(`Delete the playlist ${p.name}?`)) return;
                    api(`${base}/${p.id}`, "DELETE")
                      .then(load)
                      .catch((e) => setError(message(e)));
                  }}
                >
                  Delete
                </button>
              </>
            )}
          </li>
        ))}
      </ul>
    </div>
  );
}

function PlaylistForm({
  value,
  onCancel,
  onSaved,
}: {
  value: Playlist;
  onCancel: () => void;
  onSaved: () => void;
}) {
  const [p, setP] = useState(value),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const setItem = (i: number, it: Partial<PlaylistItem>) =>
    setP({
      ...p,
      items: p.items.map((x, j) => (j === i ? { ...x, ...it } : x)),
    });
  const move = (i: number, d: number) => {
    const items = [...p.items];
    const [it] = items.splice(i, 1);
    items.splice(i + d, 0, it);
    setP({ ...p, items });
  };
  return (
    <form
      className="dg-group"
      onSubmit={(e) => {
        e.preventDefault();
        setBusy(true);
        const body = { name: p.name, interval: p.interval, items: p.items };
        (p.id ? api(`${base}/${p.id}`, "PUT", body) : api(base, "POST", body))
          .then(onSaved)
          .catch((e) => setError(message(e)))
          .finally(() => setBusy(false));
      }}
    >
      <div className="dg-form-grid">
        <Field label="Name">
          <input
            required
            maxLength={120}
            value={p.name}
            onChange={(e) => setP({ ...p, name: e.target.value })}
          />
        </Field>
        <Field label="Show Each For" hint="Such as 30s, 5m or 1h">
          <input
            required
            pattern="[1-9][0-9]{0,3}(s|m|h)"
            value={p.interval}
            onChange={(e) => setP({ ...p, interval: e.target.value })}
          />
        </Field>
      </div>
      <ol className="dg-playlist-items">
        {p.items.map((it, i) => (
          <li key={i}>
            <Field label={`Item ${i + 1}`}>
              <select
                value={it.type}
                onChange={(e) =>
                  setItem(i, { type: e.target.value as PlaylistItem["type"] })
                }
              >
                <option value="dashboard_by_tag">Dashboards with tag</option>
                <option value="dashboard_by_uid">Dashboard by uid</option>
              </select>
            </Field>
            <Field
              label={it.type === "dashboard_by_tag" ? "Tag" : "Dashboard uid"}
            >
              <input
                required
                value={it.value}
                onChange={(e) => setItem(i, { value: e.target.value })}
              />
            </Field>
            <button
              type="button"
              disabled={i === 0}
              aria-label={`Move item ${i + 1} up`}
              onClick={() => move(i, -1)}
            >
              Up
            </button>
            <button
              type="button"
              disabled={i === p.items.length - 1}
              aria-label={`Move item ${i + 1} down`}
              onClick={() => move(i, 1)}
            >
              Down
            </button>
            <button
              type="button"
              disabled={p.items.length === 1}
              aria-label={`Remove item ${i + 1}`}
              onClick={() =>
                setP({ ...p, items: p.items.filter((_, j) => j !== i) })
              }
            >
              Remove
            </button>
          </li>
        ))}
      </ol>
      {p.items.length < 100 && (
        <button
          type="button"
          onClick={() =>
            setP({
              ...p,
              items: [...p.items, { type: "dashboard_by_tag", value: "" }],
            })
          }
        >
          Add Item
        </button>
      )}
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
      <div className="dg-actions">
        <button type="button" onClick={onCancel}>
          Cancel
        </button>
        <button type="submit" className="primary" disabled={busy}>
          {busy ? "Saving…" : "Save Playlist"}
        </button>
      </div>
    </form>
  );
}

// PlaylistBar plays a playlist from the link (playlist=uid&pi=n): it moves
// to the next dashboard after the interval, with Pause, Previous, Next and
// Stop. Paused it stays put, so auto-advance never traps a reader.
export function PlaylistBar() {
  const [state, setState] = useState(() => playlistOf(hashParams())),
    [play, setPlay] = useState<{ p: Playlist; stops: Stop[] } | null>(null),
    [paused, setPaused] = useState(false),
    [error, setError] = useState("");
  const timer = useRef<number | undefined>(undefined);
  useEffect(() => {
    const follow = () => setState(playlistOf(hashParams()));
    window.addEventListener("hashchange", follow);
    return () => window.removeEventListener("hashchange", follow);
  }, []);
  const uid = state?.uid;
  useEffect(() => {
    if (!uid) return setPlay(null);
    api<{ playlist: Playlist; dashboards: Stop[] }>(
      `${base}/${encodeURIComponent(uid)}/dashboards`,
    )
      .then((r) => setPlay({ p: r.playlist, stops: r.dashboards }))
      .catch((e) => setError(message(e)));
  }, [uid]);
  const go = (step: number) => {
    if (!play || !state) return;
    const i = nextStop(state.index, play.stops.length, step);
    const q = hashParams();
    q.set("pi", String(i));
    location.hash = dashboardHash(play.stops[i].uid, q);
  };
  useEffect(() => {
    window.clearTimeout(timer.current);
    if (!play || paused || play.stops.length < 2) return;
    const ms = Math.max(10_000, durationMs(play.p.interval));
    timer.current = window.setTimeout(() => go(1), ms);
    return () => window.clearTimeout(timer.current);
    // go reads the current link.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [play, paused, state?.index]);
  if (!state) return null;
  const stop = () => {
    const q = hashParams();
    q.delete("playlist");
    q.delete("pi");
    q.delete("kiosk");
    location.hash = dashboardHash(play?.stops[state.index]?.uid ?? "", q);
  };
  const n = play?.stops.length ?? 0;
  return (
    <div
      className="dg-playlist-bar"
      role="region"
      aria-label="Playlist controls"
    >
      <span>
        {play
          ? `${play.p.name}: ${Math.min(state.index + 1, n)} of ${n}${
              paused ? " (paused)" : `, every ${play.p.interval}`
            }`
          : error || "Loading playlist…"}
      </span>
      <button
        type="button"
        aria-label="Previous dashboard"
        onClick={() => go(-1)}
      >
        <SkipBack size={16} aria-hidden="true" />
      </button>
      <button
        type="button"
        aria-pressed={paused}
        onClick={() => setPaused(!paused)}
      >
        {paused ? (
          <Play size={16} aria-hidden="true" />
        ) : (
          <Pause size={16} aria-hidden="true" />
        )}{" "}
        {paused ? "Resume" : "Pause"}
      </button>
      <button type="button" aria-label="Next dashboard" onClick={() => go(1)}>
        <SkipForward size={16} aria-hidden="true" />
      </button>
      <button type="button" onClick={stop}>
        <Square size={16} aria-hidden="true" /> Stop
      </button>
    </div>
  );
}
