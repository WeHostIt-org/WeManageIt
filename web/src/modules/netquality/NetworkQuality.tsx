// Network Quality (#observe/network-quality): latency, loss and jitter
// between servers, measured by their agents (docs/NETWORK-QUALITY.md).
import { useEffect, useState, type FormEvent } from "react";
import { Pencil, Plus, Trash2 } from "lucide-react";
import { api, message, type User } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { invalidateCached } from "../../lib/pagecache";
import AgentOptionsDialog from "../agents/AgentOptionsDialog";
import ActionGroup from "../../components/ActionGroup";
import { confirmAction } from "../../components/ConfirmDialog";
import { HelpTip } from "../../components/HelpTip";
import { ListState, knownCount } from "../../components/ListState";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  Status,
  Tabs,
} from "../../components/workspace";
import { GroupForm } from "./GroupForm";
import { LinkPage } from "./LinkPage";
import {
  isRoute,
  methodLabels,
  routeFrom,
  routeHash,
  stateLabels,
  stateList,
  stateTones,
  topologyLabels,
  type Group,
  type Host,
  type Link,
  type Overview,
  type Route,
  type Settings,
} from "./model";
import { LinkList, LinkTable, Matrix, NetworkMap } from "./Views";

const maxAge = 15_000;

export default function NetworkQuality({ user }: { user: User }) {
  const [route, setRoute] = useState(() => routeFrom(location.hash)),
    [editing, setEditing] = useState<Group | null | undefined>(undefined),
    [error, setError] = useState("");
  useEffect(() => {
    const on = () => {
      if (isRoute(location.hash)) setRoute(routeFrom(location.hash));
    };
    window.addEventListener("hashchange", on);
    window.addEventListener("popstate", on);
    return () => {
      window.removeEventListener("hashchange", on);
      window.removeEventListener("popstate", on);
    };
  }, []);
  const go = (next: Partial<Route>, push = false) => {
    const r = { ...route, ...next };
    history[push ? "pushState" : "replaceState"](null, "", routeHash(r));
    setRoute(r);
  };
  const open = (link: string) => go({ link }, true);
  const overview = useList<Overview>("/network-quality", {
    maxAge,
    isEmpty: (o) => o.groups === 0,
  });
  const groups = useList<Group[]>("/network-quality/groups", { maxAge });
  const wantsLinks = !route.link && ["links", "map"].includes(route.tab);
  const links = useList<Link[]>(wantsLinks ? "/network-quality/links" : null, {
    maxAge,
  });
  const o = overview.data;
  const manage = o?.manage ?? user.role === "admin";
  const changed = () => {
    invalidateCached("/network-quality");
    void overview.reload();
    void groups.reload();
  };
  async function remove(g: Group) {
    if (
      !(await confirmAction({
        title: `Remove “${g.name}”?`,
        body: "Its links, their history and captured paths are deleted. The servers stop measuring them.",
        confirmLabel: "Remove Group",
        danger: true,
      }))
    )
      return;
    try {
      await api(`/network-quality/groups/${g.id}`, "DELETE");
      setError("");
      changed();
    } catch (e) {
      setError(message(e));
    }
  }
  if (route.link)
    return (
      <LinkPage
        key={route.link}
        id={route.link}
        user={user}
        manage={manage}
        onBack={() => go({ link: "" }, true)}
        onOpen={open}
      />
    );
  const none = (
    <Empty
      title="No Network Groups Yet"
      action={
        manage ? (
          <button type="button" onClick={() => setEditing(null)}>
            New Group
          </button>
        ) : undefined
      }
    >
      A group is servers that measure the network between them. Their agents
      need Network Probes turned on.
    </Empty>
  );
  const linksOf = (render: (list: Link[]) => React.ReactNode) => (
    <ListState
      read={links}
      loading="Loading links…"
      empty={
        <Empty title="No Links Yet">
          Links appear when a group has servers that can measure each other.
        </Empty>
      }
    >
      {links.data && render(links.data)}
    </ListState>
  );
  const views: Record<string, () => React.ReactNode> = {
    overview: () => (
      <ListState
        read={overview}
        loading="Loading network quality…"
        empty={none}
      >
        {o && (
          <>
            <MetricStrip
              label="Links by state"
              items={stateList.map((s) => ({
                label: stateLabels[s],
                value: o.links[s],
                detail:
                  s === "down" && o.oneWay > 0
                    ? `${o.oneWay} answer one way only`
                    : s === "unknown"
                      ? `${o.probing} of ${o.servers} servers measure`
                      : undefined,
              }))}
            />
            {o.worst.length > 0 && (
              <Panel title="Links In Trouble" flush>
                <LinkTable
                  links={o.worst}
                  onOpen={open}
                  label="Links in trouble"
                />
              </Panel>
            )}
            {!!groups.data?.length && (
              <Panel title="Matrix">
                <Matrix
                  groups={groups.data}
                  groupId={route.group}
                  onGroup={(group) => go({ group })}
                  onOpen={open}
                />
              </Panel>
            )}
          </>
        )}
      </ListState>
    ),
    links: () =>
      linksOf((list) => (
        <LinkList
          links={list}
          groups={groups.data ?? []}
          route={route}
          onRoute={go}
          onOpen={open}
        />
      )),
    map: () => linksOf((list) => <NetworkMap links={list} onOpen={open} />),
    groups: () => (
      <ListState read={groups} loading="Loading groups…" empty={none}>
        <TableWrap label="Network groups">
          <table>
            <thead>
              <tr>
                <th scope="col">Group</th>
                <th scope="col">Shape</th>
                <th scope="col">Method</th>
                <th scope="col">Links</th>
                <th scope="col">Alerts</th>
                {manage && (
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {groups.data?.map((g) => (
                <GroupRow
                  key={g.id}
                  group={g}
                  manage={manage}
                  onLinks={() =>
                    go({ tab: "links", group: g.id, state: "", server: "" })
                  }
                  onEdit={() => setEditing(g)}
                  onRemove={() => void remove(g)}
                />
              ))}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
    ),
    servers: () => <Servers user={user} manage={manage} />,
    settings: () => <SettingsForm manage={manage} />,
  };
  const tab = views[route.tab] ? route.tab : "overview";
  const count = (n: number | undefined) => knownCount(overview, n);
  return (
    <>
      <SectionTitle
        helpDoc="network-quality"
        eyebrow="OBSERVE"
        title="Network Quality"
        description="Latency, loss and jitter between your servers, and the paths between them, measured by their agents."
        action={
          manage ? (
            <button
              type="button"
              className="primary"
              onClick={() => setEditing(null)}
            >
              <Plus size={17} aria-hidden="true" />
              New Group
            </button>
          ) : undefined
        }
      />
      <ErrorBox error={error} />
      <Tabs
        label="Network Quality"
        active={tab}
        onChange={(tab) => go({ tab })}
        tabs={[
          { id: "overview", label: "Overview" },
          {
            id: "links",
            label: "Links",
            badge: count(
              o && Object.values(o.links).reduce((a, b) => a + b, 0),
            ),
          },
          { id: "map", label: "Map" },
          { id: "groups", label: "Groups", badge: count(o?.groups) },
          { id: "servers", label: "Servers", badge: count(o?.servers) },
          { id: "settings", label: "Settings" },
        ]}
      >
        {views[tab]()}
      </Tabs>
      {editing !== undefined && (
        <GroupForm
          group={editing}
          onClose={() => setEditing(undefined)}
          onSaved={() => {
            setEditing(undefined);
            changed();
          }}
        />
      )}
    </>
  );
}

function GroupRow({
  group: g,
  manage,
  onLinks,
  onEdit,
  onRemove,
}: {
  group: Group;
  manage: boolean;
  onLinks: () => void;
  onEdit: () => void;
  onRemove: () => void;
}) {
  const total = stateList.reduce((n, s) => n + g.links[s], 0);
  return (
    <tr>
      <td>
        <button type="button" className="link-button" onClick={onLinks}>
          {g.name}
        </button>
        {g.description && (
          <>
            <small className="muted">{g.description}</small>
          </>
        )}
      </td>
      <td>
        {topologyLabels[g.topology]}
        <small className="muted">
          {g.memberCount} {g.memberCount === 1 ? "server" : "servers"}
          {g.targets.length > 0 && `, ${g.targets.length} external`}
        </small>
      </td>
      <td>
        {methodLabels[g.method]}
        {g.port ? ` ${g.port}` : ""}
        <small className="muted">
          {g.count} packets every {g.intervalSeconds} s
        </small>
      </td>
      <td>
        {!g.enabled ? (
          <Status tone="neutral">Paused</Status>
        ) : (
          <>
            {stateList
              .filter((s) => g.links[s] > 0)
              .map((s) => (
                <div key={s}>
                  <Status tone={stateTones[s]}>
                    {g.links[s]} {stateLabels[s]}
                  </Status>
                </div>
              ))}
            {total === 0 && "None yet"}
            {g.possible > g.maxLinks && (
              <small className="muted">Sampled from {g.possible}</small>
            )}
          </>
        )}
      </td>
      <td>{g.alerts ? "On" : "Off"}</td>
      {manage && (
        <td>
          <ActionGroup
            target={g.name}
            main={[{ label: "Edit", icon: Pencil, onSelect: onEdit }]}
            more={[
              {
                label: "Remove Group",
                icon: Trash2,
                danger: true,
                onSelect: onRemove,
              },
            ]}
          />
        </td>
      )}
    </tr>
  );
}

function hostState(h: Host): ["good" | "warn" | "neutral", string] {
  if (!h.probes) return ["neutral", "Network Probes Off"];
  if (h.planError || h.problem) return ["warn", "Needs Attention"];
  if (!h.groups.length) return ["neutral", "In No Group"];
  return h.current ? ["good", "Measuring"] : ["warn", "Waiting For Its Plan"];
}

function Servers({ user, manage }: { user: User; manage: boolean }) {
  const read = useList<Host[]>("/network-quality/hosts", { maxAge });
  const [editing, setEditing] = useState<Host | null>(null),
    [options, setOptions] = useState<Host | null>(null);
  const admin = user.role === "admin";
  return (
    <>
      <HelpTip className="help-text" doc="network-quality">
        Servers in groups, and those whose agent runs network probes. The others
        are measured but do not measure.
      </HelpTip>
      <ListState
        read={read}
        loading="Loading servers…"
        empty={
          <Empty title="No Servers Yet">
            Servers appear here when they join a group or their agent runs
            network probes.
          </Empty>
        }
      >
        <TableWrap label="Network quality servers">
          <table>
            <thead>
              <tr>
                <th scope="col">Server</th>
                <th scope="col">State</th>
                <th scope="col">Reached At</th>
                <th scope="col">Sends</th>
                <th scope="col">Last Results</th>
                {(manage || admin) && (
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {read.data?.map((h) => {
                const [tone, words] = hostState(h);
                const known = h.addresses.length
                  ? h.addresses
                  : h.peer
                    ? [h.peer]
                    : [];
                return (
                  <tr key={h.id}>
                    <td>
                      {h.name}
                      {h.groups.length > 0 && (
                        <>
                          <small className="muted">{h.groups.join(", ")}</small>
                        </>
                      )}
                    </td>
                    <td>
                      <Status tone={tone}>{words}</Status>
                      {[h.planError, h.problem].filter(Boolean).map((p) => (
                        <div key={p}>
                          <small>{p}</small>
                        </div>
                      ))}
                    </td>
                    <td>
                      {h.override ? (
                        <>
                          {h.override}
                          <small className="muted">Set here</small>
                        </>
                      ) : (
                        <>
                          {known[0] ?? "Unknown"}
                          {known.length > 1 && (
                            <>
                              <small className="muted">
                                Also {known.slice(1, 4).join(", ")}
                              </small>
                            </>
                          )}
                        </>
                      )}
                      {h.echoPort > 0 && (
                        <div>
                          <small className="muted">
                            UDP echo on {h.echoPort}
                          </small>
                        </div>
                      )}
                    </td>
                    <td>
                      {h.packetsPerSecond.toFixed(1)} packets/s
                      {h.slowed && (
                        <>
                          <small>Slowed to the packet limit</small>
                        </>
                      )}
                    </td>
                    <td>
                      {h.lastResults ? <Ago at={h.lastResults} /> : "Never"}
                    </td>
                    {(manage || admin) && (
                      <td>
                        <ActionGroup
                          target={h.name}
                          main={[
                            ...(manage
                              ? [
                                  {
                                    label: "Set Address",
                                    onSelect: () => setEditing(h),
                                  },
                                ]
                              : []),
                            ...(admin && !h.probes
                              ? [
                                  {
                                    label: "Turn On Probes",
                                    onSelect: () => setOptions(h),
                                  },
                                ]
                              : []),
                          ]}
                        />
                      </td>
                    )}
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
      {editing && (
        <AddressForm
          host={editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            invalidateCached("/network-quality");
            void read.reload();
          }}
        />
      )}
      {options && (
        <AgentOptionsDialog
          server={options.id}
          serverName={options.name}
          need={["network-probes"]}
          onClose={() => setOptions(null)}
        />
      )}
    </>
  );
}

function AddressForm({
  host,
  onClose,
  onSaved,
}: {
  host: Host;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [value, setValue] = useState(host.override),
    [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      await api(`/network-quality/hosts/${host.id}`, "PUT", {
        override: value,
      });
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title={`Set Address · ${host.name}`} onClose={onClose}>
      <form onSubmit={(e) => void save(e)}>
        <Field
          label="Address (optional)"
          hint="Where the other servers reach this one, such as its VPN or public address. Empty uses an address the server reports."
        >
          <input
            value={value}
            placeholder={host.addresses[0] ?? "203.0.113.10"}
            spellCheck={false}
            autoComplete="off"
            onChange={(e) => setValue(e.target.value)}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Save
          </button>
        </div>
      </form>
    </Modal>
  );
}

function SettingsForm({ manage }: { manage: boolean }) {
  const read = useList<Settings>("/network-quality/settings", {
    isEmpty: () => false,
  });
  const [f, setF] = useState<Settings | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState("");
  const s = f ?? read.data;
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!s) return;
    setNotice("");
    try {
      setF(await api<Settings>("/network-quality/settings", "PUT", s));
      invalidateCached("/network-quality/settings");
      setError("");
      setNotice("Settings saved.");
    } catch (err) {
      setError(message(err));
    }
  }
  const number = (
    label: string,
    key: "rawDays" | "hourDays" | "packetsPerSecond" | "pathMinutes",
    min: number,
    max: number,
    hint: string,
  ) => (
    <Field label={label} hint={hint}>
      <input
        required
        type="number"
        min={min}
        max={max}
        disabled={!manage}
        value={s![key]}
        onChange={(e) => setF({ ...s!, [key]: Number(e.target.value) })}
      />
    </Field>
  );
  return (
    <ListState read={read} loading="Loading settings…" empty={null}>
      {s && (
        <form onSubmit={(e) => void save(e)}>
          <div className="form-grid">
            {number(
              "Keep Each Minute (Days)",
              "rawDays",
              1,
              30,
              "Detail for recent windows, 1 to 30 days.",
            )}
            {number(
              "Keep Each Hour (Days)",
              "hourDays",
              7,
              1100,
              "Longer history and captured paths, 7 to 1100 days.",
            )}
            {number(
              "Packets A Second From Each Server",
              "packetsPerSecond",
              1,
              100,
              "Past this, a server measures its links less often. Agents never send more than 100.",
            )}
            {number(
              "Take Healthy Paths Again (Minutes)",
              "pathMinutes",
              15,
              10080,
              "How old a healthy path may be before it is taken again.",
            )}
          </div>
          <ErrorBox error={error} />
          {notice && (
            <div className="success" role="status">
              {notice}
            </div>
          )}
          {manage && (
            <div className="form-actions">
              <button type="submit" className="primary">
                Save Settings
              </button>
            </div>
          )}
        </form>
      )}
    </ListState>
  );
}
