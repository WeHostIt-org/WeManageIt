// File Integrity (docs/FILE-INTEGRITY.md), Security analytics phase SA2:
// the agent sends metadata and hashes of the files below the watched paths
// (and, where someone chose so, masked copies of listed configuration
// files), and the host's users, groups, kernel modules and
// containers with host access; Core records what changed. Detection rules
// over the "fim" source raise alerts; nothing here changes a Server. The
// overview reads again every 15 seconds while the page is visible and not
// paused.
import { useCallback, useEffect, useState, type ReactNode } from "react";
import { Pause, Play, RefreshCw } from "lucide-react";
import { api, message, type User } from "../../lib/api";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  Status,
  Tabs,
} from "../../components/workspace";
import { confirmAction } from "../../components/ConfirmDialog";
import { HelpTip } from "../../components/HelpTip";
import { useLiveRead } from "../firewall/live";
import { Diff } from "../firewall/Managed";
import {
  allowedRoots,
  bytes,
  categories,
  categoryLabel,
  changeKinds,
  changeLabel,
  changeTone,
  configChanges,
  configProblems,
  defaultConfig,
  itemName,
  serverState,
  shortHash,
  skippedText,
  splitLines,
  stoppedText,
  type FIMChange,
  type FIMConfig,
  type FIMDiff,
  type FIMGroup,
  type FIMOverview,
  type FIMServer,
  type FIMSettings,
  type FIMState,
} from "./model";
import { SettingScope } from "../../components/SettingsSection";

type TabId = "changes" | "servers" | "groups" | "settings";

function tabFromHash(): TabId {
  const t = new URLSearchParams(location.hash.split("?")[1] ?? "").get("tab");
  return t === "servers" || t === "groups" || t === "settings" ? t : "changes";
}

function setHash(tab: TabId) {
  history.replaceState(
    null,
    "",
    "#File Integrity" + (tab === "changes" ? "" : "?tab=" + tab),
  );
}

function ChangeBadge({ c }: { c: FIMChange }) {
  return (
    <>
      <Status tone={changeTone(c.change)}>{changeLabel(c.change)}</Status>
      {c.duringUpdate && <div className="muted">During a package update</div>}
    </>
  );
}

function ChangesTab({
  servers,
  onOpen,
  version,
}: {
  servers: FIMServer[];
  onOpen: (c: FIMChange) => void;
  version: number;
}) {
  const [list, setList] = useState<FIMChange[] | null>(null),
    [error, setError] = useState(""),
    [server, setServer] = useState(""),
    [change, setChange] = useState(""),
    [category, setCategory] = useState(""),
    [hideUpdates, setHideUpdates] = useState(true),
    [more, setMore] = useState(false);
  const query = useCallback(
    (before = 0) => {
      const q = new URLSearchParams({ limit: "100" });
      if (server) q.set("server", server);
      if (change) q.set("change", change);
      if (category) q.set("category", category);
      if (hideUpdates) q.set("updates", "hide");
      if (before) q.set("before", String(before));
      return "/fim/changes?" + q.toString();
    },
    [server, change, category, hideUpdates],
  );
  const load = useCallback(async () => {
    try {
      const got = await api<FIMChange[]>(query());
      setList(got);
      setMore(got.length === 100);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [query]);
  useEffect(() => {
    void load();
  }, [load, version]);
  async function loadMore() {
    if (!list?.length) return;
    try {
      const got = await api<FIMChange[]>(query(list[list.length - 1].id));
      setList([...list, ...got]);
      setMore(got.length === 100);
    } catch (e) {
      setError(message(e));
    }
  }
  const filtered = !!(server || change || category);
  return (
    <>
      <div className="toolbar" role="group" aria-label="Filter changes">
        <label className="inline-field">
          Server{" "}
          <select value={server} onChange={(e) => setServer(e.target.value)}>
            <option value="">All</option>
            {servers.map((s) => (
              <option key={s.environmentId} value={s.environmentId}>
                {s.name}
              </option>
            ))}
          </select>
        </label>
        <label className="inline-field">
          Change{" "}
          <select value={change} onChange={(e) => setChange(e.target.value)}>
            <option value="">All</option>
            {changeKinds.map((c) => (
              <option key={c} value={c}>
                {changeLabel(c)}
              </option>
            ))}
          </select>
        </label>
        <label className="inline-field">
          Category{" "}
          <select
            value={category}
            onChange={(e) => setCategory(e.target.value)}
          >
            <option value="">All</option>
            {categories.map((c) => (
              <option key={c} value={c}>
                {categoryLabel(c)}
              </option>
            ))}
          </select>
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={hideUpdates}
            onChange={(e) => setHideUpdates(e.target.checked)}
          />{" "}
          Hide Changes From Package Updates
        </label>
      </div>
      <ErrorBox error={error} />
      {!list ? (
        !error && <LoadingPlaceholder label="Loading changes…" />
      ) : list.length === 0 ? (
        <Empty title="No Changes">
          {filtered
            ? "No change matches these filters."
            : "Changes found on the Servers you can read show here. The first scan of a Server only takes its baseline."}
        </Empty>
      ) : (
        <Panel title="Changes" flush>
          <div className="table-scroll">
            <table aria-label="File changes">
              <thead>
                <tr>
                  <th>Found</th>
                  <th>Path</th>
                  <th>Change</th>
                  <th>Category</th>
                  <th>Server</th>
                </tr>
              </thead>
              <tbody>
                {list.map((c) => (
                  <tr key={c.id}>
                    <td>
                      <Ago at={c.detectedAt} />
                    </td>
                    <td>
                      <button
                        type="button"
                        className="link-button row-link"
                        onClick={() => onOpen(c)}
                      >
                        <code>{itemName(c.path, c.kind)}</code>
                      </button>
                    </td>
                    <td>
                      <ChangeBadge c={c} />
                    </td>
                    <td>{categoryLabel(c.category)}</td>
                    <td>{c.server}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {more && (
            <div className="toolbar">
              <button type="button" onClick={() => void loadMore()}>
                Load More
              </button>
            </div>
          )}
        </Panel>
      )}
    </>
  );
}

function StateFacts({ s, label }: { s: FIMState | null; label: string }) {
  if (!s)
    return (
      <Panel title={label}>
        <p className="panel-text">Not present.</p>
      </Panel>
    );
  return (
    <Panel title={label}>
      <dl className="facts">
        {s.detail !== undefined && s.detail !== "" && (
          <div>
            <dt>Detail</dt>
            <dd>
              <code>{s.detail}</code>
            </dd>
          </div>
        )}
        {s.mode && (
          <div>
            <dt>Permissions</dt>
            <dd>
              <code>{s.mode}</code>
            </dd>
          </div>
        )}
        {s.owner && (
          <div>
            <dt>Owner (User:Group)</dt>
            <dd>
              <code>{s.owner}</code>
            </dd>
          </div>
        )}
        {s.size !== undefined && (
          <div>
            <dt>Size</dt>
            <dd>{bytes(s.size)}</dd>
          </div>
        )}
        {s.mtime && (
          <div>
            <dt>Modified</dt>
            <dd>
              <Ago at={s.mtime} />
            </dd>
          </div>
        )}
        {s.target && (
          <div>
            <dt>Points To</dt>
            <dd>
              <code>{s.target}</code>
            </dd>
          </div>
        )}
        {s.sha256 && (
          <div>
            <dt>SHA-256</dt>
            <dd>
              <code className="break">{s.sha256}</code>
            </dd>
          </div>
        )}
        {s.skipped && (
          <div>
            <dt>Hash</dt>
            <dd>{skippedText(s.skipped)}</dd>
          </div>
        )}
      </dl>
    </Panel>
  );
}

/** Difference shows what changed inside a file, once asked for. */
function Difference({ id }: { id: number }) {
  const [diff, setDiff] = useState<FIMDiff | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function show() {
    setBusy(true);
    try {
      setDiff(await api<FIMDiff>(`/fim/changes/${id}/diff`));
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <ErrorBox error={error} stay />
      {!diff ? (
        <button type="button" disabled={busy} onClick={() => void show()}>
          {busy ? "Loading…" : "Show Difference"}
        </button>
      ) : (
        <Panel
          title="Difference"
          detail="Passwords, keys and tokens are hidden."
        >
          {diff.onlyMasked ? (
            <p className="panel-text">
              Only hidden values changed, such as a password.
            </p>
          ) : (
            <Diff lines={diff.lines} label="What changed inside the file" />
          )}
          {diff.truncated && (
            <p className="panel-note">The end is left out: it is too long.</p>
          )}
        </Panel>
      )}
    </>
  );
}

/** TextPaths lists the files whose text may be kept. */
function TextPaths() {
  const [list, setList] = useState<string[] | null>(null);
  return (
    <details
      onToggle={(e) => {
        if (e.currentTarget.open && !list)
          api<string[]>("/fim/text-paths")
            .then(setList)
            .catch(() => setList([]));
      }}
    >
      <summary>Which Files</summary>
      {list && (
        <ul className="plain-list">
          {list.map((p) => (
            <li key={p}>
              <code>{p}</code>
            </li>
          ))}
        </ul>
      )}
    </details>
  );
}

function ChangeDialog({ c, onClose }: { c: FIMChange; onClose: () => void }) {
  return (
    <Modal title={itemName(c.path, c.kind)} onClose={onClose} wide>
      <dl className="facts">
        <div>
          <dt>Change</dt>
          <dd>
            <ChangeBadge c={c} />
          </dd>
        </div>
        <div>
          <dt>Category</dt>
          <dd>{categoryLabel(c.category)}</dd>
        </div>
        <div>
          <dt>Server</dt>
          <dd>{c.server}</dd>
        </div>
        <div>
          <dt>Found</dt>
          <dd>
            <Ago at={c.detectedAt} />
          </dd>
        </div>
      </dl>
      {c.before?.sha256 && c.after?.sha256 && (
        <p className="help-text">
          Contents changed: {shortHash(c.before.sha256)} became{" "}
          {shortHash(c.after.sha256)}.
          {!c.diff &&
            " Only hashes were kept, so what changed inside is not known."}
        </p>
      )}
      <div className="fim-change">
        {c.diff && <Difference id={c.id} />}
        <div className="panel-grid">
          <StateFacts s={c.before} label="Before" />
          <StateFacts s={c.after} label="After" />
        </div>
      </div>
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
    </Modal>
  );
}

/** ServerDialog changes what is watched on a Server. */
function ServerDialog({
  server,
  canCollect,
  diffsAllowed,
  onClose,
  onSaved,
}: {
  server: FIMServer;
  canCollect: boolean;
  diffsAllowed: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const path = `/environments/${server.environmentId}/fim`;
  const read = useCallback(() => api<FIMConfig>(path), [path]);
  return (
    <WatchDialog
      name={server.name}
      path={path}
      read={read}
      locked={!canCollect || !server.eligible}
      diffsAllowed={diffsAllowed}
      follow={(c) =>
        c.groupId
          ? `This Server follows its group ${server.group ?? ""}. Saving gives it a choice of its own.`
          : ""
      }
      drop={{
        // Only a Server with a choice of its own has something to drop.
        when: (c) => c.version > 0 && !c.groupId,
        label: "Drop Own Choice",
        title: `Drop the Choice of “${server.name}”?`,
        body: "The Server follows its group again, or is no longer watched when no group of it has a choice. Its baseline is forgotten; changes already recorded stay.",
      }}
      onClose={onClose}
      onSaved={onSaved}
    >
      {!server.eligible && (
        <p className="notice warning" role="note">
          Turn on host management for this Server, through its agent, to watch
          its files.
        </p>
      )}
      {server.eligible && !canCollect && (
        <p className="help-text">
          Changing what is watched needs the File Integrity Collection right or
          an administrator.
        </p>
      )}
    </WatchDialog>
  );
}

/** GroupDialog changes what is watched on the Servers of a group. */
function GroupDialog({
  group,
  diffsAllowed,
  onClose,
  onSaved,
}: {
  group: FIMGroup;
  diffsAllowed: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const read = useCallback(
    async () => group.config ?? defaultConfig(),
    [group],
  );
  return (
    <WatchDialog
      name={group.name}
      path={`/fim/groups/${group.id}`}
      read={read}
      locked={false}
      diffsAllowed={diffsAllowed}
      drop={{
        when: (c) => c.version > 0,
        label: "Remove Choice",
        title: `Remove the Choice for “${group.name}”?`,
        body: "Its Servers without a choice of their own are no longer watched, and their baselines are forgotten. Changes already recorded stay.",
      }}
      onClose={onClose}
      onSaved={onSaved}
    >
      <p className="help-text">
        Holds for the group's Servers, also those that join later, except the{" "}
        {group.own} with a choice of their own. A Server in several groups with
        a choice follows the one chosen first.
      </p>
    </WatchDialog>
  );
}

/** WatchDialog is the choice of what is watched, saved after a preview of
 * the change. */
function WatchDialog({
  name,
  path,
  read,
  locked,
  diffsAllowed,
  follow,
  drop,
  onClose,
  onSaved,
  children,
}: {
  name: string;
  path: string;
  read: () => Promise<FIMConfig>;
  locked: boolean;
  diffsAllowed: boolean;
  /** follow says where the choice shown comes from. */
  follow?: (c: FIMConfig) => string;
  drop: {
    when: (c: FIMConfig) => boolean;
    label: string;
    title: string;
    body: string;
  };
  onClose: () => void;
  onSaved: () => void;
  children: ReactNode;
}) {
  const [before, setBefore] = useState<FIMConfig | null>(null),
    [c, setC] = useState<FIMConfig | null>(null),
    [paths, setPaths] = useState(""),
    [exclude, setExclude] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    read()
      .then((got) => {
        setBefore(got);
        setC(got);
        setPaths(got.paths.join("\n"));
        setExclude(got.exclude.join("\n"));
      })
      .catch((e) => setError(message(e)));
  }, [read]);
  if (!c || !before)
    return (
      <Modal title={`File Integrity on ${name}`} onClose={onClose}>
        {error ? <ErrorBox error={error} stay /> : <LoadingPlaceholder />}
      </Modal>
    );
  const next = { ...c, paths: splitLines(paths), exclude: splitLines(exclude) };
  const problems = configProblems(next);
  const changes = configChanges(before, next);
  const num = (v: string) => Math.round(Number(v) || 0);
  async function save() {
    const ok = await confirmAction({
      title: `Change File Integrity on “${name}”?`,
      body: changes.join(". ") + ". Nothing on the Server changes.",
      confirmLabel: "Save",
    });
    if (!ok) return;
    setBusy(true);
    try {
      await api<FIMConfig>(path, "PUT", next);
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  async function forget() {
    if (!before) return;
    const ok = await confirmAction({
      title: drop.title,
      body: drop.body,
      confirmLabel: drop.label,
      danger: true,
    });
    if (!ok) return;
    setBusy(true);
    try {
      await api(`${path}?version=${before.version}`, "DELETE");
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`File Integrity on ${name}`} onClose={onClose} wide>
      <ErrorBox error={error} />
      {children}
      {follow?.(before) && (
        <p className="notice" role="note">
          {follow(before)}
        </p>
      )}
      <fieldset
        disabled={locked}
        aria-label="What is watched"
        style={{ border: 0, padding: 0, margin: 0, minWidth: 0 }}
      >
        <label className="check">
          <input
            type="checkbox"
            checked={c.enabled}
            onChange={(e) => setC({ ...c, enabled: e.target.checked })}
          />{" "}
          Watch Files
          <small className="help-text">
            The agent sends sizes, permissions, owners, times and SHA-256
            hashes. Files that may hold secrets, such as private keys and
            /etc/shadow, are never opened: only their metadata is compared.
          </small>
        </label>
        <Field
          label="Paths"
          hint={`One per line, 1 to 32. Below ${allowedRoots.join(", ")}. Symbolic links are never followed out of them.`}
          keepHint
        >
          <textarea
            rows={6}
            value={paths}
            spellCheck={false}
            onChange={(e) => setPaths(e.target.value)}
          />
        </Field>
        <Field
          label="Leave Out"
          hint="One per line, up to 64: a pattern over a path, such as /etc/ld.so.cache, or a file name, such as *.swp."
          keepHint
        >
          <textarea
            rows={3}
            value={exclude}
            spellCheck={false}
            onChange={(e) => setExclude(e.target.value)}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={c.sensors}
            onChange={(e) => setC({ ...c, sensors: e.target.checked })}
          />{" "}
          Watch Users, Groups, Kernel Modules and Containers
          <small className="help-text">
            New users and groups (never their passwords), loaded kernel modules
            and containers running with host access, such as privileged or with
            the Docker socket mounted.
          </small>
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={c.diffs}
            disabled={!diffsAllowed && !c.diffs}
            onChange={(e) => setC({ ...c, diffs: e.target.checked })}
          />{" "}
          Show What Changed Inside Configuration Files
          <small className="help-text">
            Keeps a copy of the listed configuration files. The agent hides
            passwords, keys and tokens before anything leaves the Server.
            {!diffsAllowed &&
              " An administrator must allow this under Settings first."}
          </small>
        </label>
        <TextPaths />
        <div className="form-grid">
          <Field label="Scan Every (Minutes)" hint="15 to 1,440.">
            <input
              type="number"
              min={15}
              max={1440}
              value={c.everyMinutes}
              onChange={(e) =>
                setC({ ...c, everyMinutes: num(e.target.value) })
              }
            />
          </Field>
          <Field label="Files per Scan" hint="100 to 100,000.">
            <input
              type="number"
              min={100}
              max={100000}
              value={c.maxFiles}
              onChange={(e) => setC({ ...c, maxFiles: num(e.target.value) })}
            />
          </Field>
          <Field label="Data Hashed per Scan (MB)" hint="1 to 4,096.">
            <input
              type="number"
              min={1}
              max={4096}
              value={c.maxMB}
              onChange={(e) => setC({ ...c, maxMB: num(e.target.value) })}
            />
          </Field>
          <Field
            label="Largest File Hashed (MB)"
            hint="1 to 256. Larger files are compared by size and times."
          >
            <input
              type="number"
              min={1}
              max={256}
              value={c.maxFileMB}
              onChange={(e) => setC({ ...c, maxFileMB: num(e.target.value) })}
            />
          </Field>
          <Field
            label="Processor Share (%)"
            hint="5 to 50. The agent pauses between reads to stay within it."
          >
            <input
              type="number"
              min={5}
              max={50}
              value={c.cpuPercent}
              onChange={(e) => setC({ ...c, cpuPercent: num(e.target.value) })}
            />
          </Field>
        </div>
      </fieldset>
      {problems.length > 0 && !locked && (
        <div className="notice warning" role="status">
          <strong>To Fix</strong>
          <ul className="plain-list">
            {problems.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        </div>
      )}
      {changes.length > 0 && problems.length === 0 && (
        <div className="notice" role="status">
          <strong>What Changes</strong>
          <ul className="plain-list">
            {changes.map((t) => (
              <li key={t}>{t}</li>
            ))}
          </ul>
        </div>
      )}
      {before.updatedBy && (
        <p className="muted">
          Last changed by {before.updatedBy}
          {before.updatedAt && (
            <>
              , <Ago at={before.updatedAt} />
            </>
          )}
          .
        </p>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        {!locked && drop.when(before) && (
          <button type="button" disabled={busy} onClick={() => void forget()}>
            {drop.label}
          </button>
        )}
        {!locked && (
          <button
            type="button"
            className="primary"
            disabled={busy || problems.length > 0 || changes.length === 0}
            onClick={() => void save()}
          >
            {busy ? "Saving…" : "Review and Save"}
          </button>
        )}
      </div>
    </Modal>
  );
}

function ServersTab({
  data,
  onEdit,
  onChanged,
}: {
  data: FIMOverview;
  onEdit: (s: FIMServer) => void;
  onChanged: () => void;
}) {
  const [error, setError] = useState("");
  async function scan(s: FIMServer) {
    try {
      await api(`/environments/${s.environmentId}/fim/scan`, "POST");
      setError("");
      onChanged();
    } catch (e) {
      setError(message(e));
    }
  }
  if (data.servers.length === 0)
    return (
      <Empty title="No Servers">
        Servers you can read show here. File integrity monitoring needs a Server
        managed through its agent, with host management on.
      </Empty>
    );
  return (
    <>
      <ErrorBox error={error} />
      <Panel title="Servers" flush>
        <div className="table-scroll">
          <table aria-label="File integrity by Server">
            <thead>
              <tr>
                <th>Server</th>
                <th>State</th>
                <th>Last Scan</th>
                <th>Files</th>
                <th>Changes 24h</th>
                <th>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {data.servers.map((s) => {
                const st = serverState(s);
                return (
                  <tr key={s.environmentId}>
                    <td>
                      <button
                        type="button"
                        className="link-button row-link"
                        onClick={() => onEdit(s)}
                      >
                        {s.name}
                      </button>
                    </td>
                    <td>
                      <Status tone={st.tone}>{st.text}</Status>
                      {s.group && (
                        <div className="muted">Follows {s.group}</div>
                      )}
                      {s.message && s.state !== "ok" && (
                        <div className="muted">{s.message}</div>
                      )}
                      {s.state === "ok" && !s.complete && s.stopped && (
                        <div className="muted">
                          Stopped early: {stoppedText(s.stopped)}. Removals are
                          not reported until a scan completes.
                        </div>
                      )}
                      {s.refused.length > 0 && (
                        <div className="muted">
                          {s.refused.length === 1
                            ? `1 path refused: ${s.refused[0].path} (${s.refused[0].reason})`
                            : `${s.refused.length} paths refused`}
                        </div>
                      )}
                      {s.dropped > 0 && (
                        <div className="muted">
                          {s.dropped} more changes than recorded
                        </div>
                      )}
                    </td>
                    <td>
                      {s.enabled && s.checkedAt ? (
                        <>
                          <Ago at={s.checkedAt} />
                          {s.state === "ok" && (
                            <div className="muted">
                              {(s.tookMs / 1000).toFixed(1)} s,{" "}
                              {bytes(s.hashedBytes)} hashed
                            </div>
                          )}
                        </>
                      ) : (
                        "-"
                      )}
                    </td>
                    <td>{s.enabled ? s.files.toLocaleString() : "-"}</td>
                    <td>{s.enabled ? s.changes24h : "-"}</td>
                    <td>
                      <div className="row-actions">
                        <button
                          type="button"
                          onClick={() => onEdit(s)}
                          aria-label={`Change what is watched on ${s.name}`}
                        >
                          {data.canCollect && s.eligible ? "Change" : "View"}
                        </button>
                        {data.canCollect && s.enabled && s.eligible && (
                          <button
                            type="button"
                            disabled={s.scanning || data.stopped}
                            onClick={() => void scan(s)}
                            aria-label={`Scan ${s.name} now`}
                          >
                            <RefreshCw size={16} aria-hidden="true" /> Scan Now
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </Panel>
    </>
  );
}

/** GroupsTab chooses what is watched on whole groups of Servers. */
function GroupsTab({
  diffsAllowed,
  onChanged,
}: {
  diffsAllowed: boolean;
  onChanged: () => void;
}) {
  const [list, setList] = useState<FIMGroup[] | null>(null),
    [editing, setEditing] = useState<FIMGroup | null>(null),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      setList(await api<FIMGroup[]>("/fim/groups"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  if (!list)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading the groups…" />
    );
  return (
    <>
      <ErrorBox error={error} />
      {list.length === 0 ? (
        <Empty title="No Groups">
          Groups of Servers whose every Server you may change show here.
        </Empty>
      ) : (
        <Panel title="Groups" flush>
          <div className="table-scroll">
            <table aria-label="File integrity by group">
              <thead>
                <tr>
                  <th>Group</th>
                  <th>Servers</th>
                  <th>Watched</th>
                  <th>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {list.map((g) => (
                  <tr key={g.id}>
                    <td>{g.name}</td>
                    <td>
                      {g.servers}
                      {g.own > 0 && (
                        <div className="muted">
                          {g.own} with a choice of their own
                        </div>
                      )}
                    </td>
                    <td>
                      {!g.config ? (
                        <span className="muted">No choice for the group</span>
                      ) : g.config.enabled ? (
                        `${g.config.paths.length} paths, every ${g.config.everyMinutes} minutes`
                      ) : (
                        "Off"
                      )}
                    </td>
                    <td className="nowrap">
                      <button
                        type="button"
                        onClick={() => setEditing(g)}
                        aria-label={`Choose what is watched on ${g.name}`}
                      >
                        {g.config ? "Change" : "Choose"}
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      {editing && (
        <GroupDialog
          group={editing}
          diffsAllowed={diffsAllowed}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
            onChanged();
          }}
        />
      )}
    </>
  );
}

function SettingsTab({ onSaved }: { onSaved: () => void }) {
  const [s, setS] = useState<FIMSettings | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<FIMSettings>("/fim/settings")
      .then(setS)
      .catch((e) => setError(message(e)));
  }, []);
  if (!s)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading…" kind="card" />
    );
  async function save() {
    if (!s) return;
    if (s.stopped) {
      const ok = await confirmAction({
        title: "Stop Every File Integrity Scan?",
        body: "No Server is scanned, on schedule or by hand, until this is cleared. Baselines and changes already recorded stay.",
        confirmLabel: "Stop Scans",
      });
      if (!ok) return;
    }
    setBusy(true);
    setNotice("");
    try {
      setS(await api<FIMSettings>("/fim/settings", "PUT", s));
      setNotice("Settings saved.");
      setError("");
      onSaved();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        void save();
      }}
    >
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      <SettingScope scope="instance" value={s} />
      <Panel title="Scans">
        <div className="form-grid">
          <label className="check">
            <input
              type="checkbox"
              checked={s.stopped}
              onChange={(e) => setS({ ...s, stopped: e.target.checked })}
            />{" "}
            Stop Every Scan
            <small className="help-text">
              The kill switch for the whole installation. Each Server's choices
              stay as they are.
            </small>
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={s.diffs}
              onChange={(e) => setS({ ...s, diffs: e.target.checked })}
            />{" "}
            Allow Copies of Configuration Files
            <small className="help-text">
              Lets Servers that ask for it show what changed inside a fixed list
              of files, with secrets hidden. Turning this off deletes the copies
              kept; differences already recorded stay as long as their changes.
            </small>
          </label>
          <Field label="Servers Scanned at Once" hint="1 to 8.">
            <input
              type="number"
              min={1}
              max={8}
              value={s.concurrency}
              onChange={(e) =>
                setS({
                  ...s,
                  concurrency: Math.round(Number(e.target.value) || 0),
                })
              }
            />
          </Field>
        </div>
        <p className="help-text">
          Changes are kept as long as the firewall's events: see the firewall
          settings.
        </p>
      </Panel>
      <div className="form-actions">
        <button type="submit" className="primary" disabled={busy}>
          Save Settings
        </button>
      </div>
    </form>
  );
}

export default function FileIntegrityPage({ user }: { user: User }) {
  const admin = user.role === "admin";
  const [tab, setTab] = useState<TabId>(() => {
    const t = tabFromHash();
    return t === "settings" && !admin ? "changes" : t;
  });
  const [data, setData] = useState<FIMOverview | null>(null),
    [error, setError] = useState(""),
    [paused, setPaused] = useState(false),
    [version, setVersion] = useState(0),
    [change, setChange] = useState<FIMChange | null>(null),
    [editing, setEditing] = useState<FIMServer | null>(null);
  const load = useCallback(async () => {
    try {
      setData(await api<FIMOverview>("/fim"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  useLiveRead(
    () => {
      void load();
      if (tab === "changes") setVersion((v) => v + 1);
    },
    15,
    paused || tab === "settings",
  );
  const changed = () => {
    setVersion((v) => v + 1);
    void load();
  };
  const choose = (t: string) => {
    setTab(t as TabId);
    setHash(t as TabId);
  };
  const tabs = [
    { id: "changes", label: "Changes" },
    { id: "servers", label: "Servers" },
    ...(data?.canCollect ? [{ id: "groups", label: "Groups" }] : []),
    ...(admin ? [{ id: "settings", label: "Settings" }] : []),
  ];
  const watching = data?.servers.filter((s) => s.enabled).length ?? 0;
  return (
    <>
      <SectionTitle
        helpDoc="file-integrity"
        eyebrow="SECURITY"
        title="File Integrity"
        description="What changed in system files, SSH keys, scheduled jobs, services, users and containers on your Servers. Nothing here changes a Server."
      />
      <ErrorBox error={error} />
      {!data ? (
        !error && (
          <LoadingPlaceholder label="Loading file integrity…" kind="overview" />
        )
      ) : (
        <>
          <MetricStrip
            label="File integrity"
            items={[
              {
                label: "Servers Watched",
                value: watching,
                detail: `of ${data.servers.length} you can read`,
              },
              { label: "Changes in 24 Hours", value: data.changes24h },
              {
                label: "Needing Attention",
                value: data.servers.filter(
                  (s) =>
                    s.enabled && ["warn", "bad"].includes(serverState(s).tone),
                ).length,
              },
            ]}
          />
          {data.stopped && (
            <div className="notice warning" role="status">
              Every file integrity scan is stopped in the settings.
            </div>
          )}
          <div className="toolbar" role="group" aria-label="Live updates">
            <span aria-live="polite">
              <Status tone={paused ? "neutral" : "good"}>
                {paused ? "Paused" : "Updates every 15 seconds"}
              </Status>
            </span>
            <button
              type="button"
              onClick={() => setPaused((p) => !p)}
              aria-pressed={paused}
            >
              {paused ? (
                <>
                  <Play size={16} aria-hidden="true" /> Resume
                </>
              ) : (
                <>
                  <Pause size={16} aria-hidden="true" /> Pause
                </>
              )}
            </button>
            <HelpTip as="span" doc="file-integrity">
              Changes and Servers are those you can read. Detection rules over
              file integrity raise alerts.
            </HelpTip>
          </div>
        </>
      )}
      <Tabs label="File Integrity" tabs={tabs} active={tab} onChange={choose}>
        {tab === "changes" && (
          <ChangesTab
            servers={data?.servers ?? []}
            onOpen={setChange}
            version={version}
          />
        )}
        {tab === "servers" && data && (
          <ServersTab data={data} onEdit={setEditing} onChanged={changed} />
        )}
        {tab === "groups" && data?.canCollect && (
          <GroupsTab diffsAllowed={data.diffs} onChanged={changed} />
        )}
        {tab === "settings" && admin && <SettingsTab onSaved={changed} />}
      </Tabs>
      {change && <ChangeDialog c={change} onClose={() => setChange(null)} />}
      {editing && data && (
        <ServerDialog
          server={editing}
          canCollect={data.canCollect}
          diffsAllowed={data.diffs}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            changed();
          }}
        />
      )}
    </>
  );
}
