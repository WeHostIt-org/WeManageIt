import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useMemo, useState, type FormEvent } from "react";
import { AppWindow, Check, House, Search, X } from "lucide-react";
import { OpenView } from "../../lib/pagewidth";
import { api, message } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import Inspector from "./Inspector";
import { CellLine, CellStack } from "../../components/StackedCell";
import { joinShown } from "../../lib/stackedCells";
import {
  kinds,
  roles,
  stateTone,
  when,
  type Folder,
  type Invitation,
  type Item,
  type ItemKind,
  type SearchResult,
  type Workspace,
  roleLabel,
} from "./shared";
import { HelpTip } from "../../components/HelpTip";

export function WorkspaceTitle({
  workspace,
  title,
  description,
  action,
  helpDoc = "workspaces",
}: {
  workspace: Workspace;
  title?: string;
  description?: string;
  action?: React.ReactNode;
  helpDoc?: string;
}) {
  return (
    <SectionTitle
      helpDoc={helpDoc}
      eyebrow={"AUTOMATION · " + workspace.name.toUpperCase()}
      title={title ?? workspace.name}
      description={
        description ??
        (workspace.description ||
          "Actions, Procedures and Schedules organized together.")
      }
      action={
        action ?? (
          <span className="workspace-role">
            <i
              className={"ws-dot " + (workspace.color || "none")}
              aria-hidden
            />
            {workspace.name} · {roles[workspace.role]}
          </span>
        )
      }
    />
  );
}

// Invitations lists the signed-in account's pending invitations.
export function Invitations({
  invitations,
  onAnswered,
}: {
  invitations: Invitation[];
  onAnswered: (workspaceId: string, accepted: boolean) => void;
}) {
  const [error, setError] = useState("");
  if (invitations.length === 0) return null;
  return (
    <section className="panel invitations" aria-label="Invitations">
      <h3>Invitations</h3>
      <ErrorBox error={error} />
      <ul className="plain-list">
        {invitations.map((i) => (
          <li key={i.id}>
            <span>
              <strong>{i.workspace}</strong> as{" "}
              {roleLabel(i.role).toLowerCase()}, from {i.invitedBy}. Expires{" "}
              {when(i.expiresAt)}.
            </span>
            <span className="button-row">
              {(["accept", "decline"] as const).map((answer) => (
                <button
                  key={answer}
                  className={answer === "accept" ? "primary" : ""}
                  onClick={() =>
                    void api(`/invitations/${i.id}/${answer}`, "POST")
                      .then(() =>
                        onAnswered(i.workspaceId, answer === "accept"),
                      )
                      .catch((e) => setError(message(e)))
                  }
                >
                  {answer === "accept" ? <Check size={16} /> : <X size={16} />}
                  {answer === "accept" ? "Accept" : "Decline"}
                </button>
              ))}
            </span>
          </li>
        ))}
      </ul>
    </section>
  );
}

/** recentFailures are the items whose last run failed, latest first. */
export const recentFailures = (items: Item[]) =>
  items
    .filter((i) => i.lastRun?.state === "failed")
    .sort((a, b) => Date.parse(b.lastRun!.at) - Date.parse(a.lastRun!.at));

// Whether Recent Failures is open is kept in this browser.
const failuresKey = "wmi.automation.failures";
function keptOpen() {
  try {
    return localStorage.getItem(failuresKey) !== "closed";
  } catch {
    return true;
  }
}
function keepOpen(open: boolean) {
  try {
    localStorage.setItem(failuresKey, open ? "open" : "closed");
  } catch {
    /* Then it opens again next time. */
  }
}

// WorkspaceHome is a workspace's home: recent failures, content search and
// every item in a filterable table, opening into a details inspector.
export default function WorkspaceHome({
  workspace,
  workspaces,
  invitations,
  folder: initialFolder,
  onAnswered,
  onChanged,
  onEdit,
}: {
  workspace: Workspace | null;
  workspaces: Workspace[];
  invitations: Invitation[];
  folder?: string;
  onAnswered: (workspaceId: string, accepted: boolean) => void;
  onChanged: () => void;
  onEdit: (item: Item) => void;
}) {
  const [items, setItems] = useState<Item[] | null>(null),
    [folders, setFolders] = useState<Folder[]>([]),
    [error, setError] = useState(""),
    [kind, setKind] = useState<ItemKind | "">(""),
    [folder, setFolder] = useState(initialFolder ?? ""),
    [tag, setTag] = useState(""),
    [text, setText] = useState(""),
    [selected, setSelected] = useState(""),
    [query, setQuery] = useState(""),
    [everywhere, setEverywhere] = useState(false),
    [results, setResults] = useState<SearchResult[] | null>(null),
    [failuresOpen, setFailuresOpen] = useState(keptOpen);
  const id = workspace?.id;
  async function load() {
    if (!id) return;
    try {
      const [i, f] = await Promise.all([
        api<Item[]>(`/workspaces/${id}/items`),
        api<Folder[]>(`/workspaces/${id}/folders`),
      ]);
      setItems(i);
      setFolders(f);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setItems(null);
    setResults(null);
    setSelected("");
    void load();
  }, [id]);
  useEffect(() => setFolder(initialFolder ?? ""), [initialFolder]);
  const tags = useMemo(
    () => [...new Set((items ?? []).flatMap((i) => i.tags))].sort(),
    [items],
  );
  const shown = (items ?? []).filter(
    (i) =>
      (!kind || i.kind === kind) &&
      (!folder ||
        (folder === "none" ? i.folderId === null : i.folderId === folder)) &&
      (!tag || i.tags.includes(tag)) &&
      (!text ||
        (i.name + "\n" + i.description)
          .toLowerCase()
          .includes(text.toLowerCase())),
  );
  const failures = recentFailures(items ?? []);
  async function search(e: FormEvent) {
    e.preventDefault();
    if (!id || query.trim().length < 2) return;
    try {
      setResults(
        await api<SearchResult[]>(
          `/workspaces/search?q=${encodeURIComponent(query.trim())}` +
            (everywhere ? "" : `&workspace=${id}`),
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  const item = items?.find((i) => i.id === selected);
  // The app the workspace opens with: people who only use the workspace
  // start in it, the others get a link to it.
  const [start, setStart] = useState<{ name: string; path: string } | null>(
      null,
    ),
    [startClosed, setStartClosed] = useState("");
  useEffect(() => {
    setStart(null);
    if (!id) return;
    let current = true;
    api<{ name: string; path: string; deployed: boolean } | null>(
      "/apps/default?workspace=" + id,
    )
      .then((a) => current && setStart(a?.deployed ? a : null))
      .catch(() => undefined);
    return () => {
      current = false;
    };
  }, [id]);
  if (
    workspace &&
    start &&
    startClosed !== workspace.id &&
    ["viewer", "operator"].includes(workspace.role) &&
    !initialFolder &&
    !invitations.length
  )
    return (
      <div className="workspace-start">
        <OpenView name="Workspace home/App" />
        <header>
          <h1>{start.name}</h1>
          <button type="button" onClick={() => setStartClosed(workspace.id)}>
            <House size={16} aria-hidden="true" /> Automation Home
          </button>
        </header>
        <iframe
          title={start.name}
          src={`/apps/${encodeURIComponent(start.path)}?bare=1`}
        />
      </div>
    );
  if (!workspace)
    return (
      <>
        <SectionTitle
          helpDoc="workspaces"
          eyebrow="AUTOMATION"
          title="Workspaces"
          description="Workspaces organize Actions, Procedures and Schedules with their own members."
        />
        <Invitations invitations={invitations} onAnswered={onAnswered} />
        <Empty title="You Are Not a Member of a Workspace">
          An administrator or workspace admin can invite you.
        </Empty>
      </>
    );
  return (
    <>
      <WorkspaceTitle workspace={workspace} title="Automation Home" />
      {start && (
        <p className="workspace-start-link">
          <AppWindow size={16} aria-hidden="true" />{" "}
          {["viewer", "operator"].includes(workspace.role) ? (
            <button type="button" onClick={() => setStartClosed("")}>
              Back to {start.name}
            </button>
          ) : (
            <span>
              People who use this workspace start in{" "}
              <a href={"/apps/" + start.path} target="_blank" rel="noreferrer">
                {start.name}
              </a>
              .
            </span>
          )}
        </p>
      )}
      <Invitations invitations={invitations} onAnswered={onAnswered} />
      <ErrorBox error={error} />
      <form className="workspace-search" onSubmit={search} role="search">
        <Field label="Search Content">
          <input
            type="search"
            value={query}
            placeholder="Names, scripts, definitions, tags…"
            onChange={(e) => {
              setQuery(e.target.value);
              if (!e.target.value) setResults(null);
            }}
          />
        </Field>
        {workspaces.length > 1 && (
          <label className="check">
            <input
              type="checkbox"
              checked={everywhere}
              onChange={(e) => setEverywhere(e.target.checked)}
            />
            All my workspaces
          </label>
        )}
        <button disabled={query.trim().length < 2}>
          <Search size={16} />
          Search
        </button>
      </form>
      {results && (
        <section className="panel" aria-label="Search results">
          <h3>
            {results.length === 0
              ? "No Content Matches"
              : `${results.length} Item${results.length === 1 ? "" : "s"} Match`}
          </h3>
          <ul className="search-hits">
            {results.map((r) => (
              <li key={r.kind + r.id}>
                <button
                  className="text-button"
                  disabled={r.workspaceId !== workspace.id}
                  onClick={() => setSelected(r.id)}
                >
                  {kinds[r.kind]}: <strong>{r.name}</strong>
                </button>{" "}
                {r.workspaceId !== workspace.id && (
                  <small className="muted">in {r.workspace}</small>
                )}
                {r.matches.map((m, i) => (
                  <div key={i} className="search-hit">
                    <small className="muted">
                      {m.field}
                      {m.line ? ` line ${m.line}` : ""}
                    </small>
                    <code>{m.snippet}</code>
                  </div>
                ))}
              </li>
            ))}
          </ul>
        </section>
      )}
      {failures.length > 0 && (
        <details
          className="panel recent-failures"
          open={failuresOpen}
          onToggle={(e) => {
            setFailuresOpen(e.currentTarget.open);
            keepOpen(e.currentTarget.open);
          }}
        >
          <summary>
            <h3>Recent Failures</h3>
            <span className="tab-badge">{failures.length}</span>
          </summary>
          {/* A long list scrolls in its own box, which the keyboard
              reaches, so the items stay in view below. */}
          <ul
            className="plain-list"
            tabIndex={failures.length > 5 ? 0 : undefined}
            aria-label="Recent failures"
          >
            {failures.map((f) => (
              <li key={f.id}>
                <button
                  className="text-button"
                  onClick={() => setSelected(f.id)}
                >
                  {kinds[f.kind]}: {f.name}
                </button>{" "}
                <small className="muted">
                  failed {when(f.lastRun!.at)} · {f.lastRun!.actor}
                </small>
              </li>
            ))}
          </ul>
        </details>
      )}
      <div className="toolbar workspace-filters" aria-label="Filters">
        <Field label="Type">
          <select
            value={kind}
            onChange={(e) => setKind(e.target.value as ItemKind | "")}
          >
            <option value="">All types</option>
            <option value="action">Actions</option>
            <option value="flow">Flows</option>
            <option value="app">Apps</option>
            <option value="procedure">Procedures</option>
            <option value="schedule">Schedules</option>
          </select>
        </Field>
        <Field label="Folder">
          <select value={folder} onChange={(e) => setFolder(e.target.value)}>
            <option value="">All folders</option>
            <option value="none">No folder</option>
            {folders.map((f) => (
              <option key={f.id} value={f.id}>
                {f.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Tag">
          <select value={tag} onChange={(e) => setTag(e.target.value)}>
            <option value="">All tags</option>
            {tags.map((t) => (
              <option key={t}>{t}</option>
            ))}
          </select>
        </Field>
        <Field label="Filter">
          <input
            value={text}
            placeholder="Name or description"
            onChange={(e) => setText(e.target.value)}
          />
        </Field>
      </div>
      {items === null ? (
        !error && <LoadingPlaceholder label="Loading…" />
      ) : items.length === 0 ? (
        <Empty title="This Workspace Is Empty">
          <HelpTip as="span" doc="workspaces">
            {workspace.role === "owner"
              ? "Create items while this workspace is selected, or move items here."
              : "Administrators add Actions, Procedures and Schedules to it."}
          </HelpTip>
        </Empty>
      ) : shown.length === 0 ? (
        <p className="muted">No items match these filters.</p>
      ) : (
        <TableWrap>
          <table aria-label="All items">
            <thead>
              <tr>
                <th>Name</th>
                <th>Tags</th>
                <th>Last Run</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((i) => (
                <tr key={i.kind + i.id}>
                  <td>
                    <CellStack
                      primary={
                        <button
                          className="text-button"
                          onClick={() => setSelected(i.id)}
                        >
                          <strong>{i.name}</strong>
                        </button>
                      }
                      lines={[
                        {
                          label: "Type and folder",
                          value: joinShown([kinds[i.kind], i.folder]),
                        },
                        {
                          label: "Description",
                          value: i.description || i.detail,
                          truncate: true,
                        },
                      ]}
                    />
                  </td>
                  <td>
                    {i.tags.map((t) => (
                      <Badge key={t}>#{t}</Badge>
                    ))}
                  </td>
                  <td>
                    <span className="cell-stack">
                      {i.lastRun ? (
                        <Badge tone={stateTone(i.lastRun.state)}>
                          {i.lastRun.state}
                        </Badge>
                      ) : (
                        <span className="muted">never</span>
                      )}
                      <CellLine label="">Modified {when(i.updatedAt)}</CellLine>
                    </span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {item && (
        <Inspector
          workspace={workspace}
          workspaces={workspaces}
          item={item}
          folders={folders}
          onClose={() => setSelected("")}
          onChanged={() => {
            void load();
            onChanged();
          }}
          onEdit={onEdit}
        />
      )}
    </>
  );
}
