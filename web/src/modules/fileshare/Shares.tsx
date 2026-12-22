import { LoadingPlaceholder } from "../../components/Skeleton";
// The Shares page of the File Sharing workspace (docs/FILE-SHARING.md):
// the list, the New Share and Edit Share dialog, and a share's detail with
// its Access and Activity tabs, after the approved mockups
// (docs/design/file-sharing/shares.html, share-detail.html, new-share.html).
import { useCallback, useEffect, useMemo, useState } from "react";
import { api, message, type User } from "../../lib/api";
import { useLive } from "../../lib/live";
import {
  Empty,
  ErrorBox,
  Field,
  LiveNotice,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import {
  Ago,
  Breadcrumbs,
  Facts,
  MetricStrip,
  Panel,
  Status,
  Tabs,
  bytes,
} from "../../components/workspace";
import RowMenu from "../../components/RowMenu";
import {
  actionLabel,
  addressProblem,
  anonymousText,
  expiryText,
  levelLabel,
  levels,
  outcomeText,
  outcomeTone,
  parseSize,
  protocolList,
  protocols,
  shareState,
  sharesEmpty,
  sizeText,
  slugOf,
  soon,
  sourceLabels,
  splitList,
  usagePercent,
  validSlug,
  type Grant,
  type Level,
  type Principal,
  type Share,
  type ShareInput,
  type Source,
  type Sources,
  type Summary,
  type Transfer,
  type FileConnection,
  connectionAddress,
  connectionProtocolLabel,
} from "./model";
import { LinksTab, ProtocolsTab } from "./ShareLinks";
import "./fileshare.css";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

type Server = { id: string; name: string; online: boolean; revoked: boolean };

// The share and tab open over the list live after "?" in #Shares?share=…,
// so Back returns to the list.
function readLocation() {
  const q = new URLSearchParams(location.hash.split("?")[1] ?? "");
  return { share: q.get("share") ?? "", tab: q.get("tab") ?? "access" };
}
function writeLocation(share: string, tab = "access", replace = false) {
  const q = new URLSearchParams();
  if (share) q.set("share", share);
  if (share && tab !== "access") q.set("tab", tab);
  const hash = "#Shares" + (share ? "?" + q.toString() : "");
  if (replace) history.replaceState(null, "", hash);
  else history.pushState(null, "", hash);
  dispatchEvent(new Event("wmi-shares-location"));
}

export default function Shares({ user }: { user: User }) {
  const [where, setWhere] = useState(readLocation);
  useEffect(() => {
    const update = () => setWhere(readLocation());
    addEventListener("popstate", update);
    addEventListener("wmi-shares-location", update);
    return () => {
      removeEventListener("popstate", update);
      removeEventListener("wmi-shares-location", update);
    };
  }, []);
  return where.share ? (
    <ShareDetail
      key={where.share}
      id={where.share}
      tab={where.tab}
      user={user}
    />
  ) : (
    <ShareList user={user} />
  );
}

/** useConnections loads the File Connections a gateway share may use, to
 * name a share's connection; empty for people who may not list them. */
function useConnections(when = true) {
  const [list, setList] = useState<FileConnection[] | null>(null);
  useEffect(() => {
    if (!when) return;
    api<FileConnection[]>("/file-connections")
      .then((l) => setList(l.filter((c) => c.source === "connection")))
      .catch(() => setList([]));
  }, [when]);
  return list;
}

/** connectionName names a gateway share's File Connection. */
const connectionName = (s: Share, list: FileConnection[] | null) =>
  s.connection ||
  list?.find((c) => c.id === s.connectionId)?.name ||
  "File Connection";

/** sourceWhere names where a share's files are: its server, or its File
 * Connection for a gateway share. */
const sourceWhere = (s: Share, list: FileConnection[] | null) =>
  s.source === "remote" ? connectionName(s, list) : (s.server ?? "—");

function sourceCell(s: Share, connections: FileConnection[] | null) {
  const where =
    s.source === "volume"
      ? s.volume
      : s.source === "remote"
        ? s.path
        : s.path + (s.mountIdentity ? ` (${s.mountIdentity})` : "");
  return (
    <>
      <span className="fs-kind">{sourceLabels[s.source]}</span>{" "}
      {s.source === "remote" ? connectionName(s, connections) : s.server}
      <span className="fs-sub mono">{where}</span>
    </>
  );
}

function usageCell(s: Share) {
  const pct = usagePercent(s);
  if (s.source === "remote")
    return (
      <>
        Not measured<span className="fs-sub">Remote location</span>
      </>
    );
  return (
    <>
      {bytes(s.usedBytes)}
      {s.quotaBytes ? ` of ${bytes(s.quotaBytes)}` : ""}
      {pct !== null ? (
        <div
          className={pct >= 90 ? "fs-meter warn" : "fs-meter"}
          role="meter"
          aria-label="Quota used"
          aria-valuenow={pct}
          aria-valuemin={0}
          aria-valuemax={100}
        >
          <i style={{ width: pct + "%" }} />
        </div>
      ) : (
        <span className="fs-sub">No quota</span>
      )}
    </>
  );
}

function ShareList({ user }: { user: User }) {
  const [list, setList] = useState<Share[] | null>(null);
  const [summary, setSummary] = useState<Summary | null>(null);
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [source, setSource] = useState("");
  const [state, setState] = useState("active");
  const [creating, setCreating] = useState(false);
  const [manager, setManager] = useState(user.role === "admin");
  const load = useCallback(async () => {
    try {
      setList(
        await api<Share[]>(
          `/file-shares?state=${state}&q=${encodeURIComponent(query)}`,
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
    try {
      setSummary(await api<Summary>("/file-sharing/summary"));
      setManager(true);
    } catch {
      setSummary(null);
    }
  }, [state, query]);
  useEffect(() => {
    void load();
  }, [load]);
  const { stale } = useLive(["api:/file-shares"], load, {
    dirty: () => creating,
  });
  const connections = useConnections(
    !!list?.some((s) => s.source === "remote"),
  );
  const shown = (list ?? []).filter((s) => !source || s.source === source);
  const empty = sharesEmpty(state, !!(query || source), summary?.archived);
  return (
    <>
      <SectionTitle
        eyebrow="FILE SHARING"
        title="Shares"
        keepDescription
        description={
          summary
            ? `${summary.shares} active · ${summary.archived} archived`
            : "Folders, disks and Docker volumes on your servers, shared with the people you choose."
        }
        action={
          manager && (
            <button className="primary" onClick={() => setCreating(true)}>
              New Share
            </button>
          )
        }
      />
      <LiveNotice stale={stale} onReload={load} />
      <ErrorBox error={error} />
      {summary && (
        <MetricStrip
          label="File sharing"
          items={[
            {
              label: "Shares",
              value: summary.shares,
              detail: `${summary.onServers} on servers · ${summary.volumes} volumes · ${summary.gateway} gateway`,
            },
            {
              label: "People With Access",
              value: summary.people,
              detail: `${summary.shareUsers} Share Users · ${summary.users} users`,
            },
            {
              label: "Active Links",
              value: summary.links,
              detail: `${summary.linksExpiringSoon} expire this week`,
            },
            {
              label: "Transferred, 24 Hours",
              value: bytes(summary.bytes24h),
              detail: `${summary.files24h} files · ${summary.refused24h} refused`,
            },
          ]}
        />
      )}
      <Panel title="Shares" flush>
        <div className="toolbar">
          <input
            type="search"
            placeholder="Filter by name, server or path"
            aria-label="Filter shares"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <select
            aria-label="Source"
            value={source}
            onChange={(e) => setSource(e.target.value)}
          >
            <option value="">All Sources</option>
            {(Object.keys(sourceLabels) as Source[]).map((k) => (
              <option key={k} value={k}>
                {k === "remote" ? "Remote (Gateway)" : sourceLabels[k]}
              </option>
            ))}
          </select>
          <select
            aria-label="State"
            value={state}
            onChange={(e) => setState(e.target.value)}
          >
            <option value="active">Active</option>
            <option value="archived">Archived</option>
            <option value="all">All</option>
          </select>
        </div>
        {!list ? (
          <LoadingPlaceholder label="Loading shares…" inset />
        ) : shown.length === 0 ? (
          <Empty
            title={empty.title}
            action={
              query || source || state !== "active" ? (
                <button
                  type="button"
                  onClick={() => {
                    setQuery("");
                    setSource("");
                    setState("active");
                  }}
                >
                  Clear Filters
                </button>
              ) : manager || empty.archived ? (
                <div className="button-row">
                  {manager && (
                    <button type="button" onClick={() => setCreating(true)}>
                      New Share
                    </button>
                  )}
                  {empty.archived && (
                    <button type="button" onClick={() => setState("archived")}>
                      Show Archived Shares
                    </button>
                  )}
                </div>
              ) : undefined
            }
          >
            {manager ? (
              <HelpTip as="span" doc="fileshare">
                A share is a folder, disk or Docker volume on a server, with the
                people who may use it.
              </HelpTip>
            ) : (
              <>
                You manage no shares.{" "}
                <HelpTip as="span" doc="fileshare">
                  You need File sharing management or a Manage grant on a share.
                </HelpTip>
              </>
            )}
          </Empty>
        ) : (
          <TableWrap>
            <table aria-label="Shares">
              <thead>
                <tr>
                  <th>SHARE</th>
                  <th>SOURCE</th>
                  <th>ACCESS</th>
                  <th>PROTOCOLS</th>
                  <th>USAGE</th>
                  <th>STATE</th>
                  <th aria-label="Actions" />
                </tr>
              </thead>
              <tbody>
                {shown.map((s) => {
                  const st = shareState(s);
                  return (
                    <tr key={s.id}>
                      <td>
                        <button
                          type="button"
                          className="link-button"
                          onClick={() => writeLocation(s.id)}
                        >
                          {s.name}
                        </button>
                        <span className="fs-sub mono">/{s.slug}</span>
                      </td>
                      <td>{sourceCell(s, connections)}</td>
                      <td>
                        {s.grants === 1 ? "1 grant" : `${s.grants} grants`}
                        <span className="fs-sub">
                          {s.links ? `${s.links} links` : "No links"}
                          {s.readOnly ? " · Read Only share" : ""}
                        </span>
                      </td>
                      <td>{protocolList(s.protocols)}</td>
                      <td>{usageCell(s)}</td>
                      <td>
                        <Status tone={st.tone}>{st.text}</Status>
                        {!s.writable && s.writesUnavailable && (
                          <span className="fs-sub">{s.writesUnavailable}</span>
                        )}
                      </td>
                      <td>
                        <RowMenu
                          label={`Actions for ${s.name}`}
                          actions={[
                            {
                              label: "Open",
                              onSelect: () => writeLocation(s.id),
                            },
                            {
                              label: "Activity",
                              onSelect: () => writeLocation(s.id, "activity"),
                            },
                            {
                              label: "Browse Files",
                              onSelect: () =>
                                open(
                                  "/files/" + encodeURIComponent(s.slug) + "/",
                                  "_blank",
                                  "noopener",
                                ),
                            },
                          ]}
                        />
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        )}
        {list && (
          <div className="table-footer">
            <span>
              Showing {shown.length.toLocaleString()} of{" "}
              {list.length.toLocaleString()} · Usage measured hourly and
              adjusted by every write through WeManageIt
            </span>
          </div>
        )}
      </Panel>
      {creating && (
        <ShareDialog
          user={user}
          onClose={() => setCreating(false)}
          onSaved={(s) => {
            setCreating(false);
            writeLocation(s.id);
          }}
        />
      )}
    </>
  );
}

/** ShareDialog creates a share, or changes one (its source then stays). */
function ShareDialog({
  user,
  share,
  onClose,
  onSaved,
}: {
  user: User;
  share?: Share;
  onClose: () => void;
  onSaved: (s: Share) => void;
}) {
  const [name, setName] = useState(share?.name ?? "");
  const [slug, setSlug] = useState(share?.slug ?? "");
  const [slugTouched, setSlugTouched] = useState(!!share);
  const [description, setDescription] = useState(share?.description ?? "");
  const [source, setSource] = useState<Source>(share?.source ?? "folder");
  const [servers, setServers] = useState<Server[]>([]);
  const [server, setServer] = useState(share?.environmentId ?? "");
  const [path, setPath] = useState(share?.path ?? "");
  const [volume, setVolume] = useState(share?.volume ?? "");
  const [sources, setSources] = useState<Sources | null>(null);
  const [quota, setQuota] = useState(sizeText(share?.quotaBytes ?? null));
  const [maxFile, setMaxFile] = useState(sizeText(share?.maxFileBytes ?? null));
  const [readOnly, setReadOnly] = useState(share?.readOnly ?? false);
  const [showHidden, setShowHidden] = useState(share?.showHidden ?? false);
  const [allowSystem, setAllowSystem] = useState(share?.allowSystem ?? false);
  const [chosen, setChosen] = useState<string[]>(share?.protocols ?? ["web"]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const remote = source === "remote";
  const connections = useConnections(remote);
  const [connectionId, setConnectionId] = useState("");
  useEffect(() => {
    if (connections && !connections.some((c) => c.id === connectionId))
      setConnectionId(connections[0]?.id ?? "");
  }, [connections, connectionId]);
  useEffect(() => {
    if (share) return;
    api<Server[]>("/agents")
      .then((l) => {
        const usable = l.filter((s) => !s.revoked);
        setServers(usable);
        setServer((v) => v || usable[0]?.id || "");
      })
      .catch((e) => setError(message(e)));
  }, [share]);
  useEffect(() => {
    if (share || !server) return;
    setSources(null);
    api<Sources>(
      `/file-shares/sources?environment=${encodeURIComponent(server)}`,
    )
      .then(setSources)
      .catch((e) => setError(message(e)));
  }, [server, share]);
  const quotaBytes = parseSize(quota),
    maxFileBytes = parseSize(maxFile);
  const problem = !name.trim()
    ? "Enter a name."
    : !validSlug(slug)
      ? "The slug is lowercase letters, digits and dashes."
      : Number.isNaN(quotaBytes) || Number.isNaN(maxFileBytes)
        ? "Write sizes as numbers with a unit, such as 500 GB."
        : !share && remote && !connectionId
          ? "Choose a File Connection."
          : !share && source !== "volume" && !path.startsWith("/")
            ? remote
              ? "Enter the remote folder as a path, such as /outbound."
              : "Enter the folder as an absolute path, such as /srv/exchange."
            : !share && source === "volume" && !volume
              ? "Choose a volume."
              : "";
  async function save(e: React.FormEvent) {
    e.preventDefault();
    if (problem) return setError(problem);
    setBusy(true);
    setError("");
    const input: ShareInput = {
      name: name.trim(),
      slug,
      description: description.trim(),
      readOnly,
      quotaBytes,
      maxFileBytes,
      protocols: chosen,
      showHidden,
      allowSystem,
    };
    try {
      const saved = share
        ? await api<Share>(`/file-shares/${share.id}`, "PUT", {
            ...input,
            version: share.version,
          })
        : await api<Share>(
            "/file-shares",
            "POST",
            remote
              ? { ...input, source, connectionId, path: path.trim() }
              : {
                  ...input,
                  source,
                  environmentId: server,
                  path: source === "volume" ? "" : path.trim(),
                  volume: source === "volume" ? volume : "",
                },
          );
      onSaved(saved);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const chosenServer = servers.find((s) => s.id === server);
  return (
    <Modal title={share ? "Edit Share" : "New Share"} onClose={onClose} wide>
      <form className="fs-form" onSubmit={save}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Name">
            <input
              value={name}
              autoFocus
              maxLength={120}
              onChange={(e) => {
                setName(e.target.value);
                if (!slugTouched) setSlug(slugOf(e.target.value));
              }}
            />
          </Field>
          <Field
            helpDoc="fileshare"
            label="Slug"
            hint={`In paths: /${slug || "slug"} on the File Share page and over protocols.`}
          >
            <input
              className="mono"
              value={slug}
              maxLength={63}
              onChange={(e) => {
                setSlugTouched(true);
                setSlug(e.target.value.toLowerCase());
              }}
            />
          </Field>
        </div>
        <Field label="Description">
          <input
            value={description}
            maxLength={1000}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        {!share ? (
          <fieldset>
            <legend>Source</legend>
            <div className="fs-choices" role="radiogroup" aria-label="Source">
              {(
                [
                  [
                    "folder",
                    "Folder On A Server",
                    "A path on a server with an agent",
                  ],
                  [
                    "mount",
                    "Disk Or Mount",
                    "A whole disk or mount point on a server",
                  ],
                  [
                    "volume",
                    "Docker Volume",
                    "A local volume on a server’s Docker",
                  ],
                  [
                    "remote",
                    "Remote Location",
                    "A File Connection; WeManageIt is the gateway",
                  ],
                ] as [Source, string, string][]
              ).map(([id, label, detail]) => (
                <button
                  key={id}
                  type="button"
                  role="radio"
                  className="fs-choice"
                  aria-checked={source === id}
                  onClick={() => setSource(id)}
                >
                  <strong>{label}</strong>
                  <HelpTip as="small" doc="fileshare">
                    {detail}
                  </HelpTip>
                </button>
              ))}
            </div>
            {remote && (
              <>
                <div className="form-grid">
                  <Field
                    label="File Connection"
                    keepHint
                    hint={
                      connections && connections.length === 0
                        ? "No File Connections yet. Add one under File Sharing → File Connections."
                        : undefined
                    }
                  >
                    <select
                      value={connectionId}
                      disabled={!connections?.length}
                      onChange={(e) => setConnectionId(e.target.value)}
                    >
                      {connections === null ? (
                        <option value="">Loading…</option>
                      ) : connections.length === 0 ? (
                        <option value="">No File Connections</option>
                      ) : (
                        connections.map((c) => (
                          <option key={c.id} value={c.id}>
                            {c.name} ({connectionProtocolLabel(c)} ·{" "}
                            {connectionAddress(c).address})
                          </option>
                        ))
                      )}
                    </select>
                  </Field>
                  <Field
                    helpDoc="fileshare"
                    label="Remote Folder"
                    hint="A folder under the connection’s base folder, such as /outbound."
                  >
                    <input
                      className="mono"
                      value={path}
                      placeholder="/"
                      onChange={(e) => setPath(e.target.value)}
                    />
                  </Field>
                </div>
                <HelpTip doc="fileshare" className="fs-callout info">
                  The remote server sees WeManageIt, not the person: Activity
                  here is the record of who did what.
                </HelpTip>
              </>
            )}
            {!remote && (
              <div className="form-grid">
                <Field label="Server">
                  <select
                    value={server}
                    onChange={(e) => setServer(e.target.value)}
                  >
                    {servers.length === 0 && (
                      <option value="">No servers</option>
                    )}
                    {servers.map((s) => (
                      <option key={s.id} value={s.id}>
                        {s.name}
                        {s.online ? "" : " (offline)"}
                      </option>
                    ))}
                  </select>
                </Field>
                {source === "folder" && (
                  <Field
                    label="Folder"
                    hint="An absolute path, such as /srv/exchange."
                  >
                    <input
                      className="mono"
                      value={path}
                      onChange={(e) => setPath(e.target.value)}
                    />
                  </Field>
                )}
                {source === "mount" && (
                  <Field label="Disk Or Mount">
                    <select
                      value={path}
                      onChange={(e) => setPath(e.target.value)}
                    >
                      <option value="">Choose a mount</option>
                      {sources?.mounts.map((m) => (
                        <option
                          key={m.path}
                          value={m.path}
                          disabled={m.path === "/"}
                        >
                          {m.path} · {m.fsType}
                          {m.identity ? ` · ${m.identity}` : ""}
                          {m.path === "/" ? " (the root cannot be shared)" : ""}
                        </option>
                      ))}
                    </select>
                  </Field>
                )}
                {source === "volume" && (
                  <Field label="Volume">
                    <select
                      value={volume}
                      onChange={(e) => setVolume(e.target.value)}
                    >
                      <option value="">Choose a volume</option>
                      {sources?.volumes.map((v) => (
                        <option
                          key={v.name}
                          value={v.name}
                          disabled={v.driver !== "local"}
                        >
                          {v.name} · {v.driver}
                          {v.driver !== "local" ? " (only local volumes)" : ""}
                        </option>
                      ))}
                    </select>
                  </Field>
                )}
              </div>
            )}
            {!remote && sources && chosenServer && (
              <p
                className={
                  sources.hostManagement && sources.allowChanges
                    ? "fs-callout info"
                    : "fs-callout bad"
                }
              >
                <Status tone={sources.hostManagement ? "good" : "bad"}>
                  Host Management {sources.hostManagement ? "On" : "Off"}
                </Status>{" "}
                ·{" "}
                <Status tone={sources.allowChanges ? "good" : "warn"}>
                  File Changes{" "}
                  {sources.allowChanges ? "Allowed" : "Not Allowed"}
                </Status>{" "}
                on {chosenServer.name}.{" "}
                {!sources.hostManagement
                  ? "Turn on Host Management on this server before sharing its files."
                  : sources.allowChanges
                    ? "Write grants and uploads are available."
                    : "Grants are limited to Read until an administrator turns on Allow File Changes for this server."}
              </p>
            )}
            {source === "mount" && (
              <p className="fs-callout">
                If a different disk is later mounted here, the share shows{" "}
                <strong>Mount Changed</strong> and refuses access until you
                confirm it.
              </p>
            )}
            {source === "volume" && (
              <p className="fs-callout">
                <strong>Read Only On This Server.</strong> Docker volumes are
                shared read-only: the agent never changes files under
                /var/lib/docker.
              </p>
            )}
            {!remote &&
              sources?.problems.map((p) => (
                <p key={p} className="fs-callout bad">
                  {p}
                </p>
              ))}
          </fieldset>
        ) : (
          <Facts
            items={[
              [
                "Source",
                `${sourceLabels[share.source]} on ${sourceWhere(share, connections)}`,
              ],
              ["Path", share.source === "volume" ? share.volume : share.path],
            ]}
          />
        )}
        <fieldset>
          <legend>Limits</legend>
          <div className="form-grid">
            <Field label="Quota" hint="Scanned hourly. Empty for none.">
              <input
                value={quota}
                placeholder="500 GB"
                onChange={(e) => setQuota(e.target.value)}
              />
            </Field>
            <Field label="Max File Size" hint="Empty for none.">
              <input
                value={maxFile}
                placeholder="20 GB"
                onChange={(e) => setMaxFile(e.target.value)}
              />
            </Field>
          </div>
          <label className="fs-check">
            <input
              type="checkbox"
              checked={readOnly}
              onChange={(e) => setReadOnly(e.target.checked)}
            />
            <span>
              Read Only
              <HelpTip as="small" doc="fileshare">
                Every grant is capped at Read
              </HelpTip>
            </span>
          </label>
          <label className="fs-check">
            <input
              type="checkbox"
              checked={showHidden}
              onChange={(e) => setShowHidden(e.target.checked)}
            />
            <span>
              Show Hidden Files
              <HelpTip as="small" doc="fileshare">
                Dot files; upload part files are always hidden
              </HelpTip>
            </span>
          </label>
          {user.role === "admin" && (
            <label className="fs-check">
              <input
                type="checkbox"
                checked={allowSystem}
                onChange={(e) => setAllowSystem(e.target.checked)}
              />
              <span>
                Allow System Folder
                <small>
                  Share a folder such as /etc or /var/lib. You are asked to
                  confirm it’s you.
                </small>
              </span>
            </label>
          )}
        </fieldset>
        <fieldset>
          <legend>Protocols</legend>
          <div className="fs-row">
            {protocols.map((p) => (
              <label key={p.id} className="fs-check">
                <input
                  type="checkbox"
                  checked={chosen.includes(p.id)}
                  onChange={(e) =>
                    setChosen((c) =>
                      e.target.checked
                        ? [...c, p.id]
                        : c.filter((x) => x !== p.id),
                    )
                  }
                />
                {p.label}
              </label>
            ))}
          </div>
          <HelpTip as="small" doc="fileshare" className="muted">
            The web File Share page works now; SFTP, SCP, WebDAV and FTPS answer
            once an administrator turns them on.
          </HelpTip>
        </fieldset>
        <div className="form-actions">
          {!share && (
            <HelpTip as="span" doc="fileshare" className="muted">
              Next: grant access on the share’s Access tab
            </HelpTip>
          )}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {share ? "Save Changes" : "Create Share"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ShareDetail({
  id,
  tab,
  user,
}: {
  id: string;
  tab: string;
  user: User;
}) {
  const [share, setShare] = useState<Share | null>(null);
  const [grants, setGrants] = useState<Grant[] | null>(null);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState(false);
  const [granting, setGranting] = useState<Grant | "new" | null>(null);
  const [revoking, setRevoking] = useState<Grant | null>(null);
  const [archiving, setArchiving] = useState(false);
  const [filter, setFilter] = useState("");
  const connections = useConnections(share?.source === "remote");
  const load = useCallback(async () => {
    try {
      const s = await api<Share>(`/file-shares/${encodeURIComponent(id)}`);
      setShare(s);
      setGrants(await api<Grant[]>(`/file-shares/${s.id}/grants`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [id]);
  useEffect(() => {
    void load();
  }, [load]);
  const { stale } = useLive(["api:/file-shares"], load, {
    dirty: () => editing || !!granting || !!revoking || archiving,
  });
  const crumbs = [
    { label: "File Sharing" },
    { label: "Shares", onClick: () => writeLocation("") },
    { label: share?.name ?? "Share" },
  ];
  if (!share)
    return (
      <>
        <Breadcrumbs items={crumbs} />
        <ErrorBox error={error} />
        {!error && (
          <LoadingPlaceholder label="Loading share…" kind="detail" inset />
        )}
      </>
    );
  const st = shareState(share);
  const manager = user.role === "admin" || share.manage;
  const shown = (grants ?? []).filter(
    (g) =>
      !filter ||
      (g.name + " " + g.detail).toLowerCase().includes(filter.toLowerCase()),
  );
  const counts = (grants ?? []).reduce(
    (c, g) => {
      if (g.principal === "user")
        c[g.kind === "share" ? "shareUsers" : "users"]++;
      else c.groups++;
      return c;
    },
    { users: 0, shareUsers: 0, groups: 0 },
  );
  async function confirmMount() {
    try {
      setShare(
        await api<Share>(`/file-shares/${share!.id}/confirm-mount`, "POST"),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <Breadcrumbs items={crumbs} />
      <div className="section-title">
        <div>
          <h1>
            {share.name}{" "}
            <span className="fs-kind">{sourceLabels[share.source]}</span>
          </h1>
          <p className="fs-meta">
            <span>
              {share.source === "remote" ? "Connection" : "Server"}{" "}
              {sourceWhere(share, connections)}
            </span>
            <span className="mono">
              {share.source === "volume" ? share.volume : share.path}
            </span>
            <span>
              Slug <span className="mono">{share.slug}</span>
            </span>
            <Status tone={st.tone}>{st.text}</Status>
          </p>
        </div>
        <div className="fs-actions">
          <a
            className="button"
            href={"/files/" + encodeURIComponent(share.slug) + "/"}
            target="_blank"
            rel="noopener"
          >
            Browse Files
          </a>
          {manager && <button onClick={() => setEditing(true)}>Edit</button>}
          {manager &&
            (share.state === "active" ? (
              <button onClick={() => setArchiving(true)}>Archive</button>
            ) : (
              <button
                onClick={() =>
                  api<Share>(`/file-shares/${share.id}/restore`, "POST")
                    .then(setShare)
                    .catch((e) => setError(message(e)))
                }
              >
                Restore
              </button>
            ))}
          {share.state === "active" && (
            <button className="primary" onClick={() => setGranting("new")}>
              Grant Access
            </button>
          )}
        </div>
      </div>
      <LiveNotice stale={stale} onReload={load} />
      <ErrorBox error={error} />
      {share.mountChanged && (
        <p className="fs-callout bad">
          <strong>Mount Changed.</strong> A different disk, or none, is mounted
          at {share.path} than when the share was made, so access is refused.{" "}
          {manager && (
            <button className="link-button" onClick={confirmMount}>
              Confirm The Disk Now Mounted
            </button>
          )}
        </p>
      )}
      {share.state === "archived" && (
        <p className="fs-callout">
          This share is archived: nobody can use it, and its links were revoked.
          Restore it to bring its grants back.
        </p>
      )}
      <MetricStrip
        label="Share"
        items={[
          {
            label: "Usage",
            value:
              share.source === "remote"
                ? "Not measured"
                : bytes(share.usedBytes),
            detail:
              (share.quotaBytes
                ? `of ${bytes(share.quotaBytes)} quota`
                : "No quota") +
              (share.usedAt
                ? ` · scanned ${formatDateTime(share.usedAt)}`
                : ""),
          },
          {
            label: "Grants",
            value: share.grants,
            detail: `${counts.users} users · ${counts.shareUsers} Share Users · ${counts.groups} groups`,
          },
          { label: "Links", value: share.links },
        ]}
      />
      <Tabs
        label="Share sections"
        tabs={[
          { id: "access", label: "Access", badge: share.grants },
          { id: "links", label: "Links", badge: share.links },
          { id: "protocols", label: "Protocols" },
          { id: "activity", label: "Activity" },
        ]}
        active={
          ["links", "protocols", "activity"].includes(tab) ? tab : "access"
        }
        onChange={(t) => writeLocation(id, t, true)}
      >
        {tab === "activity" ? (
          <Activity share={share} />
        ) : tab === "links" ? (
          <LinksTab share={share} manager={manager} />
        ) : tab === "protocols" ? (
          <ProtocolsTab
            share={share}
            user={user}
            manager={manager}
            onSaved={(s) => setShare({ ...s, manage: share.manage })}
          />
        ) : (
          <div className="fs-two-col">
            <Panel
              title="Who Has Access"
              flush
              action={
                <span className="fs-actions">
                  <input
                    type="search"
                    placeholder="Filter"
                    aria-label="Filter grants"
                    value={filter}
                    onChange={(e) => setFilter(e.target.value)}
                  />
                </span>
              }
            >
              {!grants ? (
                <LoadingPlaceholder label="Loading grants…" inset />
              ) : grants.length === 0 ? (
                <p className="panel-note">
                  Nobody has access yet.{" "}
                  <HelpTip as="span" doc="fileshare">
                    Grant Access gives people or groups a level on this share.
                  </HelpTip>
                </p>
              ) : (
                <TableWrap>
                  <table aria-label="Grants">
                    <thead>
                      <tr>
                        <th>PRINCIPAL</th>
                        <th>LEVEL</th>
                        <th>EXPIRES</th>
                        <th>ADDRESSES</th>
                        <th>PROTOCOLS</th>
                        <th aria-label="Actions" />
                      </tr>
                    </thead>
                    <tbody>
                      {shown.map((g) => (
                        <tr key={g.id}>
                          <td>
                            {g.name}
                            {g.kind === "share" && (
                              <>
                                {" "}
                                <span className="fs-kind">Share User</span>
                              </>
                            )}
                            <span className="fs-sub">
                              {g.detail}
                              {g.principal !== "user" && g.members
                                ? ` · ${g.members} members`
                                : ""}
                            </span>
                          </td>
                          <td>{levelLabel(g.level)}</td>
                          <td>
                            {soon(g.expiresAt) ? (
                              <Status tone="warn">
                                <Ago at={g.expiresAt!} />
                              </Status>
                            ) : (
                              expiryText(g.expiresAt)
                            )}
                          </td>
                          <td
                            className={g.allowCidrs.length ? "mono" : undefined}
                          >
                            {g.allowCidrs.length
                              ? g.allowCidrs.join(", ")
                              : "Any"}
                          </td>
                          <td>{protocolList(g.protocols)}</td>
                          <td>
                            <span className="fs-actions">
                              <button
                                className="link-button"
                                onClick={() => setGranting(g)}
                              >
                                Edit
                              </button>
                              <button
                                className="link-button fs-danger"
                                onClick={() => setRevoking(g)}
                              >
                                Revoke
                              </button>
                            </span>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </TableWrap>
              )}
              <div className="table-footer">
                <span>
                  Showing {shown.length.toLocaleString()} of{" "}
                  {(grants?.length ?? 0).toLocaleString()} · Changes reach open
                  sessions at once
                </span>
              </div>
            </Panel>
            <Panel title="Share">
              <Facts
                items={[
                  [
                    "Source",
                    `${sourceLabels[share.source]} on ${sourceWhere(share, connections)}`,
                  ],
                  [
                    "Path",
                    share.source === "volume" ? share.volume : share.path,
                  ],
                  ...(share.source === "remote"
                    ? []
                    : ([
                        [
                          "Host Management",
                          <Status
                            key="hm"
                            tone={share.hostManagement ? "good" : "bad"}
                          >
                            {share.hostManagement ? "On" : "Off"}
                          </Status>,
                        ],
                        [
                          "File Changes",
                          <span key="fc">
                            <Status tone={share.allowChanges ? "good" : "warn"}>
                              {share.allowChanges ? "Allowed" : "Not Allowed"}
                            </Status>{" "}
                            <span className="muted">
                              needed for write grants and uploads
                            </span>
                          </span>,
                        ],
                      ] as [string, React.ReactNode][])),
                  ["Read Only", share.readOnly ? "Yes" : "No"],
                  [
                    "Quota",
                    (share.quotaBytes ? bytes(share.quotaBytes) : "None") +
                      (share.maxFileBytes
                        ? ` · max file ${bytes(share.maxFileBytes)}`
                        : ""),
                  ],
                  ["Hidden Files", share.showHidden ? "Shown" : "Hidden"],
                  ["Protocols", protocolList(share.protocols)],
                  ["Anonymous", anonymousText(share.anonymous.protocols)],
                  [
                    "Created",
                    `${share.createdBy || "—"} · ${formatDate(share.createdAt)}`,
                  ],
                ]}
              />
              {!share.writable && share.writesUnavailable && (
                <p className="fs-callout">
                  Only Read works now: {share.writesUnavailable}.
                </p>
              )}
            </Panel>
          </div>
        )}
      </Tabs>
      {editing && (
        <ShareDialog
          user={user}
          share={share}
          onClose={() => setEditing(false)}
          onSaved={(s) => {
            setEditing(false);
            setShare({ ...s, manage: share.manage });
          }}
        />
      )}
      {granting && (
        <GrantDialog
          share={share}
          grant={granting === "new" ? undefined : granting}
          manager={user.role === "admin" || share.level !== "manage"}
          onClose={() => setGranting(null)}
          onSaved={() => {
            setGranting(null);
            void load();
          }}
        />
      )}
      {revoking && (
        <Modal title="Revoke Access" onClose={() => setRevoking(null)}>
          <p>
            {revoking.name} loses {levelLabel(revoking.level)} access to{" "}
            {share.name} at once, on every protocol.
          </p>
          <div className="form-actions">
            <button onClick={() => setRevoking(null)}>Cancel</button>
            <button
              className="danger"
              onClick={() =>
                api(`/file-shares/${share.id}/grants/${revoking.id}`, "DELETE")
                  .then(() => {
                    setRevoking(null);
                    void load();
                  })
                  .catch((e) => {
                    setRevoking(null);
                    setError(message(e));
                  })
              }
            >
              Revoke
            </button>
          </div>
        </Modal>
      )}
      {archiving && (
        <Modal title="Archive Share" onClose={() => setArchiving(false)}>
          <p>
            Archiving stops every kind of access to {share.name} at once and
            revokes its links. Grants are kept for a restore, and no file is
            touched.
          </p>
          <div className="form-actions">
            <button onClick={() => setArchiving(false)}>Cancel</button>
            <button
              className="danger"
              onClick={() =>
                api<Share>(`/file-shares/${share.id}/archive`, "POST")
                  .then((s) => {
                    setArchiving(false);
                    setShare(s);
                  })
                  .catch((e) => {
                    setArchiving(false);
                    setError(message(e));
                  })
              }
            >
              Archive
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}

function GrantDialog({
  share,
  grant,
  manager,
  onClose,
  onSaved,
}: {
  share: Share;
  grant?: Grant;
  // false for someone who manages the share only through a Manage grant:
  // they can give at most Read And Write.
  manager: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [who, setWho] = useState<Principal | null>(null);
  const [query, setQuery] = useState("");
  const [found, setFound] = useState<Principal[]>([]);
  const [directoryGroup, setDirectoryGroup] = useState("");
  const [level, setLevel] = useState<Level>(grant?.level ?? "read");
  const [expires, setExpires] = useState(grant?.expiresAt?.slice(0, 10) ?? "");
  const [addresses, setAddresses] = useState(
    grant?.allowCidrs.join(", ") ?? "",
  );
  const [chosen, setChosen] = useState<string[]>(grant?.protocols ?? []);
  const [note, setNote] = useState(grant?.note ?? "");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (grant) return;
    const t = setTimeout(() => {
      api<Principal[]>(
        `/file-shares/${share.id}/principals?q=${encodeURIComponent(query)}`,
      )
        .then(setFound)
        .catch((e) => setError(message(e)));
    }, 200);
    return () => clearTimeout(t);
  }, [query, share.id, grant]);
  const available = useMemo(
    () =>
      levels.filter(
        (l) =>
          (l.id === "read" || share.writable) && (l.id !== "manage" || manager),
      ),
    [share.writable, manager],
  );
  async function save(e: React.FormEvent) {
    e.preventDefault();
    const bad = addressProblem(addresses);
    if (bad) return setError(bad);
    if (!grant && !who) return setError("Choose who gets access.");
    if (who?.principal === "directory-group" && !directoryGroup.trim())
      return setError("Enter the directory group’s name.");
    setBusy(true);
    setError("");
    const body = {
      level,
      expiresAt: expires ? new Date(expires + "T23:59:59").toISOString() : null,
      allowCidrs: splitList(addresses),
      protocols: chosen,
      note,
    };
    try {
      if (grant)
        await api(`/file-shares/${share.id}/grants/${grant.id}`, "PUT", body);
      else
        await api(`/file-shares/${share.id}/grants`, "POST", {
          ...body,
          principal: who!.principal,
          userId: who!.principal === "user" ? who!.id : "",
          groupId: who!.principal === "group" ? who!.id : "",
          providerId: who!.principal === "directory-group" ? who!.id : "",
          directoryGroup:
            who!.principal === "directory-group" ? directoryGroup.trim() : "",
        });
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={grant ? "Edit Access" : "Grant Access"}
      onClose={onClose}
      medium
    >
      <form className="fs-form" onSubmit={save}>
        <ErrorBox error={error} />
        {grant ? (
          <Facts items={[["Who", `${grant.name} · ${grant.detail}`]]} />
        ) : (
          <>
            <Field
              helpDoc="fileshare"
              label="Who"
              hint="Users, Share Users, WeManageIt groups, or a directory group from an SSO or LDAP provider"
            >
              <input
                type="search"
                value={who ? who.name : query}
                autoFocus
                onChange={(e) => {
                  setWho(null);
                  setQuery(e.target.value);
                }}
              />
            </Field>
            {!who && (
              <div
                className="fs-picker"
                role="listbox"
                aria-label="People and groups"
              >
                {found.length === 0 && (
                  <p className="panel-note">Nobody matches.</p>
                )}
                {found.map((p) => (
                  <button
                    key={p.principal + p.id}
                    type="button"
                    role="option"
                    aria-selected={false}
                    onClick={() => setWho(p)}
                  >
                    <span>
                      {p.name}
                      {p.kind === "share" && (
                        <>
                          {" "}
                          <span className="fs-kind">Share User</span>
                        </>
                      )}
                    </span>
                    <span className="fs-sub">
                      {p.principal === "user"
                        ? p.detail
                        : p.principal === "group"
                          ? "WeManageIt group" +
                            (p.detail ? ` · ${p.detail}` : "")
                          : `Directory group from ${p.name} (${p.detail})`}
                    </span>
                  </button>
                ))}
              </div>
            )}
            {who?.principal === "directory-group" && (
              <Field
                helpDoc="fileshare"
                label="Directory Group"
                hint={`The group’s name as ${who.name} reports it at sign-in.`}
              >
                <input
                  value={directoryGroup}
                  onChange={(e) => setDirectoryGroup(e.target.value)}
                />
              </Field>
            )}
          </>
        )}
        <div className="fs-choices" role="radiogroup" aria-label="Level">
          {levels.map((l) => (
            <button
              key={l.id}
              type="button"
              role="radio"
              className="fs-choice"
              aria-checked={level === l.id}
              disabled={!available.some((a) => a.id === l.id)}
              onClick={() => setLevel(l.id)}
            >
              <strong>{l.label}</strong>
              <small>{l.detail}</small>
            </button>
          ))}
        </div>
        {!share.writable && (
          <p className="fs-callout">
            Only Read can be granted now: {share.writesUnavailable}.
          </p>
        )}
        <div className="form-grid">
          <Field label="Expires" hint="Empty for never.">
            <input
              type="date"
              value={expires}
              onChange={(e) => setExpires(e.target.value)}
            />
          </Field>
          <Field
            label="Allowed Addresses"
            hint="Comma-separated addresses or networks; empty allows any"
          >
            <input
              className="mono"
              value={addresses}
              onChange={(e) => setAddresses(e.target.value)}
            />
          </Field>
        </div>
        <fieldset>
          <legend>Allowed Protocols</legend>
          <div className="fs-row">
            {protocols
              .filter((p) => share.protocols.includes(p.id))
              .map((p) => (
                <label key={p.id} className="fs-check">
                  <input
                    type="checkbox"
                    checked={chosen.includes(p.id)}
                    onChange={(e) =>
                      setChosen((c) =>
                        e.target.checked
                          ? [...c, p.id]
                          : c.filter((x) => x !== p.id),
                      )
                    }
                  />
                  {p.label}
                </label>
              ))}
          </div>
          <small className="muted">
            None chosen: every protocol the share allows.
          </small>
        </fieldset>
        <Field label="Note">
          <input
            value={note}
            maxLength={500}
            onChange={(e) => setNote(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <span className="muted">
            Recorded as{" "}
            <code>
              {grant ? "fileshare.grant.update" : "fileshare.grant.create"}
            </code>
          </span>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {grant ? "Save Changes" : "Grant Access"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function Activity({ share }: { share: Share }) {
  const [items, setItems] = useState<Transfer[] | null>(null);
  const [before, setBefore] = useState(0);
  const [action, setAction] = useState("");
  const [protocol, setProtocol] = useState("");
  const [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      const page = await api<{ items: Transfer[]; before: number }>(
        `/file-shares/${share.id}/activity?action=${action}&protocol=${protocol}`,
      );
      setItems(page.items);
      setBefore(page.before);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [share.id, action, protocol]);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/file-shares"], load, { poll: 30_000 });
  async function more() {
    try {
      const page = await api<{ items: Transfer[]; before: number }>(
        `/file-shares/${share.id}/activity?action=${action}&protocol=${protocol}&before=${before}`,
      );
      setItems((l) => [...(l ?? []), ...page.items]);
      setBefore(page.before);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="Activity" flush>
      <div className="toolbar">
        <select
          aria-label="Protocol"
          value={protocol}
          onChange={(e) => setProtocol(e.target.value)}
        >
          <option value="">All Protocols</option>
          {protocols.map((p) => (
            <option key={p.id} value={p.id}>
              {p.label}
            </option>
          ))}
        </select>
        <select
          aria-label="Action"
          value={action}
          onChange={(e) => setAction(e.target.value)}
        >
          <option value="">All Actions</option>
          <option value="uploads">Uploads</option>
          <option value="downloads">Downloads</option>
          <option value="changes">Changes</option>
          <option value="refused">Refused</option>
        </select>
      </div>
      <ErrorBox error={error} />
      {!items ? (
        <LoadingPlaceholder label="Loading activity…" inset />
      ) : items.length === 0 ? (
        <p className="panel-note">Nothing yet.</p>
      ) : (
        <TableWrap>
          <table aria-label="Activity">
            <thead>
              <tr>
                <th>TIME</th>
                <th>WHO</th>
                <th>ACTION</th>
                <th>PATH</th>
                <th className="fs-numeric">SIZE</th>
                <th>PROTOCOL</th>
                <th>ADDRESS</th>
                <th>OUTCOME</th>
              </tr>
            </thead>
            <tbody>
              {items.map((t) => (
                <tr key={t.id}>
                  <td>
                    <Ago at={t.at} />
                  </td>
                  <td>{t.who}</td>
                  <td>{actionLabel(t.action)}</td>
                  <td className="mono">{t.path || "—"}</td>
                  <td className="fs-numeric">
                    {t.bytes ? bytes(t.bytes) : "—"}
                  </td>
                  <td>{protocolList([t.protocol])}</td>
                  <td className="mono">{t.address || "—"}</td>
                  <td>
                    <Status tone={outcomeTone(t.outcome)}>
                      {outcomeText(t.outcome)}
                    </Status>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      <div className="table-footer">
        <span>
          Every transfer is also in the audit trail (
          <code>fileshare.upload</code>, <code>fileshare.download</code>). Kept
          here for 90 days.
        </span>
        {before > 0 && <button onClick={more}>Show Older</button>}
      </div>
    </Panel>
  );
}
