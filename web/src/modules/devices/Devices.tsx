import { useEffect, useState } from "react";
import { Plus } from "lucide-react";
import { HelpTip } from "../../components/HelpTip";
import { ListState } from "../../components/ListState";
import { Badge, Empty, SectionTitle, TableWrap } from "../../components/ui";
import { Ago, Tabs } from "../../components/workspace";
import { useList } from "../../lib/liststate";
import AddDevice, { OpenCodes } from "./AddDevice";
import AssetsPanel from "./AssetsPanel";
import DevicePanel from "./DevicePanel";
import GroupsPanel from "./GroupsPanel";
import {
  deviceHash,
  deviceStates,
  matches,
  systems,
  updatesText,
  type Device,
  type Settings,
} from "./model";
import PatchingPanel from "./PatchingPanel";
import PoliciesPanel from "./PoliciesPanel";
import SettingsPanel from "./SettingsPanel";
import "./devices.css";

const openDevice = () =>
  new URLSearchParams(location.hash.split("?")[1] ?? "").get("device") ?? "";

// Devices is every computer with an agent, servers and workstations alike:
// what it is, which policies it keeps, how it is patched, and what is
// written down about buying and retiring it.
export default function Devices({ admin }: { admin: boolean }) {
  const [tab, setTab] = useState("list"),
    [device, setDevice] = useState(openDevice),
    [adding, setAdding] = useState(false);
  const settings = useList<Settings>("/devices/settings", {
    isEmpty: () => false,
  });
  useEffect(() => {
    const follow = () => {
      if (location.hash.startsWith("#Devices")) setDevice(openDevice());
    };
    addEventListener("hashchange", follow);
    return () => removeEventListener("hashchange", follow);
  }, []);
  if (device)
    return (
      <DevicePanel
        key={device}
        id={device}
        admin={admin}
        settings={settings.data ?? null}
        onBack={() => {
          location.hash = deviceHash("");
          setDevice("");
        }}
      />
    );
  const add = admin || !!settings.data?.selfService;
  return (
    <>
      <SectionTitle
        helpDoc="devices"
        eyebrow="EVERY COMPUTER"
        title="Devices"
        description="Servers and workstations: what they are, how they stand, and who has them."
        action={
          add ? (
            <button className="primary" onClick={() => setAdding(true)}>
              <Plus size={18} aria-hidden="true" />
              Add Device
            </button>
          ) : undefined
        }
      />
      {adding && settings.data && (
        <AddDevice
          admin={admin}
          settings={settings.data}
          onClose={() => setAdding(false)}
        />
      )}
      <Tabs
        label="Devices"
        active={tab}
        onChange={setTab}
        tabs={[
          { id: "list", label: "All Devices" },
          { id: "groups", label: "Groups" },
          { id: "policies", label: "Policies" },
          ...(admin ? [{ id: "patching", label: "Patching" }] : []),
          { id: "assets", label: "Lifecycle" },
          ...(admin ? [{ id: "settings", label: "Settings" }] : []),
        ]}
      >
        {tab === "list" && (
          <>
            <DeviceList />
            {add && <OpenCodes />}
          </>
        )}
        {tab === "groups" && <GroupsPanel admin={admin} />}
        {tab === "policies" && <PoliciesPanel admin={admin} />}
        {tab === "patching" && admin && <PatchingPanel />}
        {tab === "assets" && <AssetsPanel />}
        {tab === "settings" && admin && <SettingsPanel read={settings} />}
      </Tabs>
    </>
  );
}

const views: Record<string, (d: Device) => boolean> = {
  all: () => true,
  workstation: (d) => d.profile === "workstation",
  server: (d) => d.profile === "server",
  attention: (d) =>
    d.violations > 0 ||
    !!d.security ||
    d.restartNeeded ||
    d.state === "waiting" ||
    d.support?.state === "ended" ||
    !!d.problem,
  away: (d) => d.state === "away",
};

function DeviceList() {
  const read = useList<Device[]>("/devices");
  const [q, setQ] = useState(""),
    [view, setView] = useState("all"),
    [system, setSystem] = useState("all");
  const list = (read.data ?? []).filter(
    (d) => matches(d, q) && views[view](d) && systems[system](d),
  );
  return (
    <section className="panel" aria-label="All devices">
      <div className="toolbar" role="search">
        <input
          type="search"
          className="search"
          aria-label="Search devices"
          placeholder="Name, person, system, serial number or tag"
          value={q}
          onChange={(e) => setQ(e.target.value)}
        />
        <select
          aria-label="Show devices"
          value={view}
          onChange={(e) => setView(e.target.value)}
        >
          <option value="all">All Devices</option>
          <option value="workstation">Workstations</option>
          <option value="server">Servers</option>
          <option value="attention">Needs Attention</option>
          <option value="away">Away</option>
        </select>
        <select
          aria-label="Show systems"
          value={system}
          onChange={(e) => setSystem(e.target.value)}
        >
          <option value="all">All Systems</option>
          <option value="windows">Windows</option>
          <option value="linux">Linux</option>
        </select>
      </div>
      <ListState
        read={read}
        loading="Loading devices"
        empty={
          <Empty title="No Devices Yet">
            Computers with an agent show here once they are enrolled.
          </Empty>
        }
      >
        {list.length ? (
          <TableWrap>
            <table aria-label="All devices">
              <thead>
                <tr>
                  <th>Device</th>
                  <th>State</th>
                  <th>Used By</th>
                  <th>System</th>
                  <th>Updates</th>
                  <th>Policies</th>
                </tr>
              </thead>
              <tbody>
                {list.map((d) => (
                  <tr key={d.id}>
                    <td>
                      <a href={deviceHash(d.id)}>
                        <strong>{d.name}</strong>
                      </a>
                      <small>
                        {d.profile === "workstation" ? "Workstation" : "Server"}
                        {d.ownership === "personal" && ", personal"}
                        {d.location && `, ${d.location}`}
                      </small>
                    </td>
                    <td>
                      <Badge tone={deviceStates[d.state].tone}>
                        {deviceStates[d.state].label}
                      </Badge>
                      {d.state === "away" && (
                        <small>
                          Seen <Ago at={d.lastSeen} />
                        </small>
                      )}
                    </td>
                    <td>{d.user || <span className="muted">Nobody</span>}</td>
                    <td>
                      {d.system || <span className="muted">Not read yet</span>}
                      {(d.vendor || d.model) && (
                        <small>
                          {[d.vendor, d.model].filter(Boolean).join(" ")}
                        </small>
                      )}
                      {d.support?.state === "ended" && (
                        <Badge tone="bad">Support Ended</Badge>
                      )}
                    </td>
                    <td>
                      {updatesText(d)}
                      {d.restartNeeded && <small>Restart needed</small>}
                    </td>
                    <td>
                      {d.violations ? (
                        <Badge tone="bad">
                          {d.violations}{" "}
                          {d.violations === 1 ? "Violation" : "Violations"}
                        </Badge>
                      ) : d.unknowns ? (
                        <Badge tone="warn">Not Known</Badge>
                      ) : (
                        <span className="muted">No violations</span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        ) : (
          <Empty
            title="No Matching Devices"
            action={
              <button
                onClick={() => {
                  setQ("");
                  setView("all");
                  setSystem("all");
                }}
              >
                Clear Filters
              </button>
            }
          >
            No device matches the search and filters.
          </Empty>
        )}
      </ListState>
      <HelpTip doc="devices" section="Devices That Are Often Away">
        A device that is away keeps its last report. Core reads it again when it
        connects.
      </HelpTip>
    </section>
  );
}
