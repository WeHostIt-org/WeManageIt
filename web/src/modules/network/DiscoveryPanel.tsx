import { useEffect, useState, type FormEvent } from "react";
import ActionGroup from "../../components/ActionGroup";
import { HelpTip } from "../../components/HelpTip";
import { ListState } from "../../components/ListState";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../components/ui";
import { Ago } from "../../components/workspace";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { RefSelect } from "./dialogs";
import {
  findingLabels,
  type Discovery,
  type Finding,
  type Settings,
  type Source,
} from "./model";

type Reads = ReturnType<typeof useList<Discovery>>;

const sourceNames: Record<Source["kind"], string> = {
  agent: "Agent",
  cloud: "Cloud",
  dhcp: "DHCP",
};

// DiscoveryPanel shows where the plan and the network differ, and what
// addresses are read from.
export default function DiscoveryPanel({
  read,
  admin,
}: {
  read: Reads;
  admin: boolean;
}) {
  const [ignored, setIgnored] = useState(false),
    [aside, setAside] = useState<Finding | null>(null),
    [routes, setRoutes] = useState<Source | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const d = read.data!;
  const on =
    d.settings.discovery ||
    d.settings.cloud ||
    d.sources.some((s) => s.kind === "dhcp" && s.enabled);
  async function act(fn: () => Promise<unknown>) {
    setBusy(true);
    setError("");
    try {
      await fn();
      return true;
    } catch (e) {
      setError(message(e));
      return false;
    } finally {
      setBusy(false);
      void read.retry();
    }
  }
  const list = d.findings.filter((f) => f.ignored === ignored);
  return (
    <>
      <ErrorBox error={error} />
      {aside && (
        <IgnoreDialog
          finding={aside}
          onClose={() => setAside(null)}
          onSaved={() => {
            setAside(null);
            void read.retry();
          }}
        />
      )}
      {routes && (
        <Modal
          title={"Routes of " + routes.name}
          onClose={() => setRoutes(null)}
          medium
        >
          <TableWrap>
            <table aria-label="Routes">
              <thead>
                <tr>
                  <th>Destination</th>
                  <th>Gateway</th>
                  <th>Interface</th>
                </tr>
              </thead>
              <tbody>
                {routes.routes.map((r, i) => (
                  <tr key={i}>
                    <td className="mono">{r.destination}</td>
                    <td className="mono">{r.gateway || "Direct"}</td>
                    <td>{r.interface}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </Modal>
      )}
      <section className="panel" aria-label="Findings">
        <div className="panel-heading">
          <h2>Findings</h2>
          {on && (
            <button
              type="button"
              disabled={busy}
              onClick={() => void act(() => api("/ipam/discovery/run", "POST"))}
            >
              {busy ? "Looking…" : "Look Now"}
            </button>
          )}
        </div>
        <HelpTip doc="network" section="Findings">
          Where what agents see differs from what is written down here.
        </HelpTip>
        {d.ranAt && on && (
          <p className="muted">
            Last looked <Ago at={d.ranAt} />.
          </p>
        )}
        {d.findings.length > 0 && (
          <div className="toolbar">
            <select
              aria-label="Show findings"
              value={ignored ? "ignored" : "open"}
              onChange={(e) => setIgnored(e.target.value === "ignored")}
            >
              <option value="open">Open</option>
              <option value="ignored">Ignored</option>
            </select>
          </div>
        )}
        {list.length ? (
          <TableWrap>
            <table aria-label="Findings">
              <thead>
                <tr>
                  <th>Address or Network</th>
                  <th>Finding</th>
                  <th>Last Seen</th>
                  <th>Actions</th>
                </tr>
              </thead>
              <tbody>
                {list.map((f) => (
                  <tr key={f.id}>
                    <td>
                      <strong className="mono">{f.subject}</strong>
                    </td>
                    <td>
                      <Badge
                        tone={
                          f.kind === "duplicate" || f.kind === "overlap"
                            ? "bad"
                            : "warn"
                        }
                      >
                        {findingLabels[f.kind]}
                      </Badge>
                      <small>{f.detail}</small>
                      {f.ignored && (
                        <small>
                          Ignored by {f.decidedBy}: {f.reason}
                        </small>
                      )}
                    </td>
                    <td>
                      {f.kind === "unseen" ? "Never" : <Ago at={f.lastSeen} />}
                    </td>
                    <td>
                      <ActionGroup
                        target={f.subject}
                        main={[
                          ...(f.kind === "unknown" || f.kind === "network"
                            ? [
                                {
                                  label: "Write Down",
                                  disabled: busy,
                                  onSelect: () => void act(() => writeDown(f)),
                                },
                              ]
                            : []),
                          f.ignored
                            ? {
                                label: "Show Again",
                                disabled: busy,
                                onSelect: () =>
                                  void act(() =>
                                    api("/ipam/findings/" + f.id, "POST", {
                                      ignored: false,
                                    }),
                                  ),
                              }
                            : {
                                label: "Ignore",
                                onSelect: () => setAside(f),
                              },
                        ]}
                      />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        ) : on ? (
          <Empty title={ignored ? "Nothing Is Ignored" : "Nothing Differs"}>
            {ignored
              ? "Findings you ignore are kept here."
              : "What agents see is what is written down."}
          </Empty>
        ) : (
          <Empty title="Discovery Is Off">
            {admin
              ? "Turn it on under Settings: agents then report their interfaces, addresses and neighbours."
              : "An administrator turns it on under Settings."}
          </Empty>
        )}
      </section>
      <section className="panel" aria-label="Sources">
        <div className="panel-heading">
          <h2>Sources</h2>
        </div>
        {d.sources.length ? (
          <TableWrap>
            <table aria-label="Sources">
              <thead>
                <tr>
                  <th>Source</th>
                  <th>State</th>
                  <th>Reported</th>
                  <th>Routing Domain</th>
                  <th>Actions</th>
                </tr>
              </thead>
              <tbody>
                {d.sources.map((s) => {
                  const save = (p: Partial<Source>) =>
                    void act(() =>
                      api("/ipam/sources", "PUT", {
                        kind: s.kind,
                        ref: s.ref,
                        enabled: s.enabled,
                        routingDomainId: s.routingDomainId,
                        ...p,
                      }),
                    );
                  return (
                    <tr key={s.kind + s.ref}>
                      <td>
                        <strong>{s.name}</strong>
                        <small>{sourceNames[s.kind]}</small>
                      </td>
                      <td>
                        {!s.enabled ? (
                          <Badge>Off</Badge>
                        ) : s.state === "failed" ? (
                          <Badge tone="bad">Failed</Badge>
                        ) : s.state === "ok" ? (
                          <Badge tone="good">OK</Badge>
                        ) : (
                          <Badge>Not Read Yet</Badge>
                        )}
                        {s.enabled && s.message && <small>{s.message}</small>}
                        {s.enabled && s.checkedAt && (
                          <small>
                            <Ago at={s.checkedAt} />
                          </small>
                        )}
                      </td>
                      <td>
                        {s.kind === "agent" && s.state === "ok"
                          ? `${s.interfaces} interfaces, ${s.neighbours} neighbours`
                          : ""}
                      </td>
                      <td>
                        {s.kind === "agent" ? (
                          <span className="muted">Set on its device</span>
                        ) : (
                          <RefSelect
                            aria-label={"Routing domain of " + s.name}
                            kind="routing-domains"
                            value={s.routingDomainId}
                            none="Global"
                            onChange={(id) =>
                              admin && save({ routingDomainId: id })
                            }
                          />
                        )}
                      </td>
                      <td>
                        <ActionGroup
                          target={s.name}
                          main={
                            admin
                              ? [
                                  {
                                    label: s.enabled ? "Turn Off" : "Turn On",
                                    disabled: busy,
                                    onSelect: () =>
                                      save({ enabled: !s.enabled }),
                                  },
                                ]
                              : []
                          }
                          more={
                            s.routes.length
                              ? [
                                  {
                                    label: "Routes",
                                    onSelect: () => setRoutes(s),
                                  },
                                ]
                              : []
                          }
                        />
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        ) : (
          <Empty title="No Sources">
            Servers with an agent, cloud servers and DHCP servers of plugins
            show here once discovery is on.
          </Empty>
        )}
      </section>
    </>
  );
}

const writeDown = (f: Finding) =>
  api(
    "/ipam/objects/" + (f.kind === "network" ? "prefixes" : "addresses"),
    "POST",
    {
      values:
        f.kind === "network"
          ? { prefix: f.subject, routingDomain: f.routingDomainId }
          : {
              address: f.subject,
              mac: f.mac,
              routingDomain: f.routingDomainId,
            },
      description: "Found by discovery",
    },
  ).then(() =>
    // It is written down; a look that is under way finds it too.
    api("/ipam/discovery/run", "POST").catch(() => undefined),
  );

function IgnoreDialog({
  finding,
  onClose,
  onSaved,
}: {
  finding: Finding;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [reason, setReason] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api("/ipam/findings/" + finding.id, "POST", {
        ignored: true,
        reason,
      });
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={"Ignore " + finding.subject} onClose={onClose}>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <Field label="Reason">
          <input
            required
            maxLength={500}
            placeholder="A printer without a record"
            value={reason}
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        <div className="button-row">
          <button className="primary" type="submit" disabled={busy}>
            Ignore Finding
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

// NetworkSettings turns discovery on and says how DNS changes are decided.
export function NetworkSettings({ read }: { read: Reads }) {
  return (
    <ListState read={read} loading="Loading settings" empty={null}>
      {read.data && (
        <Form settings={read.data.settings} onSaved={() => void read.retry()} />
      )}
    </ListState>
  );
}

function Form({
  settings,
  onSaved,
}: {
  settings: Settings;
  onSaved: () => void;
}) {
  const [s, setSettings] = useState(settings),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(false);
  const groups = useList<{ id: string; name: string }[]>("/iam/groups");
  useEffect(() => setSettings(settings), [settings.version]);
  const set = (p: Partial<Settings>) => {
    setSaved(false);
    setSettings((old) => ({ ...old, ...p }));
  };
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api("/ipam/settings", "PUT", s);
      setSaved(true);
      onSaved();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const check = (
    key: "discovery" | "cloud" | "approveDns",
    label: string,
    text: string,
  ) => (
    <div>
      <label className="check">
        <input
          type="checkbox"
          checked={s[key]}
          onChange={(e) => set({ [key]: e.target.checked })}
        />
        {label}
      </label>
      <p className="muted">{text}</p>
    </div>
  );
  return (
    <form className="panel update-settings" onSubmit={submit}>
      <h2>Settings</h2>
      <ErrorBox error={error} />
      {saved && (
        <div className="success" role="status">
          Settings saved.
        </div>
      )}
      {check(
        "discovery",
        "Ask Agents",
        "Agents report interfaces, addresses, routes and neighbours. They read them and change nothing.",
      )}
      {check(
        "cloud",
        "Add Cloud Servers",
        "The addresses of cloud servers are written down.",
      )}
      <Field label="Look Every (Minutes)">
        <input
          type="number"
          min={5}
          max={1440}
          value={s.minutes}
          onChange={(e) => set({ minutes: Number(e.target.value) })}
        />
      </Field>
      <Field label="Report as No Longer Seen After (Days)">
        <input
          type="number"
          min={1}
          max={365}
          value={s.staleDays}
          onChange={(e) => set({ staleDays: Number(e.target.value) })}
        />
      </Field>
      {check(
        "approveDns",
        "Approve DNS Changes",
        "Another administrator approves each change before it is made.",
      )}
      {s.approveDns && !!groups.data?.length && (
        <fieldset>
          <legend>Approved By</legend>
          <p className="muted">Any administrator, when none is chosen.</p>
          {groups.data.map((g) => (
            <label className="check" key={g.id}>
              <input
                type="checkbox"
                checked={s.approvalGroups.includes(g.id)}
                onChange={(e) =>
                  set({
                    approvalGroups: e.target.checked
                      ? [...s.approvalGroups, g.id]
                      : s.approvalGroups.filter((x) => x !== g.id),
                  })
                }
              />
              {g.name}
            </label>
          ))}
        </fieldset>
      )}
      <div className="button-row">
        <button className="primary" type="submit" disabled={busy}>
          Save Settings
        </button>
      </div>
    </form>
  );
}
