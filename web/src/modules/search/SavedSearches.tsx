// SavedSearches is the search page's saved-search dropdown: use one, save
// the current query, rename, share with a group or workspace the person
// belongs to, pin to the palette's empty state, and delete. Results are
// always evaluated as the viewer, but the query's text is shared.
import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { Bookmark, ChevronDown, Pin, PinOff, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { confirmAction } from "../../components/ConfirmDialog";
import type { SavedSearch, SavedSearchList } from "../../lib/search";

type Audience = { key: string; label: string };

export default function SavedSearches({
  query,
  scope,
  onUse,
}: {
  query: string;
  // all, entities, records or logs: what the current tab searches.
  scope: string;
  onUse: (q: string) => void;
}) {
  const [open, setOpen] = useState(false),
    [items, setItems] = useState<SavedSearch[]>([]),
    [audiences, setAudiences] = useState<Audience[]>([]),
    [editing, setEditing] = useState<SavedSearch | "new" | null>(null),
    [name, setName] = useState(""),
    [shared, setShared] = useState<string[]>([]),
    [error, setError] = useState(""),
    [notice, setNotice] = useState("");
  const panel = useRef<HTMLDivElement>(null),
    button = useRef<HTMLButtonElement>(null),
    id = useId();
  async function load() {
    try {
      setItems((await api<SavedSearchList>("/search/saved")).items);
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    if (!open) return;
    void load();
    // Share with the groups and workspaces the person belongs to; the
    // server checks membership again.
    void Promise.all([
      api<{ id: string; name: string }[]>("/workspaces").catch(() => []),
      api<{ id: string; name: string }[]>("/iam/groups").catch(() => []),
    ]).then(([ws, gs]) =>
      setAudiences([
        ...gs.map((g) => ({ key: "group:" + g.id, label: "Group " + g.name })),
        ...ws.map((w) => ({
          key: "workspace:" + w.id,
          label: "Workspace " + w.name,
        })),
      ]),
    );
  }, [open]);
  // Esc or a click elsewhere closes the dropdown.
  useEffect(() => {
    if (!open) return;
    const away = (e: MouseEvent) => {
      if (
        !panel.current?.contains(e.target as Node) &&
        !button.current?.contains(e.target as Node)
      )
        setOpen(false);
    };
    document.addEventListener("mousedown", away);
    return () => document.removeEventListener("mousedown", away);
  }, [open]);
  async function save(e: FormEvent) {
    e.preventDefault();
    setError("");
    try {
      if (editing === "new")
        await api("/search/saved", "POST", {
          name,
          query,
          scope,
          sharedWith: shared,
          pinned: false,
        });
      else if (editing)
        await api("/search/saved/" + editing.id, "PUT", {
          name,
          query: editing.query,
          scope: editing.scope,
          sharedWith: shared,
          pinned: editing.pinned,
          version: editing.version,
        });
      setNotice(editing === "new" ? "Saved." : "Updated.");
      setEditing(null);
      await load();
    } catch (err) {
      setError(message(err));
      // A version conflict means it changed elsewhere: show the new one.
      void load();
    }
  }
  async function pin(s: SavedSearch) {
    try {
      await api("/search/saved/" + s.id, "PUT", {
        name: s.name,
        query: s.query,
        scope: s.scope,
        sharedWith: s.sharedWith,
        pinned: !s.pinned,
        version: s.version,
      });
      setNotice(
        s.pinned ? "Unpinned from the palette." : "Pinned to the palette.",
      );
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function remove(s: SavedSearch) {
    if (
      !(await confirmAction({
        title: `Delete Saved Search “${s.name}”?`,
        confirmLabel: "Delete Saved Search",
        danger: true,
      }))
    )
      return;
    try {
      await api("/search/saved/" + s.id, "DELETE");
      setNotice("Deleted.");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <div className="saved-searches">
      <button
        ref={button}
        type="button"
        aria-expanded={open}
        aria-controls={id}
        onClick={() => setOpen(!open)}
        onKeyDown={(e) => e.key === "Escape" && setOpen(false)}
      >
        <Bookmark size={16} aria-hidden="true" />
        Saved Searches
        <ChevronDown size={16} aria-hidden="true" />
      </button>
      {open && (
        <div
          className="saved-panel"
          id={id}
          ref={panel}
          role="region"
          aria-label="Saved searches"
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              setOpen(false);
              button.current?.focus();
            }
          }}
        >
          {error && (
            <div className="error" role="alert">
              {error}
            </div>
          )}
          <p className="sr-only" role="status">
            {notice}
          </p>
          {editing ? (
            <form onSubmit={save} className="saved-form">
              <label>
                Name
                <input
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  required
                  maxLength={120}
                  autoFocus
                />
              </label>
              <code className="saved-query">
                {editing === "new" ? query : editing.query}
              </code>
              <fieldset>
                <legend>Share with</legend>
                {audiences.length === 0 && (
                  <p className="muted small">
                    You are not in any group or workspace to share with.
                  </p>
                )}
                {audiences.map((a) => (
                  <label className="check" key={a.key}>
                    <input
                      type="checkbox"
                      checked={shared.includes(a.key)}
                      onChange={(e) =>
                        setShared(
                          e.target.checked
                            ? [...shared, a.key]
                            : shared.filter((k) => k !== a.key),
                        )
                      }
                    />
                    {a.label}
                  </label>
                ))}
              </fieldset>
              {shared.length > 0 && (
                <p className="notice">
                  People you share with see this query's text.
                </p>
              )}
              <div className="button-row">
                <button type="button" onClick={() => setEditing(null)}>
                  Cancel
                </button>
                <button className="primary">Save</button>
              </div>
            </form>
          ) : (
            <>
              <button
                type="button"
                className="primary"
                disabled={!query.trim()}
                onClick={() => {
                  setEditing("new");
                  setName("");
                  setShared([]);
                }}
              >
                Save This Search
              </button>
              {items.length === 0 ? (
                <p className="muted small">No saved searches yet.</p>
              ) : (
                <ul className="saved-list">
                  {items.map((s) => (
                    <li key={s.id}>
                      <button
                        type="button"
                        className="saved-use"
                        onClick={() => {
                          setOpen(false);
                          onUse(s.query);
                        }}
                      >
                        <strong>{s.name}</strong>
                        <small>
                          <code>{s.query}</code>
                          {!s.mine && " · Shared with you"}
                          {s.mine && s.sharedWith.length > 0 && " · Shared"}
                        </small>
                      </button>
                      {s.mine && (
                        <span className="saved-actions">
                          <button
                            type="button"
                            className="icon-button"
                            aria-pressed={s.pinned}
                            aria-label={
                              (s.pinned ? "Unpin " : "Pin ") +
                              s.name +
                              " in the palette"
                            }
                            title={
                              s.pinned
                                ? "Unpin from the palette"
                                : "Pin to the palette"
                            }
                            onClick={() => void pin(s)}
                          >
                            {s.pinned ? (
                              <PinOff size={16} />
                            ) : (
                              <Pin size={16} />
                            )}
                          </button>
                          <button
                            type="button"
                            onClick={() => {
                              setEditing(s);
                              setName(s.name);
                              setShared(s.sharedWith);
                            }}
                          >
                            Rename or Share
                          </button>
                          <button
                            type="button"
                            className="icon-button"
                            aria-label={"Delete " + s.name}
                            title="Delete"
                            onClick={() => void remove(s)}
                          >
                            <Trash2 size={16} />
                          </button>
                        </span>
                      )}
                    </li>
                  ))}
                </ul>
              )}
            </>
          )}
        </div>
      )}
    </div>
  );
}
