import {
  lazy,
  Suspense,
  useEffect,
  useMemo,
  useState,
  type FormEvent,
} from "react";
import {
  ExternalLink,
  FolderPlus,
  KeyRound,
  Monitor,
  Plus,
  RotateCcw,
  Search,
  ShieldCheck,
  Star,
  X,
} from "lucide-react";
import { api, message, type TerminalRequest } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import RowMenu from "../../components/RowMenu";
import AccessAsk from "./AccessAsk";
import { confirmAction } from "../../components/ConfirmDialog";
import { usePrincipals } from "../kubernetes/Namespaces";
import type { ConnectionState } from "../terminals/TerminalView";
import {
  allTags,
  filterConnections,
  folderTree,
  grantAccess,
  jumpNote,
  handOff,
  launchHash,
  launchRequest,
  linkedConnection,
  loadAccess,
  loadCatalogue,
  parseTags,
  protocolLabel,
  protocols,
  removeConnection,
  removeFolder,
  revokeAccess,
  saveConnection,
  saveFolder,
  serversFolder,
  setFavourite,
  takeHandoff,
  wakeConnection,
  targetText,
  forwardCommand,
  service,
  type Catalogue,
  type AccessRight,
  type CertificateCheck,
  type ConnectAccess,
  type JumpState,
  type Protocol,
  type RemoteConnection,
  type RemoteFolder,
  type View,
} from "./api";
import {
  Approval,
  OpenButton,
  Reachability,
  identityText,
  openBlock,
  serverBlock,
} from "./facts";
import "./remote.css";

const TerminalView = lazy(() => import("../terminals/TerminalView"));
const GraphicalView = lazy(() => import("./GraphicalView"));
const FilesView = lazy(() => import("./FilesView"));
const GatewaySettings = lazy(() => import("./GatewaySettings"));

/** graphical says whether a connection opens a desktop (RDP or VNC
 * through the graphical gateway) rather than a terminal. */
const graphical = (c: RemoteConnection) =>
  c.protocol === "rdp" || c.protocol === "vnc";

// The most terminals the split view shows at once.
const maxPanes = 4;

type Pane = {
  terminal: string;
  name: string;
  target: string;
  attempt: number;
  state: ConnectionState;
  detail?: string;
  // recorded: the session is recorded; the pane says so.
  recorded?: boolean;
  // graphical: a desktop, shown once in this tab.
  graphical?: boolean;
  // service: an SFTP files session ("files").
  service?: string;
};

/** RemoteConnections is Remote Access's catalogue and launcher: every
 * agent-managed Server's SSH connection and the saved connections, in
 * folders, with tags and favourites. A launch is a Server terminal on the
 * connection's server, so Core applies the person's Terminal permission,
 * the server's restrictions, step-up and Connect access. */
export default function RemoteConnections({
  admin,
  onOpenInTerminals,
}: {
  admin: boolean;
  onOpenInTerminals: (request: TerminalRequest) => void;
}) {
  const [cat, setCat] = useState<Catalogue | null>(null),
    [error, setError] = useState(""),
    [view, setView] = useState<View>("all"),
    [query, setQuery] = useState(""),
    [tag, setTag] = useState(""),
    [panes, setPanes] = useState<Pane[]>([]),
    [editing, setEditing] = useState<RemoteConnection | "new" | null>(null),
    [folderEdit, setFolderEdit] = useState<RemoteFolder | "new" | null>(null),
    [access, setAccess] = useState(false),
    [gateway, setGateway] = useState(false),
    [highlight, setHighlight] = useState(""),
    [asking, setAsking] = useState<{
      connection: RemoteConnection;
      breakGlass: boolean;
    } | null>(null),
    [notice, setNotice] = useState(""),
    [forwarding, setForwarding] = useState<RemoteConnection | null>(null);
  async function load() {
    try {
      const c = await loadCatalogue();
      setCat(c);
      setError("");
      return c;
    } catch (e) {
      setError(message(e));
      return null;
    }
  }
  useEffect(() => {
    void load().then((c) => {
      const link = linkedConnection(location.hash);
      if (!c || !link.id) return;
      const found = c.connections.find((x) => x.id === link.id);
      if (!found) {
        setError("That connection is not in your catalogue.");
        return;
      }
      setHighlight(found.id);
      if (!link.open) return;
      // Started directly only from this app's own Open in New Tab; a link
      // from anywhere else shows the target and asks first.
      const direct = takeHandoff(link.handoff, found.id);
      history.replaceState(
        null,
        "",
        "#Remote%20connections?connection=" + encodeURIComponent(found.id),
      );
      if (direct) {
        void launch(found);
        return;
      }
      void confirmAction({
        title: `Open \u201c${found.name}\u201d?`,
        body: `This opens a terminal on ${targetText(found)}. The link that brought you here asks to open it; continue only if you expected that.`,
        confirmLabel: "Open Connection",
      }).then((ok) => {
        if (ok) void launch(found);
      });
    });
  }, []);
  // Reachability and approvals change while the page is open.
  useEffect(() => {
    const timer = setInterval(() => {
      if (document.visibilityState !== "visible") return;
      loadCatalogue().then(setCat, () => {});
    }, 30_000);
    return () => clearInterval(timer);
  }, []);
  const manage = !!cat?.manage;
  const shown = useMemo(
    () => (cat ? filterConnections(cat, view, query, tag) : []),
    [cat, view, query, tag],
  );
  const tags = useMemo(() => (cat ? allTags(cat) : []), [cat]);
  const tree = useMemo(() => (cat ? folderTree(cat.folders) : []), [cat]);
  const servers = useMemo(
    () =>
      (cat?.connections ?? [])
        .filter((c) => c.source === "inventory")
        .map((c) => ({
          id: c.environmentId,
          name: c.environment,
          jump: c.jump,
        })),
    [cat],
  );

  async function launch(c: RemoteConnection) {
    const blocked = openBlock(c);
    if (blocked) {
      setError(blocked);
      return;
    }
    // A browser cannot listen for a program to connect to: a port forward
    // runs from the CLI (or the desktop app) on the person's computer.
    if (service(c.protocol) === "forward") {
      setForwarding(c);
      return;
    }
    if (panes.length >= maxPanes) {
      setError(
        `The split view shows up to ${maxPanes} terminals. Close one first.`,
      );
      return;
    }
    try {
      const t = await api<{
        id: string;
        name: string;
        recorded?: boolean;
        graphical?: string;
        service?: string;
      }>(
        "/terminals",
        "POST",
        graphical(c)
          ? {
              ...launchRequest(c),
              // The desktop's size: Core keeps it within its limits.
              width: Math.max(640, Math.min(window.innerWidth - 64, 3840)),
              height: Math.max(480, Math.min(window.innerHeight - 220, 2160)),
            }
          : launchRequest(c),
      );
      setPanes((list) => [
        ...list,
        {
          terminal: t.id,
          name: t.name,
          target: targetText(c),
          attempt: 0,
          state: "connecting",
          recorded: t.recorded,
          graphical: !!t.graphical,
          service: t.service,
        },
      ]);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  async function star(c: RemoteConnection) {
    try {
      await setFavourite(c.id, !c.favourite);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function endSession(p: Pane) {
    const ok = await confirmAction({
      title: "End " + p.name,
      body: "This hangs up the shell for everyone attached. Programs started from it receive a hangup signal.",
      confirmLabel: "End Session",
      danger: true,
    });
    if (!ok) return;
    try {
      await api("/terminals/" + encodeURIComponent(p.terminal), "DELETE");
      setPanes((list) => list.filter((x) => x.terminal !== p.terminal));
    } catch (e) {
      setError(message(e));
    }
  }
  async function wake(c: RemoteConnection) {
    try {
      const res = await wakeConnection(c.id);
      setNotice(
        "Wake-on-LAN packet sent for " + c.name + " on " + res.sent.join(", "),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  async function remove(c: RemoteConnection) {
    const ok = await confirmAction({
      title: "Remove " + c.name,
      body: "This removes the connection from the catalogue, with its Connect access and favourites. Nothing changes on the host.",
      confirmLabel: "Remove Connection",
      danger: true,
    });
    if (!ok) return;
    try {
      await removeConnection(c.id);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  const folderName = (id?: string) =>
    cat?.folders.find((f) => f.id === id)?.name ?? "";
  const currentFolder =
    view !== "all" && view !== "favourites"
      ? cat?.folders.find((f) => f.id === view)
      : undefined;

  return (
    <section className="remote-page">
      <SectionTitle
        helpDoc="remote-access"
        eyebrow="REMOTE ACCESS"
        title="Remote Connections"
        description="Your Servers and the hosts you reach through them. A connection opens as a terminal with your own access, and every launch is recorded in the audit trail."
        action={
          manage ? (
            <div className="toolbar">
              <button onClick={() => setAccess(true)}>
                <ShieldCheck size={16} />
                Connect Access
              </button>
              {admin && (
                <button onClick={() => setGateway(true)}>
                  <Monitor size={16} />
                  Graphical Gateway
                </button>
              )}
              <button onClick={() => setFolderEdit("new")}>
                <FolderPlus size={16} />
                New Folder
              </button>
              <button className="primary" onClick={() => setEditing("new")}>
                <Plus size={18} />
                New Connection
              </button>
            </div>
          ) : undefined
        }
      />
      <ErrorBox error={error} />
      {notice && (
        <p className="remote-notice" role="status">
          {notice}
        </p>
      )}
      {cat === null ? (
        !error && <p className="muted">Loading connections…</p>
      ) : (
        <div className="remote-layout">
          <nav className="actions-list remote-folders" aria-label="Folders">
            {(
              [
                ["all", "All Connections", cat.connections.length],
                [
                  "favourites",
                  "Favourites",
                  cat.connections.filter((c) => c.favourite).length,
                ],
              ] as [View, string, number][]
            ).map(([id, label, n]) => (
              <button
                key={id}
                className={view === id ? "active" : ""}
                aria-current={view === id ? "true" : undefined}
                onClick={() => setView(id)}
              >
                <strong>{label}</strong>
                <small>
                  {n} {n === 1 ? "connection" : "connections"}
                </small>
              </button>
            ))}
            {tree.map(({ folder, depth }) => (
              <button
                key={folder.id}
                className={view === folder.id ? "active" : ""}
                aria-current={view === folder.id ? "true" : undefined}
                style={{ paddingInlineStart: 14 + depth * 16 }}
                onClick={() => setView(folder.id)}
              >
                <strong>{folder.name}</strong>
                <small>
                  {folder.automatic
                    ? "Every agent-managed Server"
                    : (() => {
                        const n = cat.connections.filter(
                          (c) => c.folderId === folder.id,
                        ).length;
                        return `${n} ${n === 1 ? "connection" : "connections"}`;
                      })()}
                </small>
              </button>
            ))}
          </nav>
          <div className="remote-main">
            <div className="remote-filters" role="search">
              <label className="remote-search">
                <Search size={16} aria-hidden="true" />
                <span className="sr-only">Search Connections</span>
                <input
                  type="search"
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                  placeholder="Search by name, Server, host or tag"
                />
              </label>
              {tags.length > 0 && (
                <label>
                  <span className="sr-only">Tag</span>
                  <select value={tag} onChange={(e) => setTag(e.target.value)}>
                    <option value="">All Tags</option>
                    {tags.map((t) => (
                      <option key={t} value={t}>
                        {t}
                      </option>
                    ))}
                  </select>
                </label>
              )}
              {manage && currentFolder && !currentFolder.automatic && (
                <button onClick={() => setFolderEdit(currentFolder)}>
                  Edit Folder
                </button>
              )}
            </div>
            {shown.length === 0 ? (
              <Empty
                title={
                  cat.connections.length === 0
                    ? "No Connections Yet"
                    : "No Matching Connections"
                }
                action={
                  query || tag ? (
                    <button
                      onClick={() => {
                        setQuery("");
                        setTag("");
                      }}
                    >
                      Clear Filters
                    </button>
                  ) : manage && cat.connections.length === 0 ? (
                    <button
                      className="primary"
                      onClick={() => setEditing("new")}
                    >
                      <Plus size={16} />
                      New Connection
                    </button>
                  ) : undefined
                }
              >
                {cat.connections.length > 0
                  ? "Nothing here matches the folder, search or tag."
                  : manage
                    ? "Enrol a Server with an agent to get its SSH connection, or save a connection to a host a Server can reach."
                    : "An administrator gives you Connect access to connections on Servers you can already open terminals on."}
              </Empty>
            ) : (
              <TableWrap label="Connections">
                <table className="remote-table">
                  <thead>
                    <tr>
                      <th scope="col">
                        <span className="sr-only">Favourite</span>
                      </th>
                      <th scope="col">Name</th>
                      <th scope="col">Protocol</th>
                      <th scope="col">Target</th>
                      <th scope="col">
                        <span className="sr-only">Actions</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {shown.map((c) => (
                      <tr
                        key={c.id}
                        className={c.id === highlight ? "highlight" : ""}
                      >
                        <td>
                          <button
                            className="icon-button remote-star"
                            aria-pressed={c.favourite}
                            aria-label={
                              c.favourite
                                ? `Remove ${c.name} from Favourites`
                                : `Add ${c.name} to Favourites`
                            }
                            title={
                              c.favourite
                                ? "Remove from Favourites"
                                : "Add to Favourites"
                            }
                            onClick={() => void star(c)}
                          >
                            <Star
                              size={18}
                              fill={c.favourite ? "currentColor" : "none"}
                              aria-hidden="true"
                            />
                          </button>
                        </td>
                        <td>
                          <strong className="remote-name">{c.name}</strong>
                          <small className="remote-sub">
                            {c.source === "inventory"
                              ? "Automatic"
                              : folderName(c.folderId) || "No folder"}
                            {c.description ? " · " + c.description : ""}
                          </small>
                          {c.tags.length > 0 && (
                            <span className="remote-tags">
                              {c.tags.map((t) => (
                                <Badge key={t} tone="neutral">
                                  {t}
                                </Badge>
                              ))}
                            </span>
                          )}
                        </td>
                        <td>
                          <Badge tone="neutral">
                            {protocolLabel(c.protocol)}
                          </Badge>
                        </td>
                        <td className="remote-target">
                          <span>{targetText(c)}</span>
                          <Reachability connection={c} />
                          <small className="remote-sub">
                            {identityText(c)}
                          </small>
                          {openBlock(c) && (
                            <small
                              className="remote-sub"
                              id={"remote-block-" + c.id}
                            >
                              {openBlock(c)}
                            </small>
                          )}
                          {c.host && jumpNote(c.environment, c.jump) && (
                            <small className="remote-sub remote-warning">
                              {jumpNote(c.environment, c.jump)}
                            </small>
                          )}
                        </td>
                        <td className="remote-actions">
                          <div className="remote-actions-row">
                            <small className="remote-approval">
                              <Approval connection={c} />
                            </small>
                            {c.launchable && c.access !== "request" && (
                              <OpenButton
                                connection={c}
                                blockId={"remote-block-" + c.id}
                                onOpen={() => void launch(c)}
                              />
                            )}
                            {c.access === "request" && c.canRequest && (
                              <button
                                onClick={() =>
                                  setAsking({
                                    connection: c,
                                    breakGlass: false,
                                  })
                                }
                                aria-label={"Request Access to " + c.name}
                              >
                                <KeyRound size={16} aria-hidden="true" />
                                Request Access
                              </button>
                            )}
                            <RowMenu
                              label={"More actions for " + c.name}
                              actions={[
                                ...(c.canBreakGlass && !c.breakGlassActive
                                  ? [
                                      {
                                        label: "Break Glass",
                                        danger: true,
                                        onSelect: () =>
                                          setAsking({
                                            connection: c,
                                            breakGlass: true,
                                          }),
                                      },
                                    ]
                                  : []),
                                {
                                  label: "Open in New Tab",
                                  disabled: !!openBlock(c),
                                  reason: openBlock(c),
                                  onSelect: () =>
                                    window.open(
                                      launchHash(c.id, handOff(c.id)),
                                      "_blank",
                                      "noopener",
                                    ),
                                },
                                ...(admin
                                  ? [
                                      {
                                        label: "Open in Terminals",
                                        disabled:
                                          !!openBlock(c) ||
                                          graphical(c) ||
                                          !!service(c.protocol),
                                        reason:
                                          graphical(c) || service(c.protocol)
                                            ? "Opens here only"
                                            : openBlock(c),
                                        onSelect: () =>
                                          onOpenInTerminals(launchRequest(c)),
                                      },
                                    ]
                                  : []),
                                ...(c.wakeMac
                                  ? [
                                      {
                                        label: "Wake Host",
                                        disabled:
                                          c.access !== "open" ||
                                          !!serverBlock(c),
                                        reason: c.accessNote || serverBlock(c),
                                        onSelect: () => void wake(c),
                                      },
                                    ]
                                  : []),
                                ...(manage && c.source === "saved"
                                  ? [
                                      {
                                        label: "Edit Connection",
                                        onSelect: () => setEditing(c),
                                      },
                                      {
                                        label: "Remove Connection",
                                        danger: true,
                                        onSelect: () => void remove(c),
                                      },
                                    ]
                                  : []),
                              ]}
                            />
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            )}
          </div>
        </div>
      )}
      {panes.length > 0 && (
        <section className="remote-split" aria-label="Split view">
          {panes.map((p) => (
            <div className="panel terminal-panel remote-pane" key={p.terminal}>
              <div className="terminal-toolbar">
                <div>
                  <strong>{p.name}</strong>
                  <small>{p.target}</small>
                </div>
                {p.recorded && <Badge tone="warn">Recorded</Badge>}
                <span className="terminal-status" role="status">
                  {p.state === "connected" && "Connected"}
                  {p.state === "connecting" && "Connecting…"}
                  {p.state === "ended" && "Session ended"}
                  {p.state === "closed" &&
                    !p.graphical &&
                    (p.detail || "Disconnected")}
                </span>
                {p.state === "closed" && !p.graphical && (
                  <button
                    onClick={() =>
                      setPanes((list) =>
                        list.map((x) =>
                          x.terminal === p.terminal
                            ? { ...x, attempt: x.attempt + 1 }
                            : x,
                        ),
                      )
                    }
                  >
                    <RotateCcw size={16} />
                    Reconnect
                  </button>
                )}
                {p.graphical ? (
                  p.state !== "connected" && (
                    <button
                      onClick={() =>
                        setPanes((list) =>
                          list.filter((x) => x.terminal !== p.terminal),
                        )
                      }
                      aria-label={"Close " + p.name}
                    >
                      <X size={16} aria-hidden="true" />
                      Close
                    </button>
                  )
                ) : (
                  <button
                    onClick={() =>
                      setPanes((list) =>
                        list.filter((x) => x.terminal !== p.terminal),
                      )
                    }
                    aria-label={"Detach from " + p.name}
                  >
                    <ExternalLink size={16} aria-hidden="true" />
                    Detach
                  </button>
                )}
                <button className="danger" onClick={() => void endSession(p)}>
                  <X size={16} />
                  End Session
                </button>
              </div>
              <Suspense
                fallback={
                  <div className="terminal-host loading">Loading terminal…</div>
                }
              >
                {p.service === "files" ? (
                  <FilesView
                    id={p.terminal}
                    name={p.name}
                    onState={(state, detail) =>
                      setPanes((list) =>
                        list.map((x) =>
                          x.terminal === p.terminal
                            ? { ...x, state, detail }
                            : x,
                        ),
                      )
                    }
                  />
                ) : p.graphical ? (
                  <GraphicalView
                    id={p.terminal}
                    name={p.name}
                    onState={(state, detail) =>
                      setPanes((list) =>
                        list.map((x) =>
                          x.terminal === p.terminal
                            ? { ...x, state, detail }
                            : x,
                        ),
                      )
                    }
                  />
                ) : (
                  <TerminalView
                    id={p.terminal}
                    attempt={p.attempt}
                    onState={(state, detail) =>
                      setPanes((list) =>
                        list.map((x) =>
                          x.terminal === p.terminal
                            ? { ...x, state, detail }
                            : x,
                        ),
                      )
                    }
                  />
                )}
              </Suspense>
            </div>
          ))}
          <p className="help-text terminal-hint">
            Detach leaves the session running: administrators find it under
            Terminals. It ends after the idle timeout with nobody attached, or
            when Core restarts.
          </p>
          {panes.some((p) => p.graphical) && (
            <p className="help-text terminal-hint">
              A desktop opens in this tab only. Leaving the page or closing the
              tab ends its session; open the connection again to continue.
            </p>
          )}
        </section>
      )}
      {editing && cat && (
        <ConnectionDialog
          connection={editing === "new" ? null : editing}
          folders={cat.folders.filter((f) => !f.automatic)}
          servers={servers}
          defaultFolder={
            currentFolder?.automatic ? "" : (currentFolder?.id ?? "")
          }
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
      {folderEdit && cat && (
        <FolderDialog
          folder={folderEdit === "new" ? null : folderEdit}
          folders={cat.folders.filter((f) => !f.automatic)}
          onClose={() => setFolderEdit(null)}
          onSaved={() => {
            setFolderEdit(null);
            void load();
          }}
          onRemoved={() => {
            setFolderEdit(null);
            setView("all");
            void load();
          }}
        />
      )}
      {access && cat && (
        <AccessDialog cat={cat} onClose={() => setAccess(false)} />
      )}
      {gateway && (
        <Suspense fallback={null}>
          <GatewaySettings onClose={() => setGateway(false)} />
        </Suspense>
      )}
      {forwarding && (
        <ForwardHelp
          connection={forwarding}
          onClose={() => setForwarding(null)}
        />
      )}
      {asking && (
        <AccessAsk
          connection={asking.connection}
          breakGlass={asking.breakGlass}
          onClose={() => setAsking(null)}
          onDone={(text) => {
            setAsking(null);
            setNotice(text);
            void load();
          }}
        />
      )}
    </section>
  );
}

type Workspace = { id: string; name: string; default?: boolean };
type Credential = { id: string; name: string; type: string };

function ConnectionDialog({
  connection,
  folders,
  servers,
  defaultFolder,
  onClose,
  onSaved,
}: {
  connection: RemoteConnection | null;
  folders: RemoteFolder[];
  servers: { id: string; name: string; jump?: JumpState }[];
  defaultFolder: string;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [through, setThrough] = useState<"server" | "desktop" | "host">(
      connection?.host
        ? "host"
        : connection?.protocol === "rdp"
          ? "desktop"
          : "server",
    ),
    [protocol, setProtocol] = useState<Protocol>(connection?.protocol ?? "ssh"),
    [certificate, setCertificate] = useState<CertificateCheck>(
      connection?.certificate || "verify",
    ),
    [workspaces, setWorkspaces] = useState<Workspace[]>([]),
    [workspace, setWorkspace] = useState(connection?.workspace ?? ""),
    [credentials, setCredentials] = useState<Credential[] | null>(null),
    [credential, setCredential] = useState(connection?.credential ?? ""),
    [server, setServer] = useState(
      connection?.environmentId ?? servers[0]?.id ?? "",
    ),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const chosen = servers.find((s) => s.id === server);
  // A desktop (RDP or VNC) signs in with a Remote Desktop Credential,
  // which VNC may go without.
  const desktop = protocol === "rdp" || protocol === "vnc",
    kind = desktop ? "remote_desktop" : "ssh",
    kindLabel = desktop ? "Remote Desktop Credential" : "SSH Credential",
    optional = protocol === "vnc";
  const needsCredential =
    through !== "server" && protocol !== "telnet" && protocol !== "tcp";
  useEffect(() => {
    if (!needsCredential || workspaces.length) return;
    api<Workspace[]>("/workspaces")
      .then((list) => {
        setWorkspaces(list);
        setWorkspace(
          (w) => w || list.find((x) => x.default)?.id || list[0]?.id || "",
        );
      })
      .catch((e) => setError(message(e)));
  }, [needsCredential]);
  useEffect(() => {
    if (!needsCredential || !workspace) return;
    let live = true;
    setCredentials(null);
    api<Credential[]>(
      "/connection-resources?workspaceId=" + encodeURIComponent(workspace),
    )
      .then((list) => {
        if (!live) return;
        const fit = list.filter((c) => c.type === kind);
        setCredentials(fit);
        setCredential((c) =>
          fit.some((x) => x.id === c) ? c : optional ? "" : (fit[0]?.id ?? ""),
        );
      })
      .catch((e) => live && (setCredentials([]), setError(message(e))));
    return () => {
      live = false;
    };
  }, [workspace, needsCredential, kind, optional]);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    setError("");
    const host = through === "host";
    try {
      await saveConnection(
        {
          name: String(f.get("name") || "").trim(),
          folderId: String(f.get("folder") || ""),
          protocol: through === "server" ? "ssh" : protocol,
          environmentId: String(f.get("server") || ""),
          host: host ? String(f.get("host") || "").trim() : "",
          port: through === "server" ? 0 : Number(f.get("port") || 0),
          login:
            through !== "server" ? "" : String(f.get("login") || "").trim(),
          workspace: needsCredential && credential ? workspace : "",
          credential: needsCredential ? credential : "",
          tags: parseTags(String(f.get("tags") || "")),
          description: String(f.get("description") || "").trim(),
          recording: f.get("recording") === "required" ? "required" : "",
          wakeMac: host ? String(f.get("wakeMac") || "").trim() : "",
          ...(through !== "server" && protocol === "rdp"
            ? {
                rdpSecurity: f.get("rdpSecurity") === "tls" ? "tls" : "nla",
                certificate: certificate,
                fingerprints:
                  certificate === "pin" || certificate === "tofu"
                    ? String(f.get("fingerprints") || "")
                        .split(/[\s,]+/)
                        .filter(Boolean)
                    : [],
              }
            : {}),
        },
        connection?.id,
      );
      onSaved();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={connection ? "Edit Connection" : "New Connection"}
      onClose={() => !busy && onClose()}
    >
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            name="name"
            required
            maxLength={80}
            defaultValue={connection?.name}
            placeholder="Orders database"
          />
        </Field>
        <Field label="Folder">
          <select
            name="folder"
            defaultValue={connection?.folderId ?? defaultFolder}
          >
            <option value="">No Folder</option>
            {folders.map((f) => (
              <option key={f.id} value={f.id}>
                {f.name}
              </option>
            ))}
          </select>
        </Field>
        <Field
          label="Server"
          hint={
            servers.length === 0
              ? "No agent-managed Servers yet."
              : "The agent-managed Server the connection opens on, or reaches the host through."
          }
          keepHint={servers.length === 0}
        >
          <select
            name="server"
            required
            value={server}
            onChange={(e) => setServer(e.target.value)}
          >
            {servers.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </Field>
        <fieldset className="terminal-choice">
          <legend>Connect To</legend>
          <label>
            <input
              type="radio"
              name="through"
              checked={through === "server"}
              onChange={() => setThrough("server")}
            />
            The Server Itself
          </label>
          <label>
            <input
              type="radio"
              name="through"
              checked={through === "desktop"}
              onChange={() => {
                setThrough("desktop");
                setProtocol("rdp");
              }}
            />
            The Server&rsquo;s Own Desktop (RDP)
          </label>
          <label>
            <input
              type="radio"
              name="through"
              checked={through === "host"}
              onChange={() => setThrough("host")}
            />
            A Host Through the Server
          </label>
        </fieldset>
        {through === "server" ? (
          <Field
            label="SSH Login"
            hint="Optional. A Unix user to log in as with the step-ca add-on; leave empty for the agent's own shell."
          >
            <input
              name="login"
              maxLength={32}
              defaultValue={connection?.login}
              placeholder="deploy"
              spellCheck={false}
              autoComplete="off"
            />
          </Field>
        ) : (
          <>
            {through === "desktop" && (
              <p className="help-text">
                Opens the Windows computer&rsquo;s own desktop through its
                agent, with no port open to the network. Its agent needs the
                Remote Desktop option, and Windows must allow Remote Desktop
                connections.
              </p>
            )}
            {through === "host" && (
              <>
                <Field label="Protocol">
                  <select
                    value={protocol}
                    onChange={(e) => setProtocol(e.target.value as Protocol)}
                  >
                    {protocols.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.label}
                        {p.id === "telnet" ? " (Catalogue Only)" : ""}
                      </option>
                    ))}
                  </select>
                </Field>
                {protocol === "tcp" && (
                  <p className="help-text">
                    A port forward lets the person who opens it reach this host
                    and port from their own computer, through the CLI or the
                    desktop app. Every forward needs an approved access request,
                    and is refused where recording is required.
                  </p>
                )}
                {protocol === "sftp" && (
                  <p className="help-text">
                    SFTP opens a file browser. Moving files needs File Transfer
                    in an access policy; every transfer is audited with its size
                    and SHA-256.
                  </p>
                )}
                <Field
                  label="Host"
                  hint="A host name or address the Server can reach, without a user or port. The Server's agent must allow Jump Connections."
                  helpDoc="remote-access"
                >
                  <input
                    name="host"
                    required
                    maxLength={253}
                    defaultValue={connection?.host}
                    placeholder="db-01.internal"
                    spellCheck={false}
                    autoComplete="off"
                  />
                </Field>
                {chosen && (
                  <p
                    className={
                      chosen.jump === "allowed" ? "help-text" : "notice"
                    }
                    role="status"
                  >
                    {chosen.jump === "allowed"
                      ? `${chosen.name}'s agent allows jumps. Its jump ports and networks still apply.`
                      : jumpNote(chosen.name, chosen.jump)}
                  </p>
                )}
              </>
            )}
            <Field label="Port">
              <input
                key={protocol}
                name="port"
                type="number"
                min={1}
                max={65535}
                required
                defaultValue={
                  connection && connection.protocol === protocol
                    ? connection.port
                    : protocols.find((p) => p.id === protocol)?.port ||
                      undefined
                }
              />
            </Field>
            {needsCredential && (
              <>
                <Field
                  label="Workspace"
                  hint={`The workspace whose ${kindLabel} signs in.`}
                >
                  <select
                    value={workspace}
                    onChange={(e) => setWorkspace(e.target.value)}
                    required={!optional}
                  >
                    {!workspace && <option value="">Choose a Workspace</option>}
                    {workspaces.map((w) => (
                      <option key={w.id} value={w.id}>
                        {w.name}
                      </option>
                    ))}
                  </select>
                </Field>
                <Field
                  label={kindLabel}
                  keepHint={credentials?.length === 0}
                  hint={
                    credentials && credentials.length === 0
                      ? `No ${kindLabel}s in this workspace yet. Add one under Connections, Credentials.`
                      : desktop
                        ? "Signs in to the desktop. Core gives it to the graphical gateway only, never to the browser; its allowed hosts apply, and each person launching needs use access to it."
                        : "Logs in as its user. Its allowed hosts and pinned host keys apply, and each person launching needs use access to it."
                  }
                >
                  <select
                    value={credential}
                    onChange={(e) => setCredential(e.target.value)}
                    required={!optional}
                    disabled={!credentials?.length && !optional}
                  >
                    {optional && <option value="">No Credential</option>}
                    {credentials === null ? (
                      <option value="">Loading…</option>
                    ) : credentials.length === 0 ? (
                      !optional && <option value="">No {kindLabel}s</option>
                    ) : (
                      credentials.map((c) => (
                        <option key={c.id} value={c.id}>
                          {c.name}
                        </option>
                      ))
                    )}
                  </select>
                </Field>
              </>
            )}
          </>
        )}
        <Field label="Tags" hint="Separate tags with commas.">
          <input
            name="tags"
            defaultValue={connection?.tags.join(", ")}
            placeholder="prod, eu"
          />
        </Field>
        <Field label="Description">
          <input
            name="description"
            maxLength={500}
            defaultValue={connection?.description}
          />
        </Field>
        {through === "host" && (
          <Field
            label="Wake-On-LAN MAC Address"
            hint="Optional. Wake Host sends a magic packet for this network card through the server's agent, which needs Jump Connections and the host on the same network."
          >
            <input
              name="wakeMac"
              spellCheck={false}
              autoComplete="off"
              placeholder="00:11:22:aa:bb:cc"
              defaultValue={connection?.wakeMac ?? ""}
            />
          </Field>
        )}
        {through !== "server" && protocol === "rdp" && (
          <>
            <Field
              label="RDP Security"
              hint="NLA checks the Credential before the desktop shows anything. TLS Only shows the desktop's sign-in screen first; use it only for desktops without NLA."
            >
              <select
                name="rdpSecurity"
                defaultValue={connection?.rdpSecurity || "nla"}
              >
                <option value="nla">NLA</option>
                <option value="tls">TLS Only</option>
              </select>
            </Field>
            <Field
              label="Desktop Certificate"
              hint="Verify accepts only a certificate guacd trusts for the relay address, which few desktops have: most need Pin or Trust On First Use. Ignore is audited for every session."
            >
              <select
                value={certificate}
                onChange={(e) =>
                  setCertificate(e.target.value as CertificateCheck)
                }
              >
                <option value="verify">Verify</option>
                <option value="pin">Pin Fingerprints</option>
                <option value="tofu">Trust on First Use, Then Pin</option>
                <option value="ignore">Ignore (Not Checked)</option>
              </select>
            </Field>
            {(certificate === "pin" || certificate === "tofu") && (
              <Field
                label="Fingerprints"
                hint="SHA-256 fingerprints of the desktop's certificate, separated by commas. With Trust On First Use, Core fills this in from the first session."
              >
                <input
                  name="fingerprints"
                  spellCheck={false}
                  autoComplete="off"
                  defaultValue={connection?.fingerprints?.join(", ") ?? ""}
                />
              </Field>
            )}
          </>
        )}
        <Field
          label="Recording"
          hint="Always Record records every session of this connection, even when recording is off, and people cannot skip it. A session that cannot be recorded does not start."
        >
          <select name="recording" defaultValue={connection?.recording ?? ""}>
            <option value="">Follow Recording Settings</option>
            <option value="required">Always Record</option>
          </select>
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {connection ? "Save Connection" : "Create Connection"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function FolderDialog({
  folder,
  folders,
  onClose,
  onSaved,
  onRemoved,
}: {
  folder: RemoteFolder | null;
  folders: RemoteFolder[];
  onClose: () => void;
  onSaved: () => void;
  onRemoved: () => void;
}) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    setError("");
    try {
      await saveFolder(
        {
          name: String(f.get("name") || "").trim(),
          parentId: String(f.get("parent") || ""),
        },
        folder?.id,
      );
      onSaved();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function remove() {
    if (!folder) return;
    setBusy(true);
    setError("");
    try {
      await removeFolder(folder.id);
      onRemoved();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={folder ? "Edit Folder" : "New Folder"}
      onClose={() => !busy && onClose()}
    >
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            name="name"
            required
            maxLength={80}
            defaultValue={folder?.name}
            placeholder="Production"
          />
        </Field>
        <Field label="Inside">
          <select name="parent" defaultValue={folder?.parentId ?? ""}>
            <option value="">Top Level</option>
            {folders
              .filter((f) => f.id !== folder?.id)
              .map((f) => (
                <option key={f.id} value={f.id}>
                  {f.name}
                </option>
              ))}
          </select>
        </Field>
        <div className="form-actions">
          {folder && (
            <button
              type="button"
              className="danger"
              onClick={() => void remove()}
              disabled={busy}
            >
              Remove Folder
            </button>
          )}
          <button type="button" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {folder ? "Save Folder" : "Create Folder"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function AccessDialog({
  cat,
  onClose,
}: {
  cat: Catalogue;
  onClose: () => void;
}) {
  const principals = usePrincipals();
  const [list, setList] = useState<ConnectAccess[] | null>(null),
    [scope, setScope] = useState<"folder" | "connection">("folder"),
    [right, setRight] = useState<AccessRight>("connect"),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function load() {
    try {
      setList(await loadAccess());
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    setError("");
    try {
      await grantAccess({
        scope,
        scopeId: String(f.get("target") || ""),
        principal: String(f.get("principal") || ""),
        right,
      });
      await load();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function revoke(a: ConnectAccess) {
    setError("");
    try {
      await revokeAccess(a.id);
      await load();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title="Connect Access" onClose={onClose} wide>
      <p className="help-text">
        Connect access lets people launch connections. It never grants more than
        they have: they also need the Terminal permission on the connection's
        Server. Administrators launch every connection.
      </p>
      <p className="help-text">
        Watch access is separate: it lets people watch live sessions of the
        connections and replay their recordings, read only. Connect access does
        not include it, and Watch access does not let anyone launch.
      </p>
      <ErrorBox error={error} />
      {list === null ? (
        <p className="muted">Loading…</p>
      ) : list.length === 0 ? (
        <p className="muted">Nobody else has Connect access yet.</p>
      ) : (
        <TableWrap label="Connect access">
          <table>
            <thead>
              <tr>
                <th scope="col">Applies To</th>
                <th scope="col">Connections</th>
                <th scope="col">Access</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((a) => (
                <tr key={a.id}>
                  <td>{a.name || a.principal}</td>
                  <td>
                    {a.scope === "folder" ? "Folder " : ""}
                    {a.scopeName || a.scopeId}
                  </td>
                  <td>{a.right === "watch" ? "Watch" : "Connect"}</td>
                  <td>
                    <button
                      className="danger"
                      onClick={() => void revoke(a)}
                      aria-label={`Revoke ${a.name || a.principal}'s ${a.right === "watch" ? "Watch" : "Connect"} access to ${a.scopeName}`}
                    >
                      Revoke
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      <form onSubmit={submit} className="remote-grant">
        <h3>Grant Access</h3>
        <Field label="Applies To">
          <select name="principal" required>
            {principals.groups.length > 0 && (
              <optgroup label="Groups">
                {principals.groups.map((p) => (
                  <option key={p.value} value={p.value}>
                    {p.label}
                  </option>
                ))}
              </optgroup>
            )}
            <optgroup label="People">
              {principals.people.map((p) => (
                <option key={p.value} value={p.value}>
                  {p.label}
                </option>
              ))}
            </optgroup>
          </select>
        </Field>
        <fieldset className="terminal-choice">
          <legend>Access</legend>
          <label>
            <input
              type="radio"
              checked={right === "connect"}
              onChange={() => setRight("connect")}
            />
            Connect
          </label>
          <label>
            <input
              type="radio"
              checked={right === "watch"}
              onChange={() => setRight("watch")}
            />
            Watch Sessions and Recordings
          </label>
        </fieldset>
        <fieldset className="terminal-choice">
          <legend>Grant On</legend>
          <label>
            <input
              type="radio"
              checked={scope === "folder"}
              onChange={() => setScope("folder")}
            />
            A Folder
          </label>
          <label>
            <input
              type="radio"
              checked={scope === "connection"}
              onChange={() => setScope("connection")}
            />
            One Connection
          </label>
        </fieldset>
        <Field
          label={scope === "folder" ? "Folder" : "Connection"}
          hint={
            scope === "folder"
              ? "Covers the folder's connections and the folders below it."
              : undefined
          }
        >
          <select name="target" key={scope} required>
            {scope === "folder"
              ? cat.folders.map((f) => (
                  <option key={f.id} value={f.id}>
                    {f.name}
                    {f.id === serversFolder ? " (Every Server)" : ""}
                  </option>
                ))
              : cat.connections.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name}
                  </option>
                ))}
          </select>
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Done
          </button>
          <button className="primary" disabled={busy}>
            Grant Access
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** ForwardHelp explains how to use a port forward: from the CLI, which
 * listens on the person's own computer, never on a network. */
function ForwardHelp({
  connection,
  onClose,
}: {
  connection: RemoteConnection;
  onClose: () => void;
}) {
  const command = forwardCommand(connection);
  const [copied, setCopied] = useState(false);
  return (
    <Modal title={"Forward " + connection.name} onClose={onClose}>
      <p>
        A port forward carries a program&rsquo;s own connection, such as a
        database client, to {targetText(connection)}. A browser cannot listen
        for that program, so run this on your computer, then point the program
        at the local address it prints:
      </p>
      <code className="remote-forward-command">{command}</code>
      <p className="help-text">
        Only you can use the forward, from your own computer. It lasts while
        your approved access does, its connections are in the session log, and
        what passes through it is not recorded.
      </p>
      <div className="form-actions">
        <button
          type="button"
          onClick={() =>
            void navigator.clipboard
              ?.writeText(command)
              .then(() => setCopied(true))
              .catch(() => setCopied(false))
          }
        >
          {copied ? "Copied" : "Copy Command"}
        </button>
        <button type="button" className="primary" onClick={onClose}>
          Done
        </button>
      </div>
    </Modal>
  );
}
