import { useState, type FormEvent, type ReactNode } from "react";
import ActionGroup from "../../components/ActionGroup";
import { HelpTip } from "../../components/HelpTip";
import { ListState } from "../../components/ListState";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Ago, Breadcrumbs, bytes, Facts } from "../../components/workspace";
import { SectionNav, type SectionGroup } from "../../components/SectionNav";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { pageHash } from "../../lib/workspaces";
import type { Person } from "./AddDevice";
import AssistPanel from "./AssistPanel";
import { FilesPart, TerminalPart } from "./ConnectParts";
import {
  Away,
  EventsLive,
  ProcessesLive,
  ServicesLive,
  TasksLive,
} from "./LiveParts";
import { UsersLive } from "./AccountParts";
import { ProgramsLive, RolesLive } from "./RoleParts";
import UpdatesPart from "./UpdatesPart";
import WindowsSecurity from "./WindowsSecurity";
import {
  deviceHash,
  deviceStates,
  policyKinds,
  policyStates,
  shareName,
  supportText,
  updatesText,
  type Detail,
  type Report,
  type Result,
  type Settings,
} from "./model";

const security: Record<string, { label: string; tone?: "good" | "warn" }> = {
  on: { label: "On", tone: "good" },
  partial: { label: "Some disks", tone: "warn" },
  off: { label: "Off", tone: "warn" },
  unknown: { label: "Not known" },
};
const forms: Record<string, string> = {
  laptop: "Laptop",
  desktop: "Desktop",
  server: "Server",
  virtual: "Virtual machine",
};

const openPart = () =>
  new URLSearchParams(location.hash.split("?")[1] ?? "").get("part") ??
  "overview";

// parts are the sections of a device's page: those its system and its agent
// have.
function parts(
  d: Detail,
  admin: boolean,
  settings: Settings | null,
  reload: () => void,
): SectionGroup[] {
  const w = d.inventory?.windows;
  // What runs now is for who may change the device, and never shows on a
  // personal one; a workstation's is its services and tasks.
  const live =
    d.osFamily === "windows" && d.canManage && d.ownership !== "personal";
  const server = live && d.profile !== "workstation";
  // A workstation shows only what its options share.
  const shares = (what: string) =>
    server || !!d.capabilities?.shares.includes(what);
  const now = (part: () => ReactNode) => () =>
    d.state === "online" ? part() : <Away d={d} />;
  return [
    {
      label: "Status",
      sections: [
        {
          id: "overview",
          label: "Overview",
          show: () => <Overview d={d} admin={admin} />,
        },
        ...(w
          ? [
              {
                id: "security",
                label: "Security",
                show: () => <WindowsSecurity d={d} w={w} />,
              },
            ]
          : []),
        {
          id: "policies",
          label: "Policies",
          badge: d.violations,
          show: () => <Policies results={d.policies} />,
        },
        ...(server
          ? [
              {
                id: "events",
                label: "Event Logs",
                show: now(() => <EventsLive d={d} />),
              },
            ]
          : []),
        {
          id: "network",
          label: "Network",
          show: () => <Network d={d} />,
        },
      ],
    },
    {
      label: "Maintain",
      sections: [
        {
          id: "updates",
          label: "Updates",
          badge: d.updates ?? 0,
          show: () => <UpdatesPart d={d} admin={admin} />,
        },
        {
          id: "services",
          label: "Services",
          show: () =>
            live && d.state === "online" ? (
              <ServicesLive d={d} />
            ) : (
              <Services d={d} />
            ),
        },
        ...(live
          ? [
              {
                id: "tasks",
                label: "Scheduled Tasks",
                show: now(() => <TasksLive d={d} />),
              },
            ]
          : []),
        ...(server
          ? [
              {
                id: "processes",
                label: "Processes",
                show: now(() => <ProcessesLive d={d} />),
              },
            ]
          : []),
        {
          id: "software",
          label: "Software",
          show: () => (
            <>
              {live && d.state === "online" && shares("packages") && (
                <ProgramsLive d={d} />
              )}
              <Software d={d} />
            </>
          ),
        },
        ...(server && w?.server
          ? [
              {
                id: "roles",
                label: "Roles",
                show: now(() => <RolesLive d={d} admin={admin} />),
              },
            ]
          : []),
        ...(live && shares("sessions") && !w?.domainController
          ? [
              {
                id: "accounts",
                label: "Accounts",
                show: now(() => <UsersLive d={d} admin={admin} />),
              },
            ]
          : []),
      ],
    },
    {
      label: "Connect",
      sections: d.canManage
        ? [
            ...(live && admin
              ? [
                  {
                    id: "terminal",
                    label: "Terminal",
                    show: now(() => <TerminalPart d={d} />),
                  },
                  {
                    id: "files",
                    label: "Files",
                    show: now(() => <FilesPart d={d} />),
                  },
                ]
              : []),
            {
              id: "assist",
              label: "Remote Assistance",
              show: () => (
                <AssistPanel
                  device={d}
                  settings={settings}
                  onChanged={reload}
                />
              ),
            },
          ]
        : [],
    },
  ];
}

// DevicePanel is one device: what it reported, its policies, and help at its
// screen.
export default function DevicePanel({
  id,
  admin,
  settings,
  onBack,
}: {
  id: string;
  admin: boolean;
  settings: Settings | null;
  onBack: () => void;
}) {
  const read = useList<Detail>("/devices/" + encodeURIComponent(id), {
    isEmpty: () => false,
  });
  const [part, setPart] = useState(openPart),
    [editing, setEditing] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const d = read.data;
  async function refresh() {
    setBusy(true);
    setError("");
    try {
      await api("/devices/" + id + "/refresh", "POST");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
      void read.retry();
    }
  }
  return (
    <>
      <Breadcrumbs
        items={[
          { label: "Devices", onClick: onBack },
          { label: d?.name ?? "Device" },
        ]}
      />
      <SectionTitle
        helpDoc="devices"
        eyebrow="DEVICE"
        title={d?.name ?? "Device"}
        description={d ? describe(d) : ""}
        action={
          d?.canManage ? (
            <ActionGroup
              target={d.name}
              variant="header"
              main={[
                {
                  label: busy ? "Reading…" : "Read Now",
                  disabled: busy,
                  onSelect: () => void refresh(),
                },
                { label: "Edit", onSelect: () => setEditing(true) },
              ]}
            />
          ) : undefined
        }
      />
      <ErrorBox error={error} />
      {editing && d && (
        <EditDevice
          device={d}
          admin={admin}
          onClose={() => setEditing(false)}
          onSaved={() => {
            setEditing(false);
            void read.retry();
          }}
        />
      )}
      <ListState read={read} loading="Loading the device" empty={null}>
        {d && (
          <SectionNav
            label={d.name}
            active={part}
            onChange={(id) => {
              setPart(id);
              history.replaceState(null, "", deviceHash(d.id, id));
            }}
            groups={parts(d, admin, settings, () => void read.retry())}
          />
        )}
      </ListState>
    </>
  );
}

const describe = (d: Detail) =>
  [
    d.ownership === "personal" ? "Personal" : "Company",
    d.profile === "workstation" ? "workstation" : "server",
  ].join(" ") +
  (d.user ? ` used by ${d.user}` : "") +
  (d.location ? `, ${d.location}` : "") +
  ".";

// Withheld says why a part of the report is not there: the device keeps it,
// or could not read it. A missing part never reads as "nothing".
function Withheld({ d, part }: { d: Detail; part: string }) {
  if (!d.inventory)
    return (
      <Empty title="Not Read Yet">
        {d.problem || "Core reads the device when it connects."}
      </Empty>
    );
  const failed = d.inventory.errors[part];
  return (
    <Empty title={failed ? "Could Not Be Read" : "Not Reported"}>
      {failed ||
        `${shareName(part)}: this device does not report it. That is set on the device.`}
    </Empty>
  );
}

const has = (r: Report | null, part: string) =>
  !!r && !r.withheld.includes(part) && !r.errors[part];

function Overview({ d, admin }: { d: Detail; admin: boolean }) {
  const r = d.inventory,
    w = r?.windows;
  const support = supportText(d.support);
  const state = deviceStates[d.state];
  const secure = (v: string) => {
    const s = security[v] ?? security.unknown;
    return <Badge tone={s.tone}>{s.label}</Badge>;
  };
  return (
    <>
      {d.state === "waiting" && (
        <p className="notice" role="status">
          This device waits for approval.{" "}
          {admin ? (
            <a href={pageHash("Servers")}>Approve it in Servers</a>
          ) : (
            "An administrator approves it in Servers."
          )}
        </p>
      )}
      {d.wanted && d.state !== "waiting" && (
        <p className="notice" role="status">
          The device is away. Core reads it when it connects.
        </p>
      )}
      {d.support?.state === "ended" && (
        <p className="notice" role="status">
          Windows on this computer no longer receives security updates.{" "}
          {w && !w.server && w.build < 22000 && !w.extendedUpdates
            ? "Enrol it in Extended Security Updates, or move it to Windows 11."
            : "Move it to a version that Microsoft supports."}
        </p>
      )}
      <section className="panel" aria-label="State">
        <h2>State</h2>
        <Facts
          items={[
            [
              "State",
              <>
                <Badge tone={state.tone}>{state.label}</Badge>{" "}
                {d.state === "away" && <Ago at={d.lastSeen} prefix="seen " />}
              </>,
            ],
            [
              "Last Report",
              d.inventoryAt ? <Ago at={d.inventoryAt} /> : "Not read yet",
            ],
            ["Problem", d.problem || undefined],
            ["Updates", updatesText(d)],
            [
              "Restart",
              d.restartNeeded
                ? ["Needed", ...(r?.system.restartWhy ?? [])].join(": ")
                : "Not needed",
            ],
            [
              "Security Updates Until",
              d.support ? (
                <Badge tone={support.tone}>{support.label}</Badge>
              ) : undefined,
            ],
            ["Disk Encryption", secure(d.diskEncryption)],
            ["Secure Boot", secure(d.secureBoot)],
            ["Groups", d.groups.map((g) => g.name).join(", ") || "None"],
          ]}
        />
        {r?.truncated && (
          <p className="muted">
            The report was cut to its size limit, so its lists are not complete.
          </p>
        )}
      </section>
      {r && (
        <section className="panel" aria-label="Hardware and system">
          <h2>Hardware and System</h2>
          <Facts
            items={[
              ["System", r.system.name],
              ...(w
                ? ([
                    [
                      "Version",
                      [
                        w.release,
                        `build ${w.build}.${w.revision}`,
                        w.core ? "Server Core" : "",
                      ]
                        .filter(Boolean)
                        .join(", "),
                    ],
                    [
                      "Domain",
                      w.domain
                        ? w.domain + (w.domainController ? " (controller)" : "")
                        : "Not joined",
                    ],
                  ] as [string, string][])
                : ([
                    ["Kernel", `${r.system.kernel} ${r.system.architecture}`],
                  ] as [string, string][])),
              ["Started", formatDateTime(r.system.bootTime)],
              [
                "Model",
                [r.hardware.vendor, r.hardware.model].filter(Boolean).join(" "),
              ],
              ["Kind", forms[r.hardware.form] ?? "Not known"],
              ["Serial Number", r.hardware.serial],
              ["Processor", `${r.hardware.cpu} (${r.hardware.cpus} threads)`],
              ["Memory", bytes(r.hardware.memoryBytes)],
              [
                "Battery",
                r.hardware.battery
                  ? `${r.hardware.battery.percent}%` +
                    (r.hardware.battery.healthPercent
                      ? `, ${r.hardware.battery.healthPercent}% of its first capacity`
                      : "")
                  : undefined,
              ],
              [
                "Disks",
                (r.hardware.disks ?? [])
                  .map((x) => `${x.model || x.name} ${bytes(x.sizeBytes)}`)
                  .join(", ") || "Not known",
              ],
              ...(w?.volumes ?? []).map((v): [string, string] => [
                "Drive " + v.drive,
                `${bytes(v.freeBytes)} free of ${bytes(v.sizeBytes)}` +
                  (v.label ? `, ${v.label}` : ""),
              ]),
            ]}
          />
        </section>
      )}
      {d.canManage && has(r, "sessions") && (
        <section className="panel" aria-label="Signed in">
          <h2>Signed In</h2>
          {r!.sessions.length ? (
            <ul className="device-findings">
              {r!.sessions.map((s, i) => (
                <li key={i}>
                  <strong>{s.user}</strong>, {s.kind}
                  {s.since && (
                    <>
                      , since <Ago at={s.since} />
                    </>
                  )}
                </li>
              ))}
            </ul>
          ) : (
            <p className="muted">Nobody was signed in.</p>
          )}
        </section>
      )}
      <section className="panel" aria-label="What Core may see and do">
        <h2>What Core May See and Do</h2>
        {d.capabilities ? (
          <Facts
            items={[
              [
                "Reports",
                d.profile === "workstation"
                  ? [
                      "Hardware, system and security",
                      ...d.capabilities.shares.map(shareName),
                    ].join(", ")
                  : "Everything a server reports",
              ],
              [
                "Keeps to Itself",
                r?.withheld.map(shareName).join(", ") || "Nothing",
              ],
              [
                w ? "Updates With" : "Installs Packages With",
                d.capabilities.packaging || "Nothing",
              ],
            ]}
          />
        ) : (
          <p className="muted">Not read yet.</p>
        )}
        <HelpTip doc="devices" section="Privacy">
          The device decides this through its agent's options. Core cannot widen
          it.
        </HelpTip>
      </section>
    </>
  );
}

function Policies({ results }: { results: Result[] }) {
  if (!results.length)
    return (
      <Empty title="No Policies">
        Policies belong to groups. No policy covers a group of this device.
      </Empty>
    );
  return (
    <TableWrap>
      <table aria-label="Policies of this device">
        <thead>
          <tr>
            <th>Policy</th>
            <th>Result</th>
            <th>Findings</th>
            <th>Since</th>
          </tr>
        </thead>
        <tbody>
          {results.map((r) => (
            <tr key={r.policyId}>
              <td>
                <strong>{r.policy}</strong>
                <small>{policyKinds[r.kind].label}</small>
              </td>
              <td>
                <Badge tone={policyStates[r.state].tone}>
                  {policyStates[r.state].label}
                </Badge>
              </td>
              <td>
                <Findings list={r.findings} />
              </td>
              <td>
                <Ago at={r.since} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}

export function Findings({ list }: { list: Result["findings"] }) {
  if (!list.length) return <span className="muted">None</span>;
  return (
    <ul className="device-findings">
      {list.map((f, i) => (
        <li key={i}>
          <strong>{f.what}</strong>: {f.have}
          {f.want && `, wanted ${f.want}`}
        </li>
      ))}
    </ul>
  );
}

function Software({ d }: { d: Detail }) {
  const [q, setQ] = useState("");
  if (!has(d.inventory, "packages")) return <Withheld d={d} part="packages" />;
  const all = d.inventory!.packages;
  const publishers = all.some((p) => p.publisher);
  const list = all.filter((p) =>
    `${p.name} ${p.publisher ?? ""}`
      .toLowerCase()
      .includes(q.trim().toLowerCase()),
  );
  return (
    <section className="panel" aria-label="Installed software">
      <div className="toolbar" role="search">
        <input
          type="search"
          className="search"
          aria-label="Search installed software"
          placeholder={`Search ${all.length} packages`}
          value={q}
          onChange={(e) => setQ(e.target.value)}
        />
      </div>
      <TableWrap>
        <table aria-label="Installed software">
          <thead>
            <tr>
              <th>Package</th>
              <th>Version</th>
              {publishers && <th>Publisher</th>}
            </tr>
          </thead>
          <tbody>
            {list.slice(0, 200).map((p, i) => (
              <tr key={i}>
                <td>{p.name}</td>
                <td className="mono">{p.version}</td>
                {publishers && <td>{p.publisher}</td>}
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
      <p className="muted" role="status">
        {list.length > 200
          ? `The first 200 of ${list.length}. Search to narrow them.`
          : `${list.length} packages.`}
      </p>
    </section>
  );
}

function Services({ d }: { d: Detail }) {
  const r = d.inventory;
  const accounts = !!r?.services.some((s) => s.account);
  return (
    <section className="panel" aria-label="Services">
      <h2>Services</h2>
      {has(r, "services") ? (
        <div className="device-scroll">
          <TableWrap>
            <table aria-label="Services">
              <thead>
                <tr>
                  <th>Service</th>
                  <th>Now</th>
                  <th>At Start</th>
                  {accounts && <th>Runs As</th>}
                </tr>
              </thead>
              <tbody>
                {r!.services.map((s) => (
                  <tr key={s.name}>
                    <td>
                      {s.title || s.name}
                      {s.title && <small className="mono">{s.name}</small>}
                    </td>
                    <td>{s.active ? "Running" : "Stopped"}</td>
                    <td>{s.enabled ? "Starts" : "Does not start"}</td>
                    {accounts && <td>{s.account}</td>}
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </div>
      ) : (
        <Withheld d={d} part="services" />
      )}
    </section>
  );
}

function Network({ d }: { d: Detail }) {
  const r = d.inventory;
  return (
    <section className="panel" aria-label="Network">
      <h2>Network</h2>
      {has(r, "network") ? (
        <TableWrap>
          <table aria-label="Network interfaces">
            <thead>
              <tr>
                <th>Interface</th>
                <th>State</th>
                <th>Addresses</th>
              </tr>
            </thead>
            <tbody>
              {r!.interfaces.map((n) => (
                <tr key={n.name}>
                  <td>
                    <strong>{n.name}</strong>
                    {n.mac && <small className="mono">{n.mac}</small>}
                  </td>
                  <td>{n.up ? "Up" : "Down"}</td>
                  <td className="mono">
                    {(n.addresses ?? []).join(", ") || "None"}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      ) : (
        <Withheld d={d} part="network" />
      )}
    </section>
  );
}

function EditDevice({
  device,
  admin,
  onClose,
  onSaved,
}: {
  device: Detail;
  admin: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [ownership, setOwnership] = useState(device.ownership),
    [userId, setUserId] = useState(device.userId),
    [place, setPlace] = useState(device.location),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const people = useList<Person[]>(admin ? "/users" : null);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api("/devices/" + device.id, "PUT", {
        ownership,
        userId,
        location: place.trim(),
        version: device.version,
      });
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={"Edit " + device.name} onClose={onClose}>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <Field label="Belongs To">
          <select
            value={ownership}
            disabled={device.ownership === "personal" && !admin}
            onChange={(e) =>
              setOwnership(e.target.value as Detail["ownership"])
            }
          >
            <option value="company">The Company</option>
            <option value="personal">The Person Using It</option>
          </select>
        </Field>
        {ownership === "personal" && device.ownership !== "personal" && (
          <p className="muted">
            Core forgets its services, sign-ins and addresses, and no longer
            patches it or runs scripts on it from here.
          </p>
        )}
        {admin && (
          <Field label="Used By">
            <select value={userId} onChange={(e) => setUserId(e.target.value)}>
              <option value="">Nobody</option>
              {device.userId &&
                !people.data?.some((p) => p.id === device.userId) && (
                  <option value={device.userId}>{device.user}</option>
                )}
              {people.data?.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.username}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Field label="Location">
          <input
            maxLength={120}
            value={place}
            onChange={(e) => setPlace(e.target.value)}
          />
        </Field>
        <div className="button-row">
          <button className="primary" type="submit" disabled={busy}>
            Save Device
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
