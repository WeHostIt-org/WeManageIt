import { Button } from "../../components/Button";
import { PageStar } from "../../components/QuickAccessStar";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type FormEvent,
  type KeyboardEvent,
} from "react";
import {
  ExternalLink,
  LayoutGrid,
  Maximize2,
  PanelsTopLeft,
  Plus,
  RotateCw,
  Rows3,
} from "lucide-react";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Ago } from "../../components/workspace";
import RowMenu from "../../components/RowMenu";
import { api, message, type Environment, type User } from "../../lib/api";
import AddPage, { pageFor } from "./AddPage";
import Boundary from "./Boundary";
import EditPage from "./EditPage";
import Tile, { ContainerStatus, Frame, PageIcon } from "./Tile";
import {
  findApp,
  hostOf,
  lastBoard,
  loadBoards,
  loadPolicy,
  rememberBoard,
  useScans,
  type Board,
  type Item,
  type Policy,
  type ServerScan,
  type WebApp,
} from "./model";
import { HelpTip } from "../../components/HelpTip";

type Suggestion = { app: WebApp; scan: ServerScan; url: string };

// suggestions are running containers' web interfaces that are not on the
// board yet, proxy routes before ports.
function suggestions(scans: ServerScan[] | null, present: Set<string>) {
  const out: Suggestion[] = [];
  for (const scan of scans ?? [])
    for (const app of scan.discovery?.apps ?? []) {
      if (app.state !== "running") continue;
      const link =
        app.urls.find((l) => l.allowed && l.source !== "port") ??
        app.urls.find((l) => l.allowed && l.likely);
      if (link && !present.has(link.url))
        out.push({ app, scan, url: link.url });
    }
  return out.slice(0, 6);
}

function NameDialog({
  title,
  initial,
  action,
  onSave,
  onClose,
}: {
  title: string;
  initial: string;
  action: string;
  onSave: (name: string) => Promise<void>;
  onClose: () => void;
}) {
  const [name, setName] = useState(initial);
  const [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      await onSave(name.trim());
      onClose();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title={title} onClose={onClose}>
      <form onSubmit={submit}>
        <Field label="Board name">
          <input
            autoFocus
            value={name}
            maxLength={60}
            required
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        {error && (
          <p className="wv-inline-error" role="alert">
            {error}
          </p>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            {action}
          </button>
        </div>
      </form>
    </Modal>
  );
}

// TabsView shows one page at a time, with the others a tab away. Pages
// stay loaded once opened, so switching keeps their state.
function TabsView({
  board,
  checks,
  scans,
  onEdit,
  onRemove,
  onOpenContainer,
}: {
  board: Board;
  checks: boolean;
  scans: ServerScan[] | null;
  onEdit: (item: Item) => void;
  onRemove: (item: Item) => void;
  onOpenContainer: (item: Item) => (() => void) | undefined;
}) {
  const [active, setActive] = useState(board.items[0]?.id ?? "");
  const [opened, setOpened] = useState<string[]>([]);
  const [reloads, setReloads] = useState<Record<string, number>>({});
  const stage = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const current =
    board.items.find((i) => i.id === active) ?? board.items[0] ?? null;
  useEffect(() => {
    if (current && !opened.includes(current.id))
      setOpened((o) => [...o, current.id]);
  }, [current?.id]);
  if (!current) return null;
  function keys(e: KeyboardEvent, index: number) {
    const n = board.items.length;
    const next =
      e.key === "ArrowRight"
        ? (index + 1) % n
        : e.key === "ArrowLeft"
          ? (index - 1 + n) % n
          : e.key === "Home"
            ? 0
            : e.key === "End"
              ? n - 1
              : -1;
    if (next < 0) return;
    e.preventDefault();
    setActive(board.items[next].id);
    list.current
      ?.querySelectorAll<HTMLButtonElement>('[role="tab"]')
      [next]?.focus();
  }
  return (
    <div className="wv-tabs">
      <div className="wv-tabs-bar">
        <div
          className="wv-tabs-list"
          role="tablist"
          aria-label={`Pages on ${board.name}`}
          ref={list}
        >
          {board.items.map((item, i) => (
            <button
              key={item.id}
              type="button"
              role="tab"
              id={`wv-tab-${item.id}`}
              aria-selected={item.id === current.id}
              aria-controls="wv-tab-stage"
              tabIndex={item.id === current.id ? 0 : -1}
              onClick={() => setActive(item.id)}
              onKeyDown={(e) => keys(e, i)}
            >
              <PageIcon item={item} size={16} />
              <span>{item.title}</span>
            </button>
          ))}
        </div>
        <div className="wv-tabs-tools">
          <ContainerStatus
            app={findApp(scans, current.source)}
            onOpen={onOpenContainer(current)}
          />
          <button
            type="button"
            className="icon-button"
            aria-label={`Reload ${current.title}`}
            title="Reload"
            onClick={() =>
              setReloads((r) => ({
                ...r,
                [current.id]: (r[current.id] ?? 0) + 1,
              }))
            }
          >
            <RotateCw size={16} aria-hidden="true" />
          </button>
          <a
            className="icon-link"
            href={current.url}
            target="_blank"
            rel="noopener noreferrer"
            aria-label={`Open ${current.title} in a new tab`}
            title="Open in a new tab"
          >
            <ExternalLink size={16} aria-hidden="true" />
          </a>
          <button
            type="button"
            className="icon-button"
            aria-label={`Show ${current.title} full screen`}
            title="Full screen"
            onClick={() =>
              void stage.current?.requestFullscreen().catch(() => {})
            }
          >
            <Maximize2 size={16} aria-hidden="true" />
          </button>
          <RowMenu
            label={current.title}
            actions={[
              { label: "Edit Page…", onSelect: () => onEdit(current) },
              {
                label: "Remove From Board",
                danger: true,
                onSelect: () => onRemove(current),
              },
            ]}
          />
        </div>
      </div>
      <div
        className="wv-tab-stage"
        id="wv-tab-stage"
        role="tabpanel"
        aria-labelledby={`wv-tab-${current.id}`}
        ref={stage}
      >
        {board.items
          .filter((i) => opened.includes(i.id) || i.id === current.id)
          .map((item) => (
            <div
              key={item.id}
              className="wv-frame"
              hidden={item.id !== current.id}
            >
              <Boundary
                label={
                  typeof item.title === "string" && item.title
                    ? item.title
                    : "A page"
                }
                compact
              >
                <Frame
                  item={item}
                  checks={checks}
                  reloads={reloads[item.id] ?? 0}
                />
              </Boundary>
            </div>
          ))}
      </div>
    </div>
  );
}

// Boards is the Web views workspace: a person's boards of embedded pages,
// laid out as a grid of tiles or as tabs.
export default function Boards({
  user,
  environments,
  onOpenContainer,
}: {
  user: User;
  environments: Environment[];
  onOpenContainer: (environmentId: string, container: string) => void;
}) {
  const [boards, setBoards] = useState<Board[] | null>(null);
  const [boardId, setBoardId] = useState(lastBoard());
  const [policy, setPolicy] = useState<Policy | null>(null);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState<"idle" | "saving" | "saved">("idle");
  const [adding, setAdding] = useState(false);
  const [editing, setEditing] = useState<Item | null>(null);
  const [naming, setNaming] = useState<"new" | "rename" | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [dragging, setDragging] = useState("");
  const [quick, setQuick] = useState("");
  const { scans, rescan } = useScans(environments);
  const versions = useRef<Record<string, number>>({});
  const queue = useRef<Promise<void>>(Promise.resolve());
  const admin = user.role === "admin";

  async function load(select?: string) {
    try {
      const list = await loadBoards();
      for (const b of list) versions.current[b.id] = b.version;
      setBoards(list);
      if (select) setBoardId(select);
    } catch (e) {
      setError(message(e));
      setBoards((b) => b ?? []);
    }
  }
  useEffect(() => {
    void load();
    loadPolicy()
      .then(setPolicy)
      .catch(() => setPolicy(null));
  }, []);
  const board = boards?.find((b) => b.id === boardId) ?? boards?.[0] ?? null;
  useEffect(() => {
    if (board) rememberBoard(board.id);
  }, [board?.id]);

  // persist shows a change at once and saves boards one change at a time,
  // each against the version the last save returned.
  function persist(next: Board) {
    setBoards(
      (list) => list?.map((b) => (b.id === next.id ? next : b)) ?? list,
    );
    setSaving("saving");
    const run = queue.current.then(async () => {
      const saved = await api<{ id: string; version: number }>(
        `/web-views/boards/${next.id}`,
        "PUT",
        {
          name: next.name,
          layout: next.layout,
          items: next.items.map(({ blocked: _, ...item }) => item),
          version: versions.current[next.id],
        },
      );
      versions.current[next.id] = saved.version;
      setBoards(
        (list) =>
          list?.map((b) =>
            b.id === next.id
              ? {
                  ...b,
                  version: saved.version,
                  updatedAt: new Date().toISOString(),
                }
              : b,
          ) ?? list,
      );
      setSaving("saved");
    });
    queue.current = run.catch((e) => {
      setError(message(e));
      setSaving("idle");
      void load();
    });
    return run;
  }
  const change = (items: Item[]) => board && persist({ ...board, items });

  async function createBoard(name: string, items: Item[] = []) {
    const created = await api<{ id: string }>("/web-views/boards", "POST", {
      name,
      layout: "grid",
      items,
    });
    await load(created.id);
    return created.id;
  }
  async function addItem(item: Item) {
    if (!board) {
      await createBoard("My Board", [item]);
      return;
    }
    await persist({ ...board, items: [...board.items, item] });
  }
  async function quickAdd(s: Suggestion) {
    setQuick(s.url);
    setError("");
    try {
      await addItem(
        await pageFor(s.url, s.app.name, policy, {
          environmentId: s.scan.environment.id,
          container: s.app.container,
          via: s.app.urls.find((l) => l.url === s.url)!.source,
        }),
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setQuick("");
    }
  }
  function move(from: number, to: number) {
    if (!board || to < 0 || to >= board.items.length || from === to) return;
    const items = [...board.items];
    const [it] = items.splice(from, 1);
    items.splice(to, 0, it);
    void change(items);
  }
  async function moveBoard(delta: number) {
    if (!boards || !board) return;
    const ids = boards.map((b) => b.id);
    const i = ids.indexOf(board.id);
    if (i + delta < 0 || i + delta >= ids.length) return;
    ids.splice(i, 1);
    ids.splice(i + delta, 0, board.id);
    setBoards(ids.map((id) => boards.find((b) => b.id === id)!));
    try {
      await api("/web-views/board-order", "PUT", { ids });
    } catch (e) {
      setError(message(e));
      void load();
    }
  }
  async function removeBoard() {
    if (!board) return;
    try {
      await api(`/web-views/boards/${board.id}`, "DELETE");
      setDeleting(false);
      await load(boards?.find((b) => b.id !== board.id)?.id ?? "");
    } catch (e) {
      setError(message(e));
    }
  }
  const containerOpener = (item: Item) =>
    item.source
      ? () =>
          onOpenContainer(item.source!.environmentId, item.source!.container)
      : undefined;
  const present = useMemo(
    () => new Set(board?.items.map((i) => i.url) ?? []),
    [board],
  );
  const offers = suggestions(scans, present);
  const checks = policy?.probe ?? false;

  if (!boards)
    return (
      <div className="workspace-page wv-page">
        <LoadingPlaceholder label="Loading your boards…" />
      </div>
    );

  const offerList = offers.length > 0 && (
    <div className="wv-offers">
      <h3>Found on Your Servers</h3>
      <ul>
        {offers.map((s) => (
          <li key={s.url}>
            <button
              type="button"
              className="wv-offer"
              disabled={quick !== ""}
              onClick={() => void quickAdd(s)}
            >
              {quick === s.url ? (
                <span className="wv-spinner small" aria-hidden="true" />
              ) : (
                <Plus size={15} aria-hidden="true" />
              )}
              <span>
                <strong>{s.app.name}</strong>
                <small>
                  {hostOf(s.url)} · {s.scan.environment.name}
                </small>
              </span>
            </button>
          </li>
        ))}
      </ul>
    </div>
  );

  return (
    <div className="workspace-page wv-page">
      {boards.length > 0 && (
        <nav className="wv-boards" aria-label="Boards">
          <ul>
            {boards.map((b) => (
              <li key={b.id}>
                <button
                  type="button"
                  aria-current={b.id === board?.id ? "page" : undefined}
                  onClick={() => setBoardId(b.id)}
                >
                  {b.name}
                  <span className="tab-badge">{b.items.length}</span>
                </button>
              </li>
            ))}
            <li>
              <button
                type="button"
                className="wv-new-board"
                onClick={() => setNaming("new")}
              >
                <Plus size={15} aria-hidden="true" />
                New Board
              </button>
            </li>
          </ul>
        </nav>
      )}
      <ErrorBox error={error} />
      {!board ? (
        <section className="wv-welcome" aria-labelledby="wv-welcome">
          <div className="wv-welcome-art" aria-hidden="true">
            <span />
            <span />
            <span />
          </div>
          <div className="wv-welcome-copy">
            <div className="title-with-star">
              <h1 id="wv-welcome">Your Web Apps, Beside Your Servers</h1>
              <PageStar />
            </div>
            <HelpTip doc="webviews">
              Pin the dashboards and admin pages you check every day to a board.
              Each board is yours.
            </HelpTip>
            <div className="wv-welcome-actions">
              <button
                type="button"
                className="primary"
                onClick={() => setNaming("new")}
              >
                <Plus size={16} aria-hidden="true" />
                Create a Board
              </button>
            </div>
            {offerList}
          </div>
        </section>
      ) : (
        <>
          <header className="resource-head wv-head">
            <div className="resource-head-row">
              <div className="resource-identity">
                <div className="resource-title">
                  <h1>{board.name}</h1>
                  <PageStar />
                  <span className="kind-tag">Board</span>
                </div>
                <p className="resource-meta">
                  {board.items.length === 1
                    ? "1 page"
                    : `${board.items.length} pages`}
                  {" · "}
                  <span aria-live="polite">
                    {saving === "saving" ? (
                      "Saving…"
                    ) : (
                      <Ago at={board.updatedAt} prefix="Saved " />
                    )}
                  </span>
                </p>
              </div>
              <div className="resource-actions">
                <div className="wv-segmented" role="group" aria-label="Layout">
                  <button
                    type="button"
                    aria-pressed={board.layout === "grid"}
                    onClick={() => persist({ ...board, layout: "grid" })}
                  >
                    <LayoutGrid size={16} aria-hidden="true" />
                    Grid
                  </button>
                  <button
                    type="button"
                    aria-pressed={board.layout === "tabs"}
                    onClick={() => persist({ ...board, layout: "tabs" })}
                  >
                    <Rows3 size={16} aria-hidden="true" />
                    Tabs
                  </button>
                </div>
                <button
                  type="button"
                  className="primary"
                  onClick={() => setAdding(true)}
                >
                  <Plus size={16} aria-hidden="true" />
                  Add Page
                </button>
                <RowMenu
                  label={board.name}
                  actions={[
                    {
                      label: "Rename Board…",
                      onSelect: () => setNaming("rename"),
                    },
                    {
                      label: "Move Board Earlier",
                      onSelect: () => void moveBoard(-1),
                      disabled: boards[0]?.id === board.id,
                    },
                    {
                      label: "Move Board Later",
                      onSelect: () => void moveBoard(1),
                      disabled: boards[boards.length - 1]?.id === board.id,
                    },
                    {
                      label: "Delete Board…",
                      danger: true,
                      onSelect: () => setDeleting(true),
                    },
                  ]}
                />
              </div>
            </div>
          </header>
          {board.items.length === 0 ? (
            <section className="wv-empty" aria-labelledby="wv-empty">
              <PanelsTopLeft size={28} aria-hidden="true" />
              <h2 id="wv-empty">Nothing on {board.name} yet</h2>
              <p>
                Add a container's web interface, or any page by its address.
              </p>
              <button type="button" onClick={() => setAdding(true)}>
                <Plus size={16} aria-hidden="true" />
                Find a Page
              </button>
              {offerList}
            </section>
          ) : board.layout === "tabs" ? (
            <TabsView
              key={board.id}
              board={board}
              checks={checks}
              scans={scans}
              onEdit={setEditing}
              onRemove={(item) =>
                void change(board.items.filter((i) => i.id !== item.id))
              }
              onOpenContainer={containerOpener}
            />
          ) : (
            <div
              className={"wv-grid" + (dragging ? " is-sorting" : "")}
              role="list"
              aria-label={`Pages on ${board.name}`}
            >
              {board.items.map((item, i) => (
                <div
                  role="listitem"
                  key={item.id}
                  className="wv-cell"
                  style={{ display: "contents" }}
                >
                  <Boundary
                    label={
                      typeof item.title === "string" && item.title
                        ? item.title
                        : "A page"
                    }
                    compact
                  >
                    <Tile
                      item={item}
                      index={i}
                      count={board.items.length}
                      checks={checks}
                      app={findApp(scans, item.source)}
                      dragging={dragging === item.id}
                      onChange={(next) =>
                        void change(
                          board.items.map((x) => (x.id === next.id ? next : x)),
                        )
                      }
                      onEdit={() => setEditing(item)}
                      onRemove={() =>
                        void change(board.items.filter((x) => x.id !== item.id))
                      }
                      onMove={(to) => move(i, to)}
                      onDragStart={() => setDragging(item.id)}
                      onDragEnd={() => setDragging("")}
                      onDrop={() => {
                        const from = board.items.findIndex(
                          (x) => x.id === dragging,
                        );
                        if (from >= 0) move(from, i);
                        setDragging("");
                      }}
                      onOpenContainer={containerOpener(item)}
                    />
                  </Boundary>
                </div>
              ))}
            </div>
          )}
        </>
      )}
      {adding && (
        <AddPage
          boardName={board?.name ?? "My Board"}
          scans={scans}
          rescan={rescan}
          admin={admin}
          policy={policy}
          present={[...present]}
          onAdd={addItem}
          onClose={() => setAdding(false)}
        />
      )}
      {editing && board && (
        <EditPage
          item={editing}
          policy={policy}
          onSave={(next) =>
            persist({
              ...board,
              items: board.items.map((x) => (x.id === next.id ? next : x)),
            })
          }
          onClose={() => setEditing(null)}
        />
      )}
      {naming && (
        <NameDialog
          title={naming === "new" ? "New board" : `Rename ${board?.name}`}
          initial={
            naming === "new"
              ? `Board ${(boards.length ?? 0) + 1}`
              : (board?.name ?? "")
          }
          action={naming === "new" ? "Create board" : "Rename"}
          onSave={async (name) => {
            if (naming === "new") await createBoard(name);
            else if (board) await persist({ ...board, name });
          }}
          onClose={() => setNaming(null)}
        />
      )}
      {deleting && board && (
        <Modal
          title={`Delete ${board.name}?`}
          onClose={() => setDeleting(false)}
        >
          <p>
            {board.items.length === 0
              ? "The board is empty."
              : `Its ${board.items.length === 1 ? "page is" : `${board.items.length} pages are`} removed from WeManageIt.`}{" "}
            The pages themselves and their containers are not touched.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setDeleting(false)}>
              Cancel
            </button>
            <Button
              busyLabel="Deleting…"
              type="button"
              className="danger"
              onClick={() => removeBoard()}
            >
              Delete Board
            </Button>
          </div>
        </Modal>
      )}
    </div>
  );
}
