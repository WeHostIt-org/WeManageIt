// A person's own home page: made from Overview or from the default home
// page, and the administrators' choice of that default.
import { useEffect, useState } from "react";
import { ArrowDown, ArrowUp, LayoutDashboard, Plus, X } from "lucide-react";
import { api, message, type User } from "../../lib/api";
import { Panel } from "../../components/workspace";
import { Field, Modal } from "../../components/ui";
import {
  createDashboard,
  dashboardHash,
  loadDashboards,
  loadHomes,
  loadPreferences,
  saveHomes,
  savePreferences,
  type DashboardSummary,
  type HomeSettings,
  type PreferencesView,
} from "./model";

const plural = (n: number, one: string, many: string) =>
  `${n} ${n === 1 ? one : many}`;

const editLink = (slug: string) =>
  dashboardHash(slug, new URLSearchParams({ edit: "1" }));

/** CustomizeButton makes the page the person's own: it opens the home page
 * they already have for editing, or asks how to start one. It is absent
 * where an administrator chose the home page for everyone. */
export function CustomizeButton({ user }: { user: User }) {
  const [prefs, setPrefs] = useState<PreferencesView | null>(null),
    [making, setMaking] = useState(false),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    let current = true;
    loadPreferences()
      .then((p) => current && setPrefs(p))
      .catch(() => undefined);
    return () => {
      current = false;
    };
  }, []);
  if (!prefs?.ownHome) return null;
  async function start() {
    setBusy(true);
    // A home page they already chose opens for editing.
    const mine = (await loadDashboards().catch(() => [])).find(
      (d) =>
        d.id === prefs!.defaultDashboardId &&
        d.id !== prefs!.home?.dashboardId &&
        d.ownerId === user.id,
    );
    setBusy(false);
    if (mine) location.hash = editLink(mine.slug);
    else setMaking(true);
  }
  return (
    <>
      <button type="button" disabled={busy} onClick={() => void start()}>
        <LayoutDashboard size={17} aria-hidden="true" /> Customize
      </button>
      {making && <MakeHome prefs={prefs} onClose={() => setMaking(false)} />}
    </>
  );
}

function MakeHome({
  prefs,
  onClose,
}: {
  prefs: PreferencesView;
  onClose: () => void;
}) {
  const [from, setFrom] = useState(prefs.home ? "default" : "overview"),
    [first, setFirst] = useState(true),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const choices = [
    ...(prefs.home
      ? [["default", prefs.home.name, "The default your administrator chose"]]
      : []),
    ["overview", "What Overview Shows Now", "Every panel, ready to rearrange"],
    ["blank", "Blank", "Add the widgets you want"],
  ];
  async function make() {
    setBusy(true);
    setError("");
    try {
      const d = await createDashboard({
        name: "My Home",
        ...(from === "default"
          ? { from: prefs.home!.dashboardId }
          : { template: from }),
      });
      await savePreferences({
        defaultDashboardId: d.id,
        startPage: first
          ? "dashboard"
          : prefs.startPage === "dashboard"
            ? "overview"
            : prefs.startPage,
      });
      location.hash = editLink(d.slug);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Make a Home Page of Your Own" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void make();
        }}
      >
        <p>It becomes a dashboard only you see. Overview stays where it is.</p>
        <fieldset className="dg-choices">
          <legend>Start From</legend>
          {choices.map(([key, name, detail]) => (
            <label key={key}>
              <input
                type="radio"
                name="home-from"
                checked={from === key}
                onChange={() => setFrom(key)}
              />
              <span>
                <strong>{name}</strong> · {detail}
              </span>
            </label>
          ))}
        </fieldset>
        <label className="dg-check">
          <input
            type="checkbox"
            checked={first}
            onChange={(e) => setFirst(e.target.checked)}
          />
          Open it after I sign in
        </label>
        {error && (
          <p className="inline-error" role="alert">
            {error}
          </p>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Making…" : "Make My Home Page"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** ResetHome asks before a dashboard goes back to the default. */
export function ResetHome({
  name,
  from,
  onClose,
  onReset,
}: {
  name: string;
  /** The default home page's name; empty is what Overview shows. */
  from: string;
  onClose: () => void;
  onReset: () => Promise<void>;
}) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  return (
    <Modal title={`Reset ${name} to the Default?`} onClose={onClose}>
      <p>
        Its widgets and layout are replaced with{" "}
        {from ? `those of ${from}` : "what Overview shows"}. The version before
        stays in Settings, Versions, where you can restore it.
      </p>
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={busy}
          onClick={() => {
            setBusy(true);
            onReset()
              .then(onClose)
              .catch((e) => {
                setError(message(e));
                setBusy(false);
              });
          }}
        >
          {busy ? "Resetting…" : "Reset to the Default"}
        </button>
      </div>
    </Modal>
  );
}

type Group = { id: string; name: string; everyone?: boolean };

/** DefaultHomes is where administrators choose the home page people have
 * until they make their own. */
export function DefaultHomes({
  dashboards,
  onSaved,
}: {
  dashboards: DashboardSummary[];
  onSaved: () => void;
}) {
  const [saved, setSaved] = useState<HomeSettings | null>(null),
    [draft, setDraft] = useState<HomeSettings | null>(null),
    [groups, setGroups] = useState<Group[]>([]),
    [busy, setBusy] = useState(false),
    [note, setNote] = useState(""),
    [error, setError] = useState("");
  useEffect(() => {
    loadHomes()
      .then((h) => {
        setSaved(h);
        setDraft(h);
      })
      .catch((e) => setError(message(e)));
    api<Group[]>("/iam/groups")
      .then((g) => setGroups(g.filter((x) => !x.everyone)))
      .catch((e) => setError(message(e)));
  }, []);
  if (!draft)
    return (
      <Panel title="Default for Everyone">
        <p className={error ? "inline-error" : "dg-note"}>
          {error || "Loading…"}
        </p>
      </Panel>
    );
  const change = (d: Partial<HomeSettings>) => {
    setDraft({ ...draft, ...d });
    setNote("");
  };
  const row = (i: number, d: Partial<HomeSettings["groups"][number]>) =>
    change({
      groups: draft.groups.map((g, j) => (j === i ? { ...g, ...d } : g)),
    });
  const move = (i: number, to: number) => {
    const next = [...draft.groups];
    next.splice(to, 0, ...next.splice(i, 1));
    change({ groups: next });
  };
  const free = groups.filter(
    (g) => !draft.groups.some((x) => x.groupId === g.id),
  );
  // A dashboard chosen by someone else may not be in this list.
  const options = (id: string, name?: string) => (
    <>
      {id && !dashboards.some((d) => d.id === id) && (
        <option value={id}>{name || "Another dashboard"}</option>
      )}
      {dashboards.map((d) => (
        <option key={d.id} value={d.id}>
          {d.name}
        </option>
      ))}
    </>
  );
  const incomplete = draft.groups.some((g) => !g.groupId || !g.dashboardId);
  const changed = JSON.stringify(draft) !== JSON.stringify(saved);
  return (
    <form
      className="dg-homes"
      onSubmit={(e) => {
        e.preventDefault();
        setBusy(true);
        setError("");
        saveHomes(draft)
          .then((h) => {
            setSaved(h);
            setDraft(h);
            setNote("Default home pages saved");
            onSaved();
          })
          .catch((err) => setError(message(err)))
          .finally(() => setBusy(false));
      }}
    >
      <Panel title="For Everyone">
        <div className="dg-homes-body">
          <Field
            label="Home page"
            hint="People open it after they sign in, until they choose their own. They may view it whatever folder it is in."
          >
            <select
              value={draft.everyone}
              onChange={(e) => change({ everyone: e.target.value })}
            >
              <option value="">Overview, or the Start page if chosen</option>
              {options(draft.everyone, draft.everyoneName)}
            </select>
          </Field>
          <label className="dg-check">
            <input
              type="checkbox"
              checked={draft.ownPages}
              onChange={(e) => change({ ownPages: e.target.checked })}
            />
            People may make a home page of their own
          </label>
        </div>
      </Panel>
      <Panel
        title="For Groups"
        meta="Someone in several groups gets the first one in this list"
        flush
      >
        {draft.groups.length === 0 ? (
          <p className="panel-note">
            No group has a home page of its own: everyone has the one above.
          </p>
        ) : (
          <div
            className="table-scroll"
            tabIndex={0}
            aria-label="Home pages for groups"
          >
            <table>
              <thead>
                <tr>
                  <th scope="col">Group</th>
                  <th scope="col">Home Page</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {draft.groups.map((g, i) => {
                  const named =
                    g.group ??
                    groups.find((x) => x.id === g.groupId)?.name ??
                    "Group";
                  return (
                    <tr key={g.groupId}>
                      <th scope="row">
                        <select
                          aria-label={`Group ${i + 1}`}
                          value={g.groupId}
                          onChange={(e) =>
                            row(i, {
                              groupId: e.target.value,
                              group: undefined,
                              members: undefined,
                            })
                          }
                        >
                          <option value={g.groupId}>{named}</option>
                          {free.map((x) => (
                            <option key={x.id} value={x.id}>
                              {x.name}
                            </option>
                          ))}
                        </select>
                        {g.members !== undefined && (
                          <small className="row-detail">
                            {plural(g.members, "person", "people")}
                          </small>
                        )}
                      </th>
                      <td>
                        <select
                          aria-label={`Home page for ${named}`}
                          value={g.dashboardId}
                          onChange={(e) =>
                            row(i, {
                              dashboardId: e.target.value,
                              dashboard: undefined,
                            })
                          }
                        >
                          <option value="">Choose a dashboard</option>
                          {options(g.dashboardId, g.dashboard)}
                        </select>
                      </td>
                      <td>
                        <div className="dg-homes-actions">
                          <button
                            type="button"
                            aria-label={`Move ${named} up`}
                            disabled={i === 0}
                            onClick={() => move(i, i - 1)}
                          >
                            <ArrowUp size={16} aria-hidden="true" />
                          </button>
                          <button
                            type="button"
                            aria-label={`Move ${named} down`}
                            disabled={i === draft.groups.length - 1}
                            onClick={() => move(i, i + 1)}
                          >
                            <ArrowDown size={16} aria-hidden="true" />
                          </button>
                          <button
                            type="button"
                            aria-label={`Remove ${named}`}
                            onClick={() =>
                              change({
                                groups: draft.groups.filter((_, j) => j !== i),
                              })
                            }
                          >
                            <X size={16} aria-hidden="true" />
                          </button>
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
        <p className="panel-note">
          <button
            type="button"
            disabled={!free.length}
            onClick={() =>
              change({
                groups: [
                  ...draft.groups,
                  { groupId: free[0].id, dashboardId: "" },
                ],
              })
            }
          >
            <Plus size={16} aria-hidden="true" /> Add a Group
          </button>
          {!groups.length && " There are no groups yet."}
        </p>
      </Panel>
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
      <div className="form-actions">
        <span role="status">{note}</span>
        <button
          type="button"
          disabled={!changed || busy}
          onClick={() => setDraft(saved)}
        >
          Discard
        </button>
        <button
          type="submit"
          className="primary"
          disabled={!changed || incomplete || busy}
        >
          {busy ? "Saving…" : "Save"}
        </button>
      </div>
    </form>
  );
}
