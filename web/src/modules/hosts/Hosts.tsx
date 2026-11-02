import { useEffect, useRef, useState } from "react";
import { PackagePlans } from "./PackagePlans";
import { ServerTeleport } from "../teleport/ServerTeleport";
import {
  ArrowUp,
  Download,
  File,
  Folder,
  HardDrive,
  Link2,
  RefreshCw,
  ShieldAlert,
  ShieldCheck,
} from "lucide-react";
import {
  api,
  message,
  type Disk,
  type Environment,
  type HostDetails,
  type HostFile,
  type HostListing,
  type PCIDevice,
} from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Modal,
  SectionTitle,
} from "../../components/ui";

type Tab = "files" | "devices" | "disks";
const tabs: [Tab, string][] = [
  ["files", "Filesystem"],
  ["devices", "PCI Devices"],
  ["disks", "Physical Disks"],
];
export function bytes(n: number) {
  if (!n) return "0 B";
  const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
  const i = Math.min(
    units.length - 1,
    Math.floor(Math.log(n) / Math.log(1024)),
  );
  return (n / 1024 ** i).toFixed(i ? 1 : 0) + " " + units[i];
}
const parent = (p: string) => p.replace(/\/[^/]+\/?$/, "") || "/";
const join = (p: string, name: string) => (p === "/" ? "" : p) + "/" + name;
function List({ items }: { items: string[] }) {
  return items.length ? (
    <div className="tags">
      {items.map((i) => (
        <span key={i}>{i}</span>
      ))}
    </div>
  ) : (
    <span className="muted">None reported</span>
  );
}

export default function Hosts({
  environments,
  selected,
  onSelect,
  admin,
}: {
  environments: Environment[];
  selected: string;
  onSelect: (id: string) => void;
  admin: boolean;
}) {
  const [details, setDetails] = useState<HostDetails | null>(null),
    [error, setError] = useState(""),
    [loading, setLoading] = useState(false),
    [busy, setBusy] = useState(false),
    [confirm, setConfirm] = useState(false),
    [tab, setTab] = useState<Tab>("files"),
    [path, setPath] = useState("/"),
    [listing, setListing] = useState<HostListing | null>(null),
    [devices, setDevices] = useState<PCIDevice[] | null>(null),
    [disks, setDisks] = useState<Disk[] | null>(null),
    [hostError, setHostError] = useState("");
  const base = "/environments/" + selected + "/host";
  const enabled = admin && !!details?.management.enabled;
  // Responses for a previous environment, path or tab are discarded.
  const detailRequest = useRef(0),
    hostRequest = useRef(0);
  async function load() {
    if (!selected) return;
    const id = ++detailRequest.current;
    setLoading(true);
    try {
      const result = await api<HostDetails>(base);
      if (id !== detailRequest.current) return;
      setDetails(result);
      setError("");
    } catch (e) {
      if (id !== detailRequest.current) return;
      setDetails(null);
      setError(message(e));
    } finally {
      if (id === detailRequest.current) setLoading(false);
    }
  }
  async function loadHost() {
    const id = ++hostRequest.current;
    setHostError("");
    try {
      if (tab === "files") {
        const result = await api<HostListing>(
          base + "/files?path=" + encodeURIComponent(path),
        );
        if (id === hostRequest.current) setListing(result);
      } else if (tab === "devices") {
        const result = await api<PCIDevice[]>(base + "/devices");
        if (id === hostRequest.current) setDevices(result);
      } else {
        const result = await api<Disk[]>(base + "/disks");
        if (id === hostRequest.current) setDisks(result);
      }
    } catch (e) {
      if (id === hostRequest.current) setHostError(message(e));
    }
  }
  useEffect(() => {
    setDetails(null);
    setListing(null);
    setDevices(null);
    setDisks(null);
    setPath("/");
    setHostError("");
    void load();
  }, [selected]);
  useEffect(() => {
    if (enabled) void loadHost();
  }, [enabled, tab, selected, path]);
  async function setManagement(on: boolean) {
    setBusy(true);
    setError("");
    try {
      await api(base + "/settings", "PUT", { enabled: on });
      setConfirm(false);
      setListing(null);
      setDevices(null);
      setDisks(null);
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function download(name: string) {
    setHostError("");
    try {
      const file = await api<HostFile>(
        base +
          "/files/content?path=" +
          encodeURIComponent(join(listing?.path || path, name)),
      );
      const raw = atob(file.content),
        data = new Uint8Array(raw.length);
      for (let i = 0; i < raw.length; i++) data[i] = raw.charCodeAt(i);
      const url = URL.createObjectURL(
        new Blob([data], { type: "application/octet-stream" }),
      );
      const link = document.createElement("a");
      link.href = url;
      link.download = file.name;
      link.click();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    } catch (e) {
      setHostError(message(e));
    }
  }
  const facts: [string, string][] = details
    ? [
        ["Hostname", details.hostname],
        ["Operating system", details.operatingSystem],
        ["Kernel", details.kernel],
        ["Architecture", details.architecture],
        ["CPUs", String(details.cpus)],
        ["Memory", bytes(details.memory)],
        ["Engine", details.engine + " " + details.engineVersion],
        ["API version", details.apiVersion],
        ["Storage driver", details.storageDriver],
        ["Logging driver", details.loggingDriver],
        [
          "Cgroup",
          [
            details.cgroupDriver,
            details.cgroupVersion && "v" + details.cgroupVersion,
          ]
            .filter(Boolean)
            .join(" · "),
        ],
        ["Root directory", details.rootDir],
        ...(details.status
          ? ([
              [
                "Up for",
                uptime(details.status.uptimeSeconds) +
                  " · since " +
                  new Date(details.status.bootTime).toLocaleString(),
              ],
              [
                "Restart",
                details.status.rebootRequired ? "Needed" : "Not needed",
              ],
            ] as [string, string][])
          : []),
      ]
    : [];
  return (
    <>
      <SectionTitle
        eyebrow="YOUR MACHINES"
        title="Hosts"
        description="What each engine runs on, and the hardware underneath it."
      />
      {environments.length === 0 ? (
        <Empty title="Connect an Environment First">
          Host details appear here once an engine is connected.
        </Empty>
      ) : (
        <>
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
              aria-label="Refresh host details"
              onClick={load}
              disabled={loading}
            >
              <RefreshCw size={17} className={loading ? "spin" : ""} />
            </button>
          </div>
          <ErrorBox error={error} />
          {details && (
            <>
              <section className="panel host-facts" aria-label="Host details">
                <dl>
                  {facts.map(([label, value]) => (
                    <div key={label}>
                      <dt>{label}</dt>
                      <dd className={label === "Root directory" ? "mono" : ""}>
                        {value || "—"}
                      </dd>
                    </div>
                  ))}
                </dl>
              </section>
              {details.status?.rebootRequired && (
                <p className="notice" role="note" aria-label="Restart needed">
                  This Server needs a restart:{" "}
                  {details.status.rebootReasons.join("; ")}.
                  {details.status.rebootPackages.length > 0 &&
                    " Waiting on: " +
                      details.status.rebootPackages.join(", ") +
                      "."}
                </p>
              )}
              {admin && details.management.enabled && selected && (
                <PackageUpdates environment={selected} />
              )}
              {admin && selected && <ServerTeleport serverId={selected} />}
              <div className="host-columns">
                <section className="panel">
                  <div className="panel-heading">
                    <h2>Plugins</h2>
                  </div>
                  <dl className="host-list">
                    <dt>Volume</dt>
                    <dd>
                      <List items={details.plugins.volume} />
                    </dd>
                    <dt>Network</dt>
                    <dd>
                      <List items={details.plugins.network} />
                    </dd>
                    <dt>Logging</dt>
                    <dd>
                      <List items={details.plugins.log} />
                    </dd>
                    <dt>Authorization</dt>
                    <dd>
                      <List items={details.plugins.authorization} />
                    </dd>
                    <dt>Installed</dt>
                    <dd>
                      {details.plugins.managed.length ? (
                        details.plugins.managed.map((p) => (
                          <div className="host-plugin" key={p.name}>
                            <strong className="mono">{p.name}</strong>
                            <Badge tone={p.enabled ? "good" : "neutral"}>
                              {p.enabled ? "Enabled" : "Disabled"}
                            </Badge>
                            <small>{p.types.join(", ")}</small>
                          </div>
                        ))
                      ) : (
                        <span className="muted">No managed plugins</span>
                      )}
                    </dd>
                  </dl>
                </section>
                <section className="panel">
                  <div className="panel-heading">
                    <h2>Engine</h2>
                  </div>
                  <dl className="host-list">
                    <dt>Runtimes</dt>
                    <dd>
                      <List items={details.runtimes} />
                      {details.defaultRuntime && (
                        <small>Default: {details.defaultRuntime}</small>
                      )}
                    </dd>
                    <dt>Storage</dt>
                    <dd>
                      {details.driverStatus.length ? (
                        details.driverStatus.map(([k, v]) => (
                          <small key={k}>
                            {k}: <span className="mono">{v}</span>
                          </small>
                        ))
                      ) : (
                        <span className="muted">No driver status</span>
                      )}
                    </dd>
                    <dt>Security</dt>
                    <dd>
                      <List
                        items={details.securityOptions.map((s) =>
                          s.replace(/^name=/, ""),
                        )}
                      />
                    </dd>
                    <dt>Inventory</dt>
                    <dd>
                      {details.containers} containers · {details.images} images
                    </dd>
                  </dl>
                </section>
              </div>
              {admin && (
                <section className="panel host-management">
                  <div className="panel-heading">
                    <h2>Host Management</h2>
                    <Badge
                      tone={details.management.enabled ? "warn" : "neutral"}
                    >
                      {details.management.enabled ? "Enabled" : "Disabled"}
                    </Badge>
                  </div>
                  <div className="host-switch">
                    {details.management.enabled ? (
                      <ShieldAlert size={22} />
                    ) : (
                      <ShieldCheck size={22} />
                    )}
                    <p>
                      {details.management.available
                        ? "Read-only access to this Server's filesystem, PCI devices and physical disks. Off by default; the agent must also run with -host-root. File downloads are recorded in Activity."
                        : details.management.reason + "."}
                    </p>
                    {details.management.available &&
                      (details.management.enabled ? (
                        <button
                          disabled={busy}
                          onClick={() => setManagement(false)}
                        >
                          Disable
                        </button>
                      ) : (
                        <button
                          className="primary"
                          disabled={busy}
                          onClick={() => setConfirm(true)}
                        >
                          Enable
                        </button>
                      ))}
                  </div>
                  {enabled && (
                    <>
                      <div className="host-tabs" role="tablist">
                        {tabs.map(([id, label]) => (
                          <button
                            key={id}
                            role="tab"
                            aria-selected={tab === id}
                            className={tab === id ? "active" : ""}
                            onClick={() => setTab(id)}
                          >
                            {label}
                          </button>
                        ))}
                        <button
                          className="icon-button"
                          aria-label="Reload host data"
                          onClick={loadHost}
                        >
                          <RefreshCw size={16} />
                        </button>
                      </div>
                      <ErrorBox error={hostError} />
                      {tab === "files" && listing && (
                        <>
                          <div className="host-path">
                            <button
                              className="icon-button"
                              aria-label="Parent directory"
                              disabled={path === "/"}
                              onClick={() => setPath(parent(path))}
                            >
                              <ArrowUp size={16} />
                            </button>
                            <code>{path}</code>
                          </div>
                          {listing.truncated && (
                            <p className="notice">
                              Showing the first {listing.entries.length}{" "}
                              entries.
                            </p>
                          )}
                          <div className="table-wrap">
                            <table>
                              <thead>
                                <tr>
                                  <th>NAME</th>
                                  <th>SIZE</th>
                                  <th>MODIFIED</th>
                                  <th>MODE</th>
                                  <th aria-label="Actions" />
                                </tr>
                              </thead>
                              <tbody>
                                {listing.entries.map((e) => (
                                  <tr key={e.name}>
                                    <td>
                                      {e.type === "directory" ? (
                                        <button
                                          className="host-entry"
                                          onClick={() =>
                                            setPath(join(listing.path, e.name))
                                          }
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
                                          {e.target && (
                                            <small className="mono">
                                              → {e.target}
                                            </small>
                                          )}
                                        </span>
                                      )}
                                    </td>
                                    <td>
                                      {e.type === "file" ? bytes(e.size) : "—"}
                                    </td>
                                    <td>
                                      {e.modified
                                        ? new Date(e.modified).toLocaleString()
                                        : "—"}
                                    </td>
                                    <td className="mono">{e.mode}</td>
                                    <td>
                                      {e.type === "file" && (
                                        <button
                                          className="icon-button"
                                          aria-label={"Download " + e.name}
                                          title="Download"
                                          onClick={() => download(e.name)}
                                        >
                                          <Download size={16} />
                                        </button>
                                      )}
                                    </td>
                                  </tr>
                                ))}
                              </tbody>
                            </table>
                            {listing.entries.length === 0 && (
                              <p className="muted host-empty">
                                This directory is empty.
                              </p>
                            )}
                          </div>
                        </>
                      )}
                      {tab === "devices" && devices && (
                        <div className="table-wrap">
                          <table>
                            <thead>
                              <tr>
                                <th>ADDRESS</th>
                                <th>CLASS</th>
                                <th>DEVICE</th>
                                <th>DRIVER</th>
                              </tr>
                            </thead>
                            <tbody>
                              {devices.map((d) => (
                                <tr key={d.address}>
                                  <td className="mono">{d.address}</td>
                                  <td>{d.className || d.class}</td>
                                  <td>
                                    <strong>
                                      {d.deviceName || "Device " + d.deviceId}
                                    </strong>
                                    <small>
                                      {d.vendorName || "Vendor " + d.vendorId}{" "}
                                      <span className="mono">
                                        [{d.vendorId}:{d.deviceId}]
                                      </span>
                                    </small>
                                  </td>
                                  <td className="mono">{d.driver || "—"}</td>
                                </tr>
                              ))}
                            </tbody>
                          </table>
                          {devices.length === 0 && (
                            <p className="muted host-empty">
                              No PCI devices reported.
                            </p>
                          )}
                        </div>
                      )}
                      {tab === "disks" && disks && (
                        <div className="table-wrap">
                          <table>
                            <thead>
                              <tr>
                                <th>DISK</th>
                                <th>SIZE</th>
                                <th>TYPE</th>
                                <th>PARTITIONS</th>
                              </tr>
                            </thead>
                            <tbody>
                              {disks.map((d) => (
                                <tr key={d.name}>
                                  <td>
                                    <strong className="host-entry">
                                      <HardDrive size={16} />
                                      {d.path}
                                    </strong>
                                    <small>
                                      {[d.vendor, d.model]
                                        .filter(Boolean)
                                        .join(" ") || "Unknown model"}
                                      {d.serial && " · " + d.serial}
                                    </small>
                                  </td>
                                  <td>{bytes(d.sizeBytes)}</td>
                                  <td>
                                    {d.rotational ? "HDD" : "SSD"}
                                    {d.transport &&
                                      " · " + d.transport.toUpperCase()}
                                    {d.removable && " · removable"}
                                  </td>
                                  <td>
                                    {d.partitions.length
                                      ? d.partitions
                                          .map(
                                            (p) =>
                                              p.name +
                                              " (" +
                                              bytes(p.sizeBytes) +
                                              ")",
                                          )
                                          .join(", ")
                                      : "—"}
                                  </td>
                                </tr>
                              ))}
                            </tbody>
                          </table>
                          {disks.length === 0 && (
                            <p className="muted host-empty">
                              No physical disks reported.
                            </p>
                          )}
                        </div>
                      )}
                    </>
                  )}
                </section>
              )}
            </>
          )}
        </>
      )}
      {confirm && (
        <Modal
          title="Enable Host Management?"
          onClose={() => setConfirm(false)}
        >
          <p>
            Administrators will be able to browse and download files from this
            Server's filesystem, and see its PCI devices and disks. Host files
            can contain credentials. Access is read-only and downloads are
            recorded in Activity.
          </p>
          <div className="form-actions">
            <button onClick={() => setConfirm(false)}>Cancel</button>
            <button
              className="primary"
              disabled={busy}
              onClick={() => setManagement(true)}
            >
              {busy ? "Enabling…" : "Enable Host Management"}
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}

// uptime describes how long a host has been up, to the minute.
function uptime(seconds: number) {
  const days = Math.floor(seconds / 86400),
    hours = Math.floor((seconds % 86400) / 3600),
    minutes = Math.floor((seconds % 3600) / 60);
  return [days && days + "d", (days || hours) && hours + "h", minutes + "m"]
    .filter(Boolean)
    .join(" ");
}

type UpdateCheck = {
  distribution: string;
  manager: string;
  updates: {
    name: string;
    current: string;
    available: string;
    repository: string;
    security: boolean;
  }[];
  security: number;
  rebootRequired: boolean;
  rebootReasons: string[];
  metadataAt: string | null;
  checkedAt: string;
  command: string;
  evidence: string;
  error?: string;
};

const refresh: Record<string, string> = {
  apt: "apt update",
  dnf: "dnf makecache",
  apk: "apk update",
  zypper: "zypper refresh",
};

// PackageUpdates lists a server's pending package updates, as its package
// manager reports them from its cached package lists, with how old those
// lists are.
function PackageUpdates({ environment }: { environment: string }) {
  const [check, setCheck] = useState<UpdateCheck | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    setCheck(null);
    void api<UpdateCheck>(`/environments/${environment}/host/updates`)
      .then(setCheck)
      .catch(() => {});
  }, [environment]);
  async function run() {
    setBusy(true);
    try {
      setCheck(
        await api<UpdateCheck>(
          `/environments/${environment}/host/updates/check`,
          "POST",
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const age = check?.metadataAt
    ? (Date.now() - new Date(check.metadataAt).getTime()) / 86400000
    : null;
  return (
    <section className="panel" aria-label="Package updates">
      <div className="panel-heading">
        <h2>Package Updates</h2>
        <button disabled={busy} onClick={() => void run()}>
          {busy ? "Checking…" : "Check for Updates"}
        </button>
      </div>
      <ErrorBox error={error} />
      {!check && (
        <p className="muted">
          Not checked yet. Checking lists pending updates with the Server's
          package manager, from its package lists, changing nothing.
        </p>
      )}
      {check && (
        <>
          <p>
            <strong>{check.distribution || "Unknown system"}</strong>
            {check.manager && " · " + check.manager} · checked{" "}
            {new Date(check.checkedAt).toLocaleString()}
          </p>
          {check.error ? (
            <p className="notice" role="note">
              {check.error}
            </p>
          ) : (
            <p>
              {check.updates.length === 0
                ? "Up to date."
                : `${check.updates.length} updates pending${check.security ? `, ${check.security} for security` : ""}.`}
              {check.rebootRequired && " A restart is needed."}
            </p>
          )}
          {age !== null && (
            <p
              className={age > 7 ? "notice" : "muted"}
              role="note"
              aria-label="Package lists age"
            >
              Package lists refreshed{" "}
              {new Date(check.metadataAt!).toLocaleString()}
              {age > 7 &&
                ` — ${Math.floor(age)} days ago. Refresh them on the Server (${refresh[check.manager] ?? "with its package manager"}) for current results.`}
            </p>
          )}
          {check.updates.length > 0 && (
            <div className="table-wrap">
              <table aria-label="Pending updates">
                <thead>
                  <tr>
                    <th>PACKAGE</th>
                    <th>VERSION</th>
                    <th>FROM</th>
                  </tr>
                </thead>
                <tbody>
                  {check.updates.slice(0, 500).map((u) => (
                    <tr key={u.name}>
                      <td>
                        {u.name}{" "}
                        {u.security && <Badge tone="bad">Security</Badge>}
                      </td>
                      <td className="mono">
                        {u.current ? u.current + " → " : ""}
                        {u.available}
                      </td>
                      <td>{u.repository}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {!check.error && (
            <PackagePlans
              environment={environment}
              pending={check.updates}
              checkedAt={check.checkedAt}
              onChange={() =>
                void api<UpdateCheck>(
                  `/environments/${environment}/host/updates`,
                )
                  .then(setCheck)
                  .catch(() => {})
              }
            />
          )}
          <details>
            <summary>Evidence</summary>
            <pre className="mono" aria-label="Update check evidence">
              $ {check.command}
              {"\n"}
              {check.evidence}
            </pre>
          </details>
        </>
      )}
    </section>
  );
}
