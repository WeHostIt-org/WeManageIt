import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useRef, useState, type FormEvent } from "react";
import {
  ArrowUp,
  File,
  Folder,
  Link2,
  Plus,
  RefreshCw,
  Trash2,
} from "lucide-react";
import {
  api,
  message,
  type Container,
  type Environment,
  type HostDetails,
  type HostListing,
  type User,
} from "../../lib/api";
import {
  AddEnvironment,
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { bytes } from "../hosts/Hosts";
import { serves, useEdition } from "../../lib/edition";
import { cachedRead, useCached } from "../../lib/pagecache";
import { useRemembered, useScrollMemory } from "../../lib/remember";
import { ListState, ReadStatus } from "../../components/ListState";
import { isEngine, useKnownList, useList } from "../../lib/liststate";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import ActionGroup, { DangerGroup } from "../../components/ActionGroup";
import { TargetScope } from "../../components/ConfirmDialog";
import { CellLine, CellStack } from "../../components/StackedCell";
import { targetTitle } from "../../lib/target";
import { joinShown } from "../../lib/stackedCells";

type Volume = {
  name: string;
  driver: string;
  scope: string;
  mountpoint: string;
  options: Record<string, string>;
  labels: Record<string, string>;
  created: string;
  anonymous: boolean;
  containers: {
    id: string;
    name: string;
    target: string;
    readOnly: boolean;
    state: string;
  }[];
  size: number;
};

function pairs(label: string, text: string) {
  const out: Record<string, string> = {};
  for (const line of text.split("\n")) {
    if (!line.trim()) continue;
    const at = line.indexOf("=");
    if (at < 1) throw new Error(`Write ${label} as key=value: ${line}`);
    out[line.slice(0, at).trim()] = line.slice(at + 1).trim();
  }
  return out;
}
const short = (name: string, anonymous: boolean) =>
  anonymous ? name.slice(0, 12) + "…" : name;
const list = (m: Record<string, string>) =>
  Object.entries(m)
    .map(([k, v]) => `${k}=${v}`)
    .join(", ") || "—";

function CreateVolume({
  base,
  onClose,
  onCreated,
}: {
  base: string;
  onClose: () => void;
  onCreated: (name: string) => void;
}) {
  const [name, setName] = useState(""),
    [driver, setDriver] = useState("local"),
    [options, setOptions] = useState(""),
    [labels, setLabels] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(base, "POST", {
        name,
        driver,
        options: pairs("driver options", options),
        labels: pairs("labels", labels),
      });
      onCreated(name);
      onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Create Volume" onClose={onClose} wide>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Volume name">
            <input
              required
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field
            helpDoc="containers"
            label="Driver"
            hint="local stores data on the engine host; plugin drivers must be installed there."
          >
            <input value={driver} onChange={(e) => setDriver(e.target.value)} />
          </Field>
        </div>
        <div className="form-grid">
          <Field
            label="Driver options"
            hint="key=value, one per line, such as type=nfs."
          >
            <textarea
              className="mono"
              rows={3}
              value={options}
              onChange={(e) => setOptions(e.target.value)}
            />
          </Field>
          <Field label="Labels" hint="key=value, one per line.">
            <textarea
              className="mono"
              rows={3}
              value={labels}
              onChange={(e) => setLabels(e.target.value)}
            />
          </Field>
        </div>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Create Volume
          </button>
        </div>
      </form>
    </Modal>
  );
}

// HostFiles browses a volume's data on the engine host through host
// management, without leaving the volume's mountpoint.
function HostFiles({ base, root }: { base: string; root: string }) {
  const [path, setPath] = useState(root),
    [listing, setListing] = useState<HostListing | null>(null),
    [error, setError] = useState("");
  const request = useRef(0);
  useEffect(() => {
    const id = ++request.current;
    setError("");
    api<HostListing>(base + "/files?path=" + encodeURIComponent(path))
      .then((l) => id === request.current && setListing(l))
      .catch((e) => {
        if (id !== request.current) return;
        setListing(null);
        setError(message(e));
      });
  }, [base, path]);
  return (
    <section aria-label="Volume files">
      <h3>Files on the Host</h3>
      <div className="host-path">
        <button
          className="icon-button"
          aria-label="Parent directory"
          disabled={path === root}
          onClick={() => setPath(path.replace(/\/[^/]+$/, "") || root)}
        >
          <ArrowUp size={16} />
        </button>
        <code>{path}</code>
      </div>
      <ErrorBox error={error} />
      {listing && (
        <TableWrap>
          <table aria-label="Host files">
            <thead>
              <tr>
                <th>NAME</th>
                <th>SIZE</th>
                <th>MODIFIED</th>
              </tr>
            </thead>
            <tbody>
              {listing.entries.map((e) => (
                <tr key={e.name}>
                  <td>
                    {e.type === "directory" ? (
                      <button
                        className="host-entry"
                        onClick={() => setPath(listing.path + "/" + e.name)}
                      >
                        <Folder size={16} />
                        {e.name}
                      </button>
                    ) : (
                      <span className="host-entry">
                        {e.type === "symlink" ? (
                          <Link2 size={16} />
                        ) : (
                          <File size={16} />
                        )}
                        {e.name}
                      </span>
                    )}
                  </td>
                  <td>{e.type === "file" ? bytes(e.size) : "—"}</td>
                  <td>{e.modified ? formatDateTime(e.modified) : "—"}</td>
                </tr>
              ))}
            </tbody>
          </table>
          {listing.entries.length === 0 && (
            <p className="muted">This directory is empty.</p>
          )}
        </TableWrap>
      )}
    </section>
  );
}

// Volumes lists, creates, inspects and removes Docker volumes and attaches
// them to containers.
export default function Volumes({
  environments,
  selected,
  onSelect,
  user,
  onConnect,
}: {
  environments: Environment[];
  selected: string;
  onSelect: (id: string) => void;
  user: User;
  // onConnect opens Add Environment, for those who may add one.
  onConnect?: () => void;
}) {
  const admin = user.role === "admin";
  const withHosts = serves(useEdition(), "hosts");
  const base = `/environments/${selected}/volumes`;
  const [sizes, setSizes] = useRemembered(
      "volumes:" + selected + ":sizes",
      false,
    ),
    [containers, setContainers] = useState<Container[]>([]),
    [creating, setCreating] = useState(false),
    [viewing, setViewing] = useState<Volume | null>(null),
    [browsing, setBrowsing] = useState(false),
    [attaching, setAttaching] = useState<Volume | null>(null),
    [attachment, setAttachment] = useState({
      container: "",
      target: "",
      readOnly: false,
    }),
    [removing, setRemoving] = useState<Volume | null>(null),
    [pruning, setPruning] = useState(false),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  // The page cache shows the last list at once and reads it again when the
  // Server's volumes or containers change (lib/pagecache.ts). Measured sizes
  // are read again only when asked for, or after a change made here.
  const read = useList<Volume[]>(
    selected ? base + (sizes ? "?sizes=true" : "") : null,
    { keep: selected, maxAge: sizes ? 600_000 : undefined },
  );
  // No engines here may only mean the app has not read them yet.
  const known = useKnownList(environments, "/environments", isEngine);
  const volumes = read.data ?? [],
    loading = read.phase === "loading" || read.refreshing,
    load = read.reload;
  useScrollMemory("volumes:" + selected, volumes.length > 0);
  useEffect(
    () =>
      setViewing((v) =>
        v ? (volumes.find((n) => n.name === v.name) ?? null) : null,
      ),
    [read.data],
  );
  // Host management is admin-only; it lets admins browse local volumes,
  // where the edition runs it (not in WeSecureIt). The Hosts page reads the
  // same, so it is usually cached.
  const host = useCached<HostDetails>(
    admin && selected && withHosts ? `/environments/${selected}/host` : null,
  );
  const hostFiles =
    !!host.data?.management.enabled && !!host.data.management.available;
  async function act(fn: () => Promise<unknown>, done: string) {
    setBusy(true);
    try {
      await fn();
      if (done) setNotice(done);
      setError("");
      await load();
      return true;
    } catch (e) {
      setError(message(e));
      return false;
    } finally {
      setBusy(false);
    }
  }
  async function openAttach(v: Volume) {
    setAttaching(v);
    setAttachment({ container: "", target: "", readOnly: false });
    try {
      const result = await cachedRead<Container[]>(
        `/environments/${selected}/containers`,
      );
      setContainers(result);
      setAttachment((a) => ({
        ...a,
        container: result[0]?.Names[0]?.replace(/^\//, "") ?? "",
      }));
    } catch (e) {
      setError(message(e));
    }
  }
  const serverName = environments.find((e) => e.id === selected)?.name;
  const removal = {
    kind: "Volume",
    names: removing ? [short(removing.name, removing.anonymous)] : [],
    on: serverName,
  };
  const browsable = (v: Volume) =>
    hostFiles && v.driver === "local" && v.mountpoint.startsWith("/");
  if (known.phase !== "loaded")
    return (
      <>
        <SectionTitle
          helpDoc="containers"
          eyebrow="STORAGE"
          title="Volumes"
          description="Data your containers keep between restarts and replacements."
        />
        <ListState
          read={known}
          loading="Loading environments…"
          empty={
            <Empty
              title="Connect an Environment First"
              action={
                onConnect && <AddEnvironment onClick={onConnect} primary />
              }
            >
              No Docker engine is connected yet.
            </Empty>
          }
        />
      </>
    );
  return (
    <>
      <SectionTitle
        helpDoc="containers"
        eyebrow="STORAGE"
        title="Volumes"
        description="Data your containers keep between restarts and replacements."
        action={
          admin && (
            <div className="button-row">
              <button className="primary" onClick={() => setCreating(true)}>
                <Plus size={18} />
                Create Volume
              </button>
              <DangerGroup>
                <button
                  className="danger"
                  disabled={busy}
                  onClick={() => setPruning(true)}
                >
                  Remove Unused
                </button>
              </DangerGroup>
            </div>
          )
        }
      />
      <div className="toolbar">
        <select
          aria-label="Environment"
          value={selected}
          onChange={(e) => onSelect(e.target.value)}
        >
          {environments.map((e) => (
            <option key={e.id} value={e.id}>
              {e.name}
            </option>
          ))}
        </select>
        <button
          aria-label="Refresh volumes"
          disabled={loading}
          onClick={() => void load()}
        >
          <RefreshCw size={17} />
        </button>
        {!sizes && (
          <button disabled={loading} onClick={() => setSizes(true)}>
            Measure Sizes
          </button>
        )}
      </div>
      <ErrorBox error={error} />
      <ReadStatus read={read} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <TableWrap>
        <table aria-label="Volumes">
          <thead>
            <tr>
              <th>VOLUME</th>
              <th>USED BY</th>
              <th className="numeric">SIZE</th>
              <th>ACTIONS</th>
            </tr>
          </thead>
          <tbody>
            {volumes.map((v) => (
              <tr key={v.name}>
                <td>
                  <CellStack
                    primary={
                      <strong title={v.name}>
                        {short(v.name, v.anonymous)}
                      </strong>
                    }
                    lines={[
                      {
                        label: "Driver",
                        value: joinShown([
                          v.driver,
                          v.scope,
                          v.anonymous && "anonymous",
                        ]),
                      },
                      { label: "Mountpoint", value: v.mountpoint, mono: true },
                    ]}
                  />
                </td>
                <td>
                  {v.containers.length ? (
                    <span className="cell-stack">
                      <Badge tone="good">
                        {v.containers.length === 1
                          ? "1 container"
                          : `${v.containers.length} containers`}
                      </Badge>
                      <CellLine label="Containers">
                        {v.containers.map((c) => c.name).join(", ")}
                      </CellLine>
                    </span>
                  ) : (
                    <Badge>Unused</Badge>
                  )}
                </td>
                <td className="numeric">{v.size >= 0 ? bytes(v.size) : "—"}</td>
                <td>
                  <ActionGroup
                    target={v.name}
                    main={[
                      {
                        label: "Details",
                        onSelect: () => {
                          setBrowsing(false);
                          setViewing(v);
                        },
                      },
                      ...(admin
                        ? [{ label: "Attach", onSelect: () => openAttach(v) }]
                        : []),
                    ]}
                    more={
                      admin
                        ? [
                            {
                              label: "Remove",
                              icon: Trash2,
                              danger: true,
                              onSelect: () => setRemoving(v),
                            },
                          ]
                        : []
                    }
                  />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        <ListState
          read={read}
          status={false}
          loading={
            <LoadingPlaceholder
              label="Loading volumes…"
              headers={false}
              inset
            />
          }
          empty={
            <Empty
              title="No Volumes"
              action={
                admin ? (
                  <button type="button" onClick={() => setCreating(true)}>
                    Create Volume
                  </button>
                ) : undefined
              }
            >
              <HelpTip as="span" doc="containers">
                Create a volume, or deploy a container with a named volume.
              </HelpTip>
            </Empty>
          }
        />
      </TableWrap>
      {creating && (
        <CreateVolume
          base={base}
          onClose={() => setCreating(false)}
          onCreated={(name) => {
            setNotice(`Volume ${name} created.`);
            void load();
          }}
        />
      )}
      {viewing && (
        <Modal
          title={`Volume ${short(viewing.name, viewing.anonymous)}`}
          onClose={() => setViewing(null)}
          wide
        >
          <dl className="network-facts">
            <dt>Name</dt>
            <dd className="mono">{viewing.name}</dd>
            <dt>Driver</dt>
            <dd>
              {viewing.driver} · {viewing.scope}
            </dd>
            <dt>Mountpoint</dt>
            <dd className="mono">{viewing.mountpoint || "—"}</dd>
            <dt>Created</dt>
            <dd>{viewing.created ? formatDateTime(viewing.created) : "—"}</dd>
            <dt>Options</dt>
            <dd className="mono">{list(viewing.options)}</dd>
            <dt>Labels</dt>
            <dd className="mono">{list(viewing.labels)}</dd>
          </dl>
          <table aria-label="Containers using this volume">
            <thead>
              <tr>
                <th>CONTAINER</th>
                <th>MOUNTED AT</th>
                <th>STATE</th>
              </tr>
            </thead>
            <tbody>
              {viewing.containers.map((c) => (
                <tr key={c.id + c.target}>
                  <td>{c.name}</td>
                  <td className="mono">
                    {c.target}
                    {c.readOnly && " (read-only)"}
                  </td>
                  <td>{c.state}</td>
                </tr>
              ))}
            </tbody>
          </table>
          {viewing.containers.length === 0 && (
            <p className="muted">No containers use this volume.</p>
          )}
          {browsable(viewing) &&
            (browsing ? (
              <HostFiles
                base={`/environments/${selected}/host`}
                root={viewing.mountpoint}
              />
            ) : (
              <div className="form-actions">
                <button onClick={() => setBrowsing(true)}>
                  Browse Files on the Host
                </button>
              </div>
            ))}
        </Modal>
      )}
      {attaching && (
        <Modal
          title={`Attach ${short(attaching.name, attaching.anonymous)}`}
          onClose={() => setAttaching(null)}
        >
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void act(
                () =>
                  api(base + "/" + attaching.name + "/attach", "POST", {
                    container: attachment.container,
                    target: attachment.target,
                    readOnly: attachment.readOnly,
                  }),
                `Replacing ${attachment.container} to mount ${short(attaching.name, attaching.anonymous)} at ${attachment.target}. Follow it in Executions.`,
              ).then((ok) => ok && setAttaching(null));
            }}
          >
            <p className="muted">
              The container is replaced with the same settings plus this mount,
              and restarts if it was running.
            </p>
            <Field label="Container">
              <select
                value={attachment.container}
                onChange={(e) =>
                  setAttachment({ ...attachment, container: e.target.value })
                }
              >
                {containers.map((c) => {
                  const name = c.Names[0]?.replace(/^\//, "") ?? c.Id;
                  return (
                    <option key={c.Id} value={name}>
                      {name}
                    </option>
                  );
                })}
              </select>
            </Field>
            <Field label="Path in the container" hint="Such as /data.">
              <input
                required
                value={attachment.target}
                onChange={(e) =>
                  setAttachment({ ...attachment, target: e.target.value })
                }
              />
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={attachment.readOnly}
                onChange={(e) =>
                  setAttachment({ ...attachment, readOnly: e.target.checked })
                }
              />
              Read-only
            </label>
            <div className="form-actions">
              <button type="button" onClick={() => setAttaching(null)}>
                Cancel
              </button>
              <button
                className="primary"
                disabled={busy || !attachment.container}
              >
                Attach and Replace
              </button>
            </div>
          </form>
        </Modal>
      )}
      {removing && (
        <Modal
          title={targetTitle("Remove", removal)}
          onClose={() => setRemoving(null)}
        >
          <TargetScope target={removal} />
          <p>
            {removing.containers.length
              ? `Used by ${removing.containers.map((c) => c.name).join(", ")}; remove those containers first.`
              : "No containers use this volume. Its data is deleted and cannot be recovered."}
          </p>
          <div className="form-actions">
            <button onClick={() => setRemoving(null)}>Cancel</button>
            <button
              className="danger"
              disabled={busy}
              onClick={() =>
                void act(
                  () =>
                    api(
                      base + "/" + encodeURIComponent(removing.name),
                      "DELETE",
                    ),
                  `Removed ${short(removing.name, removing.anonymous)}.`,
                ).then(() => setRemoving(null))
              }
            >
              Remove Volume
            </button>
          </div>
        </Modal>
      )}
      {pruning && (
        <Modal
          title={
            "Remove Unused Volumes" +
            (serverName ? " on " + serverName : "") +
            "?"
          }
          onClose={() => setPruning(false)}
        >
          <p>
            Volumes no container uses are deleted with their data. Docker
            removes only anonymous volumes unless you include named ones.
          </p>
          <div className="form-actions">
            <button onClick={() => setPruning(false)}>Cancel</button>
            {[false, true].map((all) => (
              <button
                key={String(all)}
                className="danger"
                disabled={busy}
                onClick={() =>
                  void act(async () => {
                    const r = await api<{
                      removed: string[];
                      spaceReclaimed: number;
                    }>(base + "/prune", "POST", { all });
                    setNotice(
                      r.removed.length
                        ? `Removed ${r.removed.length} volume(s), freeing ${bytes(r.spaceReclaimed)}.`
                        : "No unused volumes.",
                    );
                  }, "").then(() => setPruning(false))
                }
              >
                {all ? "Remove All Unused" : "Remove Anonymous"}
              </button>
            ))}
          </div>
        </Modal>
      )}
    </>
  );
}
