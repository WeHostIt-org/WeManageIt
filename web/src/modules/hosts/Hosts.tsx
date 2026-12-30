import { useEffect, useRef, useState } from "react";
import { PackagePlans } from "./PackagePlans";
import { ServerTeleport } from "../teleport/ServerTeleport";
import FileManager from "../files/FileManager";
import { HardDrive, RefreshCw, ShieldAlert, ShieldCheck } from "lucide-react";
import { AgentServerProvider } from "../../components/AgentOptionBlock";
import AgentOptionsDialog from "../agents/AgentOptionsDialog";
import { parseBlock } from "../agents/agentOptions";
import {
  api,
  message,
  type Disk,
  type Environment,
  type HostDetails,
  type PCIDevice,
} from "../../lib/api";
import {
  AddEnvironment,
  Badge,
  Empty,
  ErrorBox,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { tabKeys } from "../../components/workspace";
import { isEngine, useKnownList, useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { StickyContext } from "../../components/StickyContext";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import { OpenView } from "../../lib/pagewidth";
import { currentEdition, serves } from "../../lib/edition";
import { HostHealthPanel } from "../hosthealth/HostHealth";

type Tab = "files" | "devices" | "disks";
const tabs: [Tab, string][] = [
  ["files", "Files"],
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
  onConnect,
}: {
  environments: Environment[];
  selected: string;
  onSelect: (id: string) => void;
  admin: boolean;
  // onConnect opens Add Environment, for those who may add one.
  onConnect?: () => void;
}) {
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [confirm, setConfirm] = useState(false),
    [tab, setTab] = useState<Tab>("files"),
    [devices, setDevices] = useState<PCIDevice[] | null>(null),
    [disks, setDisks] = useState<Disk[] | null>(null),
    [hostError, setHostError] = useState(""),
    [agentOptions, setAgentOptions] = useState(false);
  const toolbar = useRef<HTMLDivElement>(null);
  const serverName = environments.find((e) => e.id === selected)?.name;
  const base = "/environments/" + selected + "/host";
  // Responses for a previous environment or tab are discarded.
  const hostRequest = useRef(0);
  // The page cache shows the last details at once and reads them again when
  // the Server's host facts change (lib/pagecache.ts).
  const read = useList<HostDetails>(selected ? base : null);
  // None here may only mean the app has not read them yet.
  const known = useKnownList(environments, "/environments", isEngine);
  const details = read.data ?? null,
    loading = read.loading,
    load = read.reload;
  const enabled = admin && !!details?.management.enabled;
  async function loadHost() {
    const id = ++hostRequest.current;
    setHostError("");
    try {
      // The Files tab loads its own listing.
      if (tab === "files") return;
      if (tab === "devices") {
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
    setDevices(null);
    setDisks(null);
    setHostError("");
  }, [selected]);
  useEffect(() => {
    if (enabled) void loadHost();
  }, [enabled, tab, selected]);
  async function setManagement(on: boolean) {
    setBusy(true);
    setError("");
    try {
      await api(base + "/settings", "PUT", { enabled: on });
      setConfirm(false);
      setDevices(null);
      setDisks(null);
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const facts: [string, string][] = details
    ? [
        ...((details.engineError
          ? []
          : [
              ["Hostname", details.hostname],
              ["Operating System", details.operatingSystem],
              ["Kernel", details.kernel],
              ["Architecture", details.architecture],
              ["CPUs", String(details.cpus)],
              ["Memory", bytes(details.memory)],
              ["Engine", details.engine + " " + details.engineVersion],
              ["API Version", details.apiVersion],
              ["Storage Driver", details.storageDriver],
              ["Logging Driver", details.loggingDriver],
              [
                "Cgroup",
                [
                  details.cgroupDriver,
                  details.cgroupVersion && "v" + details.cgroupVersion,
                ]
                  .filter(Boolean)
                  .join(" · "),
              ],
              ["Root Directory", details.rootDir],
            ]) as [string, string][]),
        ...(details.status
          ? ([
              [
                "Up For",
                uptime(details.status.uptimeSeconds) +
                  " · since " +
                  formatDateTime(details.status.bootTime),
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
    <AgentServerProvider id={selected} name={serverName}>
      <SectionTitle
        helpDoc="hosts"
        eyebrow="YOUR MACHINES"
        title="Hosts"
        description="A host is the machine under an engine: its system, hardware, disks and network, rather than the containers on it."
      />
      {known.phase !== "loaded" ? (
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
              No engine is connected yet.
            </Empty>
          }
        />
      ) : (
        <>
          <div className="toolbar" ref={toolbar}>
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
              onClick={() => void load()}
              disabled={loading}
            >
              <RefreshCw size={17} className={loading ? "spin" : ""} />
            </button>
          </div>
          {serverName && (
            <StickyContext
              watch={toolbar}
              title={serverName}
              kind="Host"
              where={["Hosts"]}
            />
          )}
          <ErrorBox error={error} />
          <ListState
            read={read}
            loading={
              <LoadingPlaceholder label="Loading host details…" kind="card" />
            }
            empty={null}
          />
          {details && (
            <>
              {details.engineError && (
                <div className="notice" role="note">
                  No container engine answered on this Server, so there are no
                  engine details. That is expected without Docker; the
                  host&rsquo;s own settings still work.
                  <div className="help-text">{details.engineError}</div>
                </div>
              )}
              {facts.length > 0 && (
                <section className="panel host-facts" aria-label="Host details">
                  <dl>
                    {facts.map(([label, value]) => (
                      <div key={label}>
                        <dt>{label}</dt>
                        <dd
                          className={label === "Root Directory" ? "mono" : ""}
                        >
                          {value || "—"}
                        </dd>
                      </div>
                    ))}
                  </dl>
                </section>
              )}
              {details.status?.rebootRequired && (
                <div
                  className="notice restart-notice"
                  role="note"
                  aria-label="Restart needed"
                >
                  <strong>This Server needs a restart.</strong>
                  {details.status.rebootReasons.length > 0 && (
                    <ul>
                      {details.status.rebootReasons.map((r) => (
                        <li key={r}>{r}</li>
                      ))}
                    </ul>
                  )}
                  {details.status.rebootPackages.length > 0 && (
                    <details>
                      <summary>
                        Waiting on {details.status.rebootPackages.length}{" "}
                        {details.status.rebootPackages.length === 1
                          ? "package"
                          : "packages"}
                      </summary>
                      <ul className="mono">
                        {details.status.rebootPackages.map((p) => (
                          <li key={p}>{p}</li>
                        ))}
                      </ul>
                    </details>
                  )}
                </div>
              )}
              {selected && serves(currentEdition(), "observability") && (
                <HostHealthPanel
                  key={selected}
                  server={selected}
                  admin={admin}
                />
              )}
              {admin && details.management.enabled && selected && (
                <PackageUpdates environment={selected} />
              )}
              {admin && selected && <ServerTeleport serverId={selected} />}
              {!details.engineError && (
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
                        {details.containers} containers · {details.images}{" "}
                        images
                      </dd>
                    </dl>
                  </section>
                </div>
              )}
              {admin && (
                <section className="panel host-management">
                  <div className="panel-heading">
                    <h2>Host Management</h2>
                    <Badge
                      tone={details.management.enabled ? "warn" : "neutral"}
                    >
                      {details.management.enabled ? "Enabled" : "Disabled"}
                    </Badge>
                    {details.management.available && (
                      <button
                        type="button"
                        className="panel-heading-action"
                        onClick={() => setAgentOptions(true)}
                      >
                        Change Agent Options
                      </button>
                    )}
                  </div>
                  <div className="host-switch">
                    {details.management.enabled ? (
                      <ShieldAlert size={22} />
                    ) : (
                      <ShieldCheck size={22} />
                    )}
                    <p>
                      {details.management.available
                        ? "Browse and download this Server's files, and see its PCI devices and physical disks. The agent must also run with -host-root. Downloads and changes are recorded in Activity."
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
                      <div className="host-tabs">
                        {/* The tab list holds only tabs; Reload sits beside
                            it in the same row. */}
                        <div
                          className="host-tablist"
                          role="tablist"
                          aria-label="Host sections"
                        >
                          {tabs.map(([id, label]) => (
                            <button
                              key={id}
                              type="button"
                              role="tab"
                              aria-selected={tab === id}
                              tabIndex={tab === id ? 0 : -1}
                              onKeyDown={tabKeys}
                              className={tab === id ? "active" : ""}
                              onClick={() => setTab(id)}
                            >
                              {label}
                            </button>
                          ))}
                        </div>
                        {tab !== "files" && (
                          <button
                            type="button"
                            className="icon-button"
                            aria-label="Reload host data"
                            onClick={loadHost}
                          >
                            <RefreshCw size={16} />
                          </button>
                        )}
                      </div>
                      <ErrorBox error={hostError} />
                      {tab === "files" && <OpenView name="Hosts/Files" />}
                      {tab === "files" && (
                        <FileManager
                          key={selected}
                          environment={selected}
                          environmentName={
                            environments.find((e) => e.id === selected)?.name
                          }
                        />
                      )}
                      {tab === "devices" && devices && (
                        <TableWrap>
                          <table>
                            <thead>
                              <tr>
                                <th>Address</th>
                                <th>Class</th>
                                <th>Device</th>
                                <th>Driver</th>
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
                        </TableWrap>
                      )}
                      {tab === "disks" && disks && (
                        <TableWrap>
                          <table>
                            <thead>
                              <tr>
                                <th>Disk</th>
                                <th>Size</th>
                                <th>Type</th>
                                <th>Partitions</th>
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
                        </TableWrap>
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
            can contain credentials. Browsing and downloads are read-only unless
            Allow File Changes is turned on in the Files tab; downloads and
            changes are recorded in Activity.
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
      {agentOptions && (
        <AgentOptionsDialog
          server={selected}
          serverName={serverName}
          onClose={() => setAgentOptions(false)}
        />
      )}
    </AgentServerProvider>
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
          Not checked yet.{" "}
          <HelpTip as="span" doc="hosts" section="Package updates">
            Checking lists pending updates with the Server&rsquo;s package
            manager, changing nothing.
          </HelpTip>
        </p>
      )}
      {check && (
        <>
          <p>
            <strong>{check.distribution || "Unknown system"}</strong>
            {check.manager && " · " + check.manager} · checked{" "}
            {formatDateTime(check.checkedAt)}
          </p>
          {check.error && parseBlock(check.error) ? (
            <ErrorBox error={check.error} />
          ) : check.error ? (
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
              Package lists refreshed {formatDateTime(check.metadataAt!)}
              {age > 7 &&
                ` — ${Math.floor(age)} days ago. Refresh them on the Server (${refresh[check.manager] ?? "with its package manager"}) for current results.`}
            </p>
          )}
          {check.updates.length > 0 && (
            <TableWrap>
              <table aria-label="Pending updates">
                <thead>
                  <tr>
                    <th>Package</th>
                    <th>Version</th>
                    <th>From</th>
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
            </TableWrap>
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
