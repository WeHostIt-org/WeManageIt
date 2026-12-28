import { useState, type FormEvent } from "react";
import { Plus } from "lucide-react";
import ActionGroup from "../../components/ActionGroup";
import { confirmAction } from "../../components/ConfirmDialog";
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
import { targetTitle } from "../../lib/target";
import { RefSelect } from "./dialogs";
import {
  changeLabels,
  changeTones,
  type DNS,
  type DNSChange,
  type DriftReport,
  type ProviderZones,
} from "./model";

const none = <span className="muted">None</span>;

// DNSPanel compares the DNS names in the plan with the records providers
// have, and asks to bring them in step.
export default function DNSPanel({ admin }: { admin: boolean }) {
  const read = useList<DNS>("/ipam/dns", { isEmpty: () => false });
  const zones = read.data?.zones ?? [];
  const drift = useList<DriftReport>(zones.length ? "/ipam/dns/drift" : null, {
    isEmpty: (d) => !d.rows.length && !d.errors.length,
  });
  const [chosen, setChosen] = useState<string[]>([]),
    [adding, setAdding] = useState(false),
    [shown, setShown] = useState<DNSChange | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function act(fn: () => Promise<unknown>) {
    setBusy(true);
    setError("");
    try {
      await fn();
      setChosen([]);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
      void read.retry();
      void drift.retry();
    }
  }
  const rows = drift.data?.rows ?? [];
  const fixable = rows.filter((r) => r.state !== "extra");
  const picked = fixable.filter((r) => chosen.includes(r.key));
  async function change() {
    const ok = await confirmAction({
      title: targetTitle("Change", {
        kind: "DNS Record",
        names: picked.map((r) => r.name),
      }),
      body: read.data?.approve
        ? "Another administrator is asked to approve it first."
        : "The records change now, at your DNS provider.",
      confirmLabel: read.data?.approve ? "Ask for Approval" : "Change Records",
    });
    if (ok)
      await act(() =>
        api("/ipam/dns/changes", "POST", { records: picked.map((r) => r.key) }),
      );
  }
  const add = admin && (
    <button type="button" onClick={() => setAdding(true)}>
      <Plus size={16} aria-hidden="true" />
      Add Zone
    </button>
  );
  return (
    <>
      <ErrorBox error={error} />
      {adding && (
        <ZoneDialog
          onClose={() => setAdding(false)}
          onSaved={() => {
            setAdding(false);
            void read.retry();
            void drift.retry();
          }}
        />
      )}
      {shown && (
        <Modal title="DNS Change" onClose={() => setShown(null)} medium>
          {shown.message && <p>{shown.message}</p>}
          <TableWrap>
            <table aria-label="Changed records">
              <thead>
                <tr>
                  <th>Record</th>
                  <th>From</th>
                  <th>To</th>
                  <th>Result</th>
                </tr>
              </thead>
              <tbody>
                {shown.rows.map((r) => (
                  <tr key={r.key}>
                    <td>
                      <strong className="mono">{r.name}</strong>
                      <small>{r.type}</small>
                    </td>
                    <td className="mono">{r.from || none}</td>
                    <td className="mono">{r.to}</td>
                    <td>{r.result || none}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </Modal>
      )}
      <ListState read={read} loading="Loading DNS" empty={null}>
        {zones.length > 0 && (
          <section className="panel" aria-label="Records that differ">
            <div className="panel-heading">
              <h2>Records That Differ</h2>
              {admin && picked.length > 0 && (
                <button
                  type="button"
                  className="primary"
                  disabled={busy}
                  onClick={() => void change()}
                >
                  Change {picked.length}{" "}
                  {picked.length === 1 ? "Record" : "Records"}
                </button>
              )}
            </div>
            <HelpTip doc="network" section="DNS">
              The DNS names of addresses compared with your provider's A, AAAA
              and PTR records. Records are added and changed, never deleted.
            </HelpTip>
            {drift.data?.errors.map((e) => (
              <p key={e} className="notice" role="note">
                {e}
              </p>
            ))}
            <ListState
              read={drift}
              loading="Comparing records"
              empty={
                <Empty title="Every Record Matches">
                  {drift.data?.matches ?? 0} records are as the plan says.
                </Empty>
              }
            >
              {rows.length > 0 && (
                <TableWrap>
                  <table aria-label="Records that differ">
                    <thead>
                      <tr>
                        {admin && (
                          <th>
                            <input
                              type="checkbox"
                              aria-label="Choose every record"
                              disabled={!fixable.length}
                              checked={
                                fixable.length > 0 &&
                                picked.length === Math.min(100, fixable.length)
                              }
                              onChange={(e) =>
                                setChosen(
                                  e.target.checked
                                    ? fixable.slice(0, 100).map((r) => r.key)
                                    : [],
                                )
                              }
                            />
                          </th>
                        )}
                        <th>Record</th>
                        <th>Difference</th>
                        <th>Now</th>
                        <th>In the Plan</th>
                      </tr>
                    </thead>
                    <tbody>
                      {rows.map((r) => (
                        <tr key={r.key}>
                          {admin && (
                            <td>
                              {r.state !== "extra" && (
                                <input
                                  type="checkbox"
                                  aria-label={`Choose ${r.type} ${r.name}`}
                                  checked={chosen.includes(r.key)}
                                  onChange={(e) =>
                                    setChosen(
                                      e.target.checked
                                        ? [...chosen, r.key].slice(-100)
                                        : chosen.filter((k) => k !== r.key),
                                    )
                                  }
                                />
                              )}
                            </td>
                          )}
                          <td>
                            <strong className="mono">{r.name}</strong>
                            <small>
                              {r.type} in {r.zone}
                            </small>
                          </td>
                          <td>
                            <Badge
                              tone={r.state === "extra" ? "neutral" : "warn"}
                            >
                              {r.state === "missing"
                                ? "Missing"
                                : r.state === "different"
                                  ? "Different"
                                  : "Not in the Plan"}
                            </Badge>
                          </td>
                          <td className="mono">{r.have || none}</td>
                          <td className="mono">{r.want || none}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </TableWrap>
              )}
            </ListState>
          </section>
        )}
        <section className="panel" aria-label="Zones">
          <div className="panel-heading">
            <h2>Zones</h2>
            {zones.length > 0 && add}
          </div>
          {zones.length ? (
            <TableWrap>
              <table aria-label="Zones">
                <thead>
                  <tr>
                    <th>Zone</th>
                    <th>Keep Records For</th>
                    <th>Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {zones.map((z) => (
                    <tr key={z.id}>
                      <td>
                        <strong className="mono">{z.name}</strong>
                      </td>
                      <td>{z.ttl} seconds</td>
                      <td>
                        {admin && (
                          <ActionGroup
                            target={z.name}
                            main={[]}
                            more={[
                              {
                                label: "Stop Following",
                                danger: true,
                                disabled: busy,
                                onSelect: async () => {
                                  if (
                                    await confirmAction({
                                      title: targetTitle("Stop Following", {
                                        kind: "Zone",
                                        names: [z.name],
                                      }),
                                      body: "Its records stay as they are at the provider.",
                                      confirmLabel: "Stop Following",
                                      danger: true,
                                    })
                                  )
                                    void act(() =>
                                      api("/ipam/dns/zones/" + z.id, "DELETE"),
                                    );
                                },
                              },
                            ]}
                          />
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          ) : (
            <Empty title="No Zones Yet" action={add || undefined}>
              Follow a zone of a DNS plugin to compare its records with the DNS
              names of your addresses.
            </Empty>
          )}
        </section>
        {!!read.data?.changes.length && (
          <section className="panel" aria-label="Changes">
            <div className="panel-heading">
              <h2>Changes</h2>
            </div>
            <TableWrap>
              <table aria-label="DNS changes">
                <thead>
                  <tr>
                    <th>Requested</th>
                    <th>Records</th>
                    <th>State</th>
                    <th>Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {read.data.changes.map((c) => (
                    <tr key={c.id}>
                      <td>
                        <Ago at={c.at} />
                        <small>{c.requestedBy}</small>
                      </td>
                      <td>
                        <span className="mono">{c.rows[0]?.name}</span>
                        {c.rows.length > 1 && (
                          <small>and {c.rows.length - 1} more</small>
                        )}
                      </td>
                      <td>
                        <Badge tone={changeTones[c.state]}>
                          {changeLabels[c.state]}
                        </Badge>
                        {c.decidedBy && <small>By {c.decidedBy}</small>}
                      </td>
                      <td>
                        <ActionGroup
                          target={c.rows[0]?.name ?? "Change"}
                          main={[
                            { label: "Details", onSelect: () => setShown(c) },
                          ]}
                        />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          </section>
        )}
      </ListState>
    </>
  );
}

function ZoneDialog({
  onClose,
  onSaved,
}: {
  onClose: () => void;
  onSaved: () => void;
}) {
  const providers = useList<ProviderZones[]>("/ipam/dns/providers");
  const [zone, setZone] = useState(""),
    [domain, setDomain] = useState(""),
    [ttl, setTTL] = useState(3600),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    const [p, z] = zone.split(":").map(Number);
    const provider = providers.data![p];
    setBusy(true);
    setError("");
    try {
      await api("/ipam/dns/zones", "PUT", {
        provider: provider.id,
        zone: provider.zones[z].id,
        routingDomainId: domain,
        ttl,
      });
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Add Zone" onClose={onClose}>
      <ListState
        read={providers}
        loading="Asking your DNS plugins"
        empty={
          <Empty title="No DNS Plugin">
            Install a plugin that keeps DNS records and set up its connection
            first.
          </Empty>
        }
      >
        <form onSubmit={submit}>
          <ErrorBox error={error} />
          {providers.data
            ?.filter((p) => p.error)
            .map((p) => (
              <p key={p.id} className="notice" role="note">
                {p.name}: {p.error}
              </p>
            ))}
          <Field label="Zone">
            <select
              required
              value={zone}
              onChange={(e) => setZone(e.target.value)}
            >
              <option value="">Choose…</option>
              {providers.data?.map((p, i) => (
                <optgroup key={p.id} label={p.name}>
                  {p.zones.map((z, j) => (
                    <option key={z.id} value={`${i}:${j}`}>
                      {z.name}
                    </option>
                  ))}
                </optgroup>
              ))}
            </select>
          </Field>
          <Field label="Routing Domain">
            <RefSelect
              kind="routing-domains"
              value={domain}
              none="Global"
              onChange={setDomain}
            />
          </Field>
          <Field label="Keep Records For (Seconds)">
            <input
              type="number"
              required
              min={60}
              max={604800}
              value={ttl}
              onChange={(e) => setTTL(Number(e.target.value))}
            />
          </Field>
          <div className="button-row">
            <button className="primary" type="submit" disabled={busy}>
              Follow Zone
            </button>
            <button type="button" onClick={onClose}>
              Cancel
            </button>
          </div>
        </form>
      </ListState>
    </Modal>
  );
}
