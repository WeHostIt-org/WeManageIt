// The query library's shared parts: its API, the Save to Library dialog,
// the picker Explore and the panel editor insert queries from, and the
// sharing dialog. The Query Library page (QueryLibrary.tsx) lists them.
import { useEffect, useMemo, useState } from "react";
import { api, message } from "../../../lib/api";
import { ErrorBox, Field, Modal } from "../../../components/ui";
import { Ago, Status } from "../../../components/workspace";
import { LoadingPlaceholder } from "../../../components/Skeleton";
import { HelpTip } from "../../../components/HelpTip";
import { useLoad } from "./common";
import type { Datasource, Target } from "./api";

export type SavedQuery = {
  id: string;
  title: string;
  description: string;
  datasourceUid: string;
  datasourceType: string;
  queries: Target[];
  tags: string[];
  version: number;
  owner: string;
  mine: boolean;
  canEdit: boolean;
  shared: boolean;
  createdAt: string;
  updatedAt: string;
};

export type SavedQueryShare = { principal: string; canEdit: boolean };

export type SavedQueryInput = Pick<
  SavedQuery,
  | "title"
  | "description"
  | "datasourceUid"
  | "datasourceType"
  | "queries"
  | "tags"
> & { version?: number };

export const libraryKeys = ["api:/observe/queries"];

export function listSavedQueries(p: {
  q?: string;
  datasource?: string;
  tag?: string;
  owner?: "me" | "shared" | "";
}) {
  const s = new URLSearchParams();
  if (p.q) s.set("q", p.q);
  if (p.datasource) s.set("datasource", p.datasource);
  if (p.tag) s.set("tag", p.tag);
  if (p.owner) s.set("owner", p.owner);
  const qs = s.toString();
  return api<SavedQuery[]>("/observe/queries" + (qs ? "?" + qs : ""));
}

export const saveQuery = (q: SavedQueryInput, id?: string) =>
  id
    ? api<SavedQuery>(`/observe/queries/${id}`, "PUT", q)
    : api<SavedQuery>("/observe/queries", "POST", q);

export const deleteSavedQuery = (id: string) =>
  api(`/observe/queries/${id}`, "DELETE");

export const loadShares = (id: string) =>
  api<SavedQueryShare[]>(`/observe/queries/${id}/shares`);

export const saveShares = (id: string, shares: SavedQueryShare[]) =>
  api<SavedQueryShare[]>(`/observe/queries/${id}/shares`, "PUT", { shares });

// queryText is a target's query as one line, for lists.
export function queryText(t: Target): string {
  for (const k of ["expr", "query", "rawSql", "target", "labelSelector"])
    if (typeof t[k] === "string" && t[k]) return t[k] as string;
  if (t.type && t.expression) return `${t.type}: ${t.expression}`;
  return JSON.stringify(t);
}

// cleanTargets keeps what a saved query needs: no hidden runtime fields.
export function cleanTargets(queries: Target[]): Target[] {
  return queries.map((q) => {
    const { cursor: _cursor, ...rest } = q as Target & { cursor?: unknown };
    void _cursor;
    return rest as Target;
  });
}

export function parseTags(s: string): string[] {
  const out: string[] = [];
  for (const t of s.split(",")) {
    const v = t.trim();
    if (v && !out.some((x) => x.toLowerCase() === v.toLowerCase())) out.push(v);
  }
  return out;
}

// SaveQueryDialog saves queries to the library as a new entry, or over one
// you may edit.
export function SaveQueryDialog({
  ds,
  queries,
  existing,
  onClose,
  onSaved,
}: {
  ds: Pick<Datasource, "uid" | "kind" | "name">;
  queries: Target[];
  existing?: SavedQuery;
  onClose: () => void;
  onSaved?: (q: SavedQuery) => void;
}) {
  const [title, setTitle] = useState(
    existing?.title ?? queryText(queries[0] ?? ({} as Target)).slice(0, 80),
  );
  const [description, setDescription] = useState(existing?.description ?? "");
  const [tags, setTags] = useState((existing?.tags ?? []).join(", "));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState<SavedQuery | null>(null);
  const save = async () => {
    setBusy(true);
    setError("");
    try {
      const q = await saveQuery(
        {
          title,
          description,
          datasourceUid: ds.uid,
          datasourceType: ds.kind,
          queries: cleanTargets(queries),
          tags: parseTags(tags),
          version: existing?.version,
        },
        existing?.id,
      );
      setSaved(q);
      onSaved?.(q);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      title={existing ? "Update Saved Query" : "Save to Library"}
      onClose={onClose}
    >
      <ErrorBox error={error} />
      {saved ? (
        <>
          <p role="status">
            <Status tone="good">Saved as “{saved.title}”.</Status>
          </p>
          <div className="button-row">
            <button
              type="button"
              className="primary"
              onClick={() => {
                location.hash = "#observe/queries";
                onClose();
              }}
            >
              Open the Query Library
            </button>
            <button type="button" onClick={onClose}>
              Close
            </button>
          </div>
        </>
      ) : (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void save();
          }}
        >
          <Field label="Title">
            <input
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              required
              maxLength={200}
            />
          </Field>
          <Field label="Description">
            <textarea
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              maxLength={2000}
              rows={3}
            />
          </Field>
          <Field label="Tags">
            <input
              value={tags}
              onChange={(e) => setTags(e.target.value)}
              placeholder="http, errors"
            />
          </Field>
          <p className="help-text">
            {queries.length} {queries.length === 1 ? "query" : "queries"} on{" "}
            {ds.name}. Only you see a saved query until you share it from the
            Query Library.
          </p>
          <div className="button-row">
            <button type="submit" className="primary" disabled={busy}>
              {busy ? "Saving…" : existing ? "Save Changes" : "Save Query"}
            </button>
            <button type="button" onClick={onClose}>
              Cancel
            </button>
          </div>
        </form>
      )}
    </Modal>
  );
}

// LibraryPicker lists the saved queries you may read and hands the chosen
// one to onUse. With ds set it starts filtered to that data source.
export function LibraryPicker({
  sources,
  ds,
  onUse,
  onClose,
  useLabel = "Use Query",
}: {
  sources: Datasource[];
  ds?: string;
  onUse: (q: SavedQuery) => void;
  onClose: () => void;
  useLabel?: string;
}) {
  const [q, setQ] = useState("");
  const [only, setOnly] = useState(!!ds);
  const list = useLoad(
    () => listSavedQueries({ q, datasource: only ? ds : "" }),
    [q, only, ds],
    { keys: libraryKeys },
  );
  const name = (uid: string) => sources.find((s) => s.uid === uid)?.name ?? uid;
  return (
    <Modal title="Query Library" onClose={onClose} wide>
      <div className="ox-options">
        <label>
          Search
          <input
            type="search"
            value={q}
            onChange={(e) => setQ(e.target.value)}
            placeholder="Title, description or query text"
          />
        </label>
        {ds && (
          <label className="check">
            <input
              type="checkbox"
              checked={only}
              onChange={(e) => setOnly(e.target.checked)}
            />
            Only {name(ds)}
          </label>
        )}
      </div>
      <ErrorBox error={list.error} />
      {list.loading && !list.data && (
        <LoadingPlaceholder label="Loading saved queries…" />
      )}
      {list.data && list.data.length === 0 && (
        <p className="muted">
          {q || only
            ? "No saved query matches."
            : "No saved queries yet. Save one from Explore with Save to Library."}
        </p>
      )}
      <ul className="ox-history">
        {(list.data ?? []).map((s) => (
          <li key={s.id}>
            <div>
              <strong>{s.title}</strong>{" "}
              <span className="muted">
                {name(s.datasourceUid)}
                {s.mine ? "" : " · shared with you"} · changed{" "}
                <Ago at={s.updatedAt} />
              </span>
              {s.description && <p className="help-text">{s.description}</p>}
              {s.queries.map((t) => (
                <code key={t.refId}>
                  {t.refId}: {queryText(t)}
                </code>
              ))}
            </div>
            <div className="button-row">
              <button type="button" onClick={() => onUse(s)}>
                {useLabel}
              </button>
            </div>
          </li>
        ))}
      </ul>
    </Modal>
  );
}

type Who = { id: string; name: string };

// ShareDialog sets who else may view or edit a saved query.
export function ShareDialog({
  query,
  onClose,
}: {
  query: SavedQuery;
  onClose: () => void;
}) {
  const [shares, setShares] = useState<SavedQueryShare[] | null>(null);
  const [users, setUsers] = useState<Who[]>([]);
  const [groups, setGroups] = useState<Who[]>([]);
  const [pick, setPick] = useState("");
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    loadShares(query.id)
      .then(setShares)
      .catch((e) => setError(message(e)));
    api<{ id: string; username: string; displayName?: string }[]>("/users")
      .then((u) =>
        setUsers(
          u.map((x) => ({ id: x.id, name: x.displayName || x.username })),
        ),
      )
      .catch(() => setUsers([]));
    api<{ id: string; name: string }[]>("/iam/groups")
      .then((g) => setGroups(g.map((x) => ({ id: x.id, name: x.name }))))
      .catch(() => setGroups([]));
  }, [query.id]);
  const label = useMemo(() => {
    const m = new Map<string, string>();
    for (const u of users) m.set("user:" + u.id, u.name);
    for (const g of groups) m.set("group:" + g.id, `Group ${g.name}`);
    return (p: string) => m.get(p) ?? p;
  }, [users, groups]);
  const taken = new Set((shares ?? []).map((s) => s.principal));
  const save = async (next: SavedQueryShare[]) => {
    setBusy(true);
    setError("");
    try {
      setShares(await saveShares(query.id, next));
      setNote("Sharing saved.");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal title={`Share “${query.title}”`} onClose={onClose} wide>
      <HelpTip doc="observe" className="muted">
        People you share with see the query in their Query Library. View lets
        them run and copy it; Edit also lets them change it. Only you and
        administrators can delete it or change who it is shared with.
      </HelpTip>
      <ErrorBox error={error} />
      <p role="status" className="help-text">
        {note}
      </p>
      {!shares ? (
        <LoadingPlaceholder label="Loading sharing…" />
      ) : (
        <>
          {shares.length === 0 ? (
            <p className="muted">
              Not shared: only you and administrators see it.
            </p>
          ) : (
            <div
              className="table-scroll"
              tabIndex={0}
              role="region"
              aria-label="Shared with"
            >
              <table className="ox-table">
                <thead>
                  <tr>
                    <th scope="col">Shared With</th>
                    <th scope="col">Access</th>
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {shares.map((s) => (
                    <tr key={s.principal}>
                      <th scope="row">{label(s.principal)}</th>
                      <td>
                        <select
                          aria-label={`Access for ${label(s.principal)}`}
                          value={s.canEdit ? "edit" : "view"}
                          disabled={busy}
                          onChange={(e) =>
                            void save(
                              shares.map((x) =>
                                x.principal === s.principal
                                  ? { ...x, canEdit: e.target.value === "edit" }
                                  : x,
                              ),
                            )
                          }
                        >
                          <option value="view">View</option>
                          <option value="edit">Edit</option>
                        </select>
                      </td>
                      <td>
                        <button
                          type="button"
                          disabled={busy}
                          onClick={() =>
                            void save(
                              shares.filter((x) => x.principal !== s.principal),
                            )
                          }
                        >
                          Stop Sharing
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          <form
            className="ox-options"
            onSubmit={(e) => {
              e.preventDefault();
              if (!pick) return;
              void save([...shares, { principal: pick, canEdit: false }]);
              setPick("");
            }}
          >
            <label className="ox-wide">
              Share with
              <select value={pick} onChange={(e) => setPick(e.target.value)}>
                <option value="">Choose a person or group</option>
                <optgroup label="Groups">
                  {groups
                    .filter((g) => !taken.has("group:" + g.id))
                    .map((g) => (
                      <option key={g.id} value={"group:" + g.id}>
                        {g.name}
                      </option>
                    ))}
                </optgroup>
                <optgroup label="People">
                  {users
                    .filter(
                      (u) => !taken.has("user:" + u.id) && u.id !== query.owner,
                    )
                    .map((u) => (
                      <option key={u.id} value={"user:" + u.id}>
                        {u.name}
                      </option>
                    ))}
                </optgroup>
              </select>
            </label>
            <button type="submit" disabled={!pick || busy}>
              Share
            </button>
          </form>
        </>
      )}
      <div className="button-row">
        <button type="button" onClick={onClose}>
          Done
        </button>
      </div>
    </Modal>
  );
}
