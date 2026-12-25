// Query Library (#observe/queries): saved queries you keep and those shared
// with you, to open in Explore, edit, share and delete. Saving happens in
// Explore (Save to Library); the panel editor inserts from here too.
import { useState } from "react";
import { BookMarked, Pencil, Share2, Telescope, Trash2 } from "lucide-react";
import { message, type User } from "../../../lib/api";
import { Empty, ErrorBox } from "../../../components/ui";
import { confirmAction } from "../../../components/ConfirmDialog";
import { Ago, Panel, ResourceHeader } from "../../../components/workspace";
import { LoadingPlaceholder } from "../../../components/Skeleton";
import { HelpTip } from "../../../components/HelpTip";
import { loadSources, openExplore } from "./api";
import { useLoad } from "./common";
import { StarterLinks } from "./starters";
import {
  deleteSavedQuery,
  libraryKeys,
  listSavedQueries,
  queryText,
  SaveQueryDialog,
  ShareDialog,
  type SavedQuery,
} from "./library";

export default function QueryLibrary({ user }: { user: User }) {
  const [q, setQ] = useState("");
  const [owner, setOwner] = useState<"" | "me" | "shared">("");
  const [tag, setTag] = useState("");
  const [editing, setEditing] = useState<SavedQuery | null>(null);
  const [sharing, setSharing] = useState<SavedQuery | null>(null);
  const [error, setError] = useState("");
  const sources = useLoad(loadSources, [], {
    keys: ["api:/observe/datasources"],
  });
  const list = useLoad(
    () => listSavedQueries({ q, owner, tag }),
    [q, owner, tag],
    {
      keys: libraryKeys,
    },
  );
  const name = (uid: string) =>
    sources.data?.find((s) => s.uid === uid)?.name ?? uid;
  const tags = [...new Set((list.data ?? []).flatMap((s) => s.tags))].sort();
  const admin = user.role === "admin";
  return (
    <div className="workspace-page ox-page">
      <ResourceHeader
        crumbs={[{ label: "Observe" }, { label: "Query Library" }]}
        title="Query Library"
        meta={
          admin
            ? "Every saved query; you can change and delete any of them"
            : "Your saved queries and those shared with you"
        }
      />
      <HelpTip doc="observe" className="muted ox-small">
        Save queries from Explore with Save to Library, then open them again,
        share them with people and groups, or insert them into a panel from its
        editor.
      </HelpTip>
      <ErrorBox error={error || list.error} />
      <div
        className="ox-options"
        role="search"
        aria-label="Filter saved queries"
      >
        <label className="ox-wide">
          Search
          <input
            type="search"
            value={q}
            onChange={(e) => setQ(e.target.value)}
            placeholder="Title, description or query text"
          />
        </label>
        <label>
          Show
          <select
            value={owner}
            onChange={(e) => setOwner(e.target.value as typeof owner)}
          >
            <option value="">All I may read</option>
            <option value="me">Saved by me</option>
            <option value="shared">Shared with me</option>
          </select>
        </label>
        <label>
          Tag
          <select value={tag} onChange={(e) => setTag(e.target.value)}>
            <option value="">Any tag</option>
            {tags.map((t) => (
              <option key={t} value={t}>
                {t}
              </option>
            ))}
          </select>
        </label>
      </div>
      {list.loading && !list.data && (
        <LoadingPlaceholder label="Loading saved queries…" />
      )}
      {list.data && list.data.length === 0 && (
        <Empty
          title={
            q || owner || tag ? "No Saved Query Matches" : "No Saved Queries"
          }
        >
          {q || owner || tag
            ? "Change the search or filters."
            : "Write a query in Explore and choose Save to Library."}
        </Empty>
      )}
      {list.data && list.data.length === 0 && !(q || owner || tag) && (
        <StarterLinks sources={sources.data ?? []} />
      )}
      {list.data && list.data.length > 0 && (
        <Panel title="Saved Queries" meta={String(list.data.length)} flush>
          <div
            className="table-scroll"
            tabIndex={0}
            role="region"
            aria-label="Saved queries"
          >
            <table className="ox-table ox-library">
              <thead>
                <tr>
                  <th scope="col">Query</th>
                  <th scope="col">Data Source</th>
                  <th scope="col">Access</th>
                  <th scope="col">Changed</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {list.data.map((s) => (
                  <tr key={s.id}>
                    <th scope="row">
                      <span className="ox-library-title">
                        <BookMarked size={14} aria-hidden="true" /> {s.title}
                      </span>
                      {s.description && (
                        <span className="ox-detail">{s.description}</span>
                      )}
                      {s.queries.slice(0, 3).map((t) => (
                        <code key={t.refId} className="ox-library-query">
                          {t.refId}: {queryText(t)}
                        </code>
                      ))}
                      {s.queries.length > 3 && (
                        <span className="ox-detail">
                          and {s.queries.length - 3} more
                        </span>
                      )}
                      {s.tags.length > 0 && (
                        <span className="ox-library-tags chip-list">
                          {s.tags.map((t) => (
                            <button
                              key={t}
                              type="button"
                              aria-pressed={tag === t}
                              onClick={() => setTag(tag === t ? "" : t)}
                            >
                              {t}
                            </button>
                          ))}
                        </span>
                      )}
                    </th>
                    <td>{name(s.datasourceUid)}</td>
                    <td>
                      {s.mine
                        ? s.shared
                          ? "Yours, shared"
                          : "Yours"
                        : s.canEdit
                          ? "Shared with you: Edit"
                          : "Shared with you: View"}
                    </td>
                    <td>
                      <Ago at={s.updatedAt} />
                    </td>
                    <td>
                      <div className="button-row ox-row-actions">
                        <button
                          type="button"
                          onClick={() =>
                            openExplore({
                              ds: s.datasourceUid,
                              queries: s.queries,
                            })
                          }
                        >
                          <Telescope size={16} aria-hidden="true" /> Open in
                          Explore
                        </button>
                        {s.canEdit && (
                          <button
                            type="button"
                            aria-label={`Edit ${s.title}`}
                            onClick={() => setEditing(s)}
                          >
                            <Pencil size={16} aria-hidden="true" /> Edit
                          </button>
                        )}
                        {(s.mine || admin) && (
                          <button
                            type="button"
                            aria-label={`Share ${s.title}`}
                            onClick={() => setSharing(s)}
                          >
                            <Share2 size={16} aria-hidden="true" /> Share
                          </button>
                        )}
                        {(s.mine || admin) && (
                          <button
                            type="button"
                            aria-label={`Delete ${s.title}`}
                            onClick={async () => {
                              if (
                                await confirmAction({
                                  title: `Delete “${s.title}”?`,
                                  body: s.shared
                                    ? "The people it is shared with lose it too. This cannot be undone."
                                    : "This cannot be undone.",
                                  confirmLabel: "Delete Query",
                                  danger: true,
                                })
                              )
                                deleteSavedQuery(s.id)
                                  .then(() => list.reload())
                                  .catch((e) => setError(message(e)));
                            }}
                          >
                            <Trash2 size={16} aria-hidden="true" /> Delete
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      {editing && (
        <SaveQueryDialog
          ds={{
            uid: editing.datasourceUid,
            kind: editing.datasourceType,
            name: name(editing.datasourceUid),
          }}
          queries={editing.queries}
          existing={editing}
          onClose={() => setEditing(null)}
          onSaved={() => list.reload()}
        />
      )}
      {sharing && (
        <ShareDialog
          query={sharing}
          onClose={() => {
            setSharing(null);
            list.reload();
          }}
        />
      )}
    </div>
  );
}
