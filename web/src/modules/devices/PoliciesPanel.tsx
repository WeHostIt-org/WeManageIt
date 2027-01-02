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
import { Findings } from "./DevicePanel";
import {
  deviceHash,
  parseSoftware,
  policyKinds,
  policyStates,
  softwareLines,
  type Group,
  type Policy,
  type PolicyDetail,
  type PolicyKind,
  type PolicyState,
  type Spec,
} from "./model";

type Script = { id: string; name: string; settings?: { placement?: string } };

const order: PolicyState[] = [
  "violation",
  "unknown",
  "compliant",
  "not-applicable",
];

// PoliciesPanel lists what groups of devices should be like. A policy only
// says how each device stands; it changes nothing on it.
export default function PoliciesPanel({ admin }: { admin: boolean }) {
  const read = useList<Policy[]>("/devices/policies");
  const [editing, setEditing] = useState<Policy | "new" | null>(null),
    [open, setOpen] = useState(""),
    [error, setError] = useState("");
  async function remove(p: Policy) {
    if (
      !(await confirmAction({
        title: targetTitle("Remove", { kind: "Policy", names: [p.name] }),
        body: "Its results go with it. Nothing changes on the devices.",
        confirmLabel: "Remove Policy",
        danger: true,
      }))
    )
      return;
    try {
      await api("/devices/policies/" + p.id, "DELETE");
      setError("");
    } catch (e) {
      setError(message(e));
    }
    void read.retry();
  }
  return (
    <section className="panel" aria-label="Policies">
      <div className="panel-heading">
        <h2>Policies</h2>
        {admin && (
          <button onClick={() => setEditing("new")}>
            <Plus size={16} aria-hidden="true" />
            New Policy
          </button>
        )}
      </div>
      <HelpTip doc="devices" section="Groups and Policies">
        A policy says how the devices of its groups stand. It changes nothing on
        them.
      </HelpTip>
      <ErrorBox error={error} />
      {editing && (
        <PolicyDialog
          policy={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void read.retry();
          }}
        />
      )}
      {open && (
        <ResultsDialog
          id={open}
          admin={admin}
          onClose={() => {
            setOpen("");
            void read.retry();
          }}
        />
      )}
      <ListState
        read={read}
        loading="Loading policies"
        empty={
          <Empty title="No Policies Yet">
            A policy can ask for software, encryption, security updates, an
            approved baseline or a script that ran.
          </Empty>
        }
      >
        <TableWrap>
          <table aria-label="Policies">
            <thead>
              <tr>
                <th>Policy</th>
                <th>Kind</th>
                <th>Devices</th>
                <th>Actions</th>
              </tr>
            </thead>
            <tbody>
              {read.data?.map((p) => (
                <tr key={p.id}>
                  <td>
                    <strong>{p.name}</strong> {!p.enabled && <Badge>Off</Badge>}
                    {p.description && <small>{p.description}</small>}
                  </td>
                  <td>
                    {policyKinds[p.kind].label}
                    {p.script && <small>{p.script}</small>}
                  </td>
                  <td>
                    {order.some((s) => p.counts[s]) ? (
                      order.map(
                        (s) =>
                          !!p.counts[s] && (
                            <span key={s}>
                              <Badge tone={policyStates[s].tone}>
                                {p.counts[s]} {policyStates[s].label}
                              </Badge>{" "}
                            </span>
                          ),
                      )
                    ) : (
                      <span className="muted">None</span>
                    )}
                  </td>
                  <td>
                    <ActionGroup
                      target={p.name}
                      main={[
                        { label: "Results", onSelect: () => setOpen(p.id) },
                        ...(admin
                          ? [{ label: "Edit", onSelect: () => setEditing(p) }]
                          : []),
                      ]}
                      more={
                        admin
                          ? [
                              {
                                label: "Remove",
                                danger: true,
                                onSelect: () => void remove(p),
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
        </TableWrap>
      </ListState>
    </section>
  );
}

function ResultsDialog({
  id,
  admin,
  onClose,
}: {
  id: string;
  admin: boolean;
  onClose: () => void;
}) {
  const read = useList<PolicyDetail>("/devices/policies/" + id, {
    isEmpty: () => false,
  });
  const [all, setAll] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [started, setStarted] = useState(false);
  const p = read.data;
  async function run() {
    setBusy(true);
    setError("");
    try {
      await api("/devices/policies/" + id + "/run", "POST", { all });
      setStarted(true);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
      void read.retry();
    }
  }
  return (
    <Modal title={p?.name ?? "Policy"} onClose={onClose} wide>
      <ErrorBox error={error} />
      <ListState read={read} loading="Loading results" empty={null}>
        {p && (
          <>
            {p.kind === "script" && admin && (
              <>
                {started && (
                  <div className="success" role="status">
                    The run was made. It starts once it is approved.
                  </div>
                )}
                <label className="check">
                  <input
                    type="checkbox"
                    checked={all}
                    onChange={(e) => setAll(e.target.checked)}
                  />
                  Also on devices where it already succeeded
                </label>
                <div className="button-row">
                  <button disabled={busy} onClick={() => void run()}>
                    Run on Devices That Missed It
                  </button>
                </div>
              </>
            )}
            {p.results.length ? (
              <TableWrap>
                <table aria-label={"Results of " + p.name}>
                  <thead>
                    <tr>
                      <th>Device</th>
                      <th>Result</th>
                      <th>Findings</th>
                      <th>Since</th>
                    </tr>
                  </thead>
                  <tbody>
                    {[...p.results]
                      .sort(
                        (a, b) =>
                          order.indexOf(a.state) - order.indexOf(b.state),
                      )
                      .map((r) => (
                        <tr key={r.deviceId}>
                          <td>
                            <a href={deviceHash(r.deviceId)}>{r.device}</a>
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
            ) : (
              <Empty title="No Devices">
                Its groups have no devices you can see, or it is off.
              </Empty>
            )}
          </>
        )}
      </ListState>
    </Modal>
  );
}

function PolicyDialog({
  policy,
  onClose,
  onSaved,
}: {
  policy: Policy | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(policy?.name ?? ""),
    [description, setDescription] = useState(policy?.description ?? ""),
    [kind, setKind] = useState<PolicyKind>(policy?.kind ?? "software"),
    [groupIds, setGroups] = useState(policy?.groupIds ?? []),
    [spec, setSpec] = useState<Spec>(policy?.spec ?? {}),
    [required, setRequired] = useState(softwareLines(policy?.spec.required)),
    [forbidden, setForbidden] = useState(softwareLines(policy?.spec.forbidden)),
    [enabled, setEnabled] = useState(policy?.enabled ?? true),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const groups = useList<Group[]>("/devices/groups");
  const scripts = useList<Script[]>(kind === "script" ? "/actions" : null);
  const set = (p: Partial<Spec>) => setSpec((s) => ({ ...s, ...p }));
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const body = {
        name: name.trim(),
        description: description.trim(),
        kind,
        groupIds,
        spec:
          kind === "software"
            ? {
                required: parseSoftware(required),
                forbidden: parseSoftware(forbidden),
                reportDays: spec.reportDays,
              }
            : kind === "security"
              ? {
                  diskEncryption: spec.diskEncryption,
                  secureBoot: spec.secureBoot,
                  securityUpdates: spec.securityUpdates,
                  restarted: spec.restarted,
                  antivirus: spec.antivirus,
                  firewall: spec.firewall,
                  supported: spec.supported,
                  reportDays: spec.reportDays,
                }
              : kind === "script"
                ? { actionId: spec.actionId, catchUp: spec.catchUp }
                : {},
        enabled,
        version: policy?.version ?? 0,
      };
      await (policy
        ? api("/devices/policies/" + policy.id, "PUT", body)
        : api("/devices/policies", "POST", body));
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const check = (
    key:
      | "diskEncryption"
      | "secureBoot"
      | "securityUpdates"
      | "restarted"
      | "antivirus"
      | "firewall"
      | "supported"
      | "catchUp",
    label: string,
  ) => (
    <label className="check">
      <input
        type="checkbox"
        checked={!!spec[key]}
        onChange={(e) => set({ [key]: e.target.checked })}
      />
      {label}
    </label>
  );
  return (
    <Modal
      title={policy ? "Edit " + policy.name : "New Policy"}
      onClose={onClose}
      medium
    >
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            required
            maxLength={80}
            placeholder="Office laptops"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label="Description">
          <input
            maxLength={300}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <Field label="Kind">
          <select
            value={kind}
            disabled={!!policy}
            onChange={(e) => setKind(e.target.value as PolicyKind)}
          >
            {(Object.keys(policyKinds) as PolicyKind[]).map((k) => (
              <option key={k} value={k}>
                {policyKinds[k].label}
              </option>
            ))}
          </select>
        </Field>
        <p className="muted">{policyKinds[kind].text}</p>
        {kind === "software" && (
          <>
            <Field
              label="Must Be Installed"
              hint="One package to a line, with the lowest version after it if it matters."
            >
              <textarea
                rows={4}
                spellCheck={false}
                placeholder={"openssl 3.0.13\nfail2ban"}
                value={required}
                onChange={(e) => setRequired(e.target.value)}
              />
            </Field>
            <Field
              label="Must Not Be Installed"
              hint="One package to a line. An asterisk at the end matches the rest of a name. With a version, only older ones are forbidden."
            >
              <textarea
                rows={4}
                spellCheck={false}
                placeholder="telnetd"
                value={forbidden}
                onChange={(e) => setForbidden(e.target.value)}
              />
            </Field>
          </>
        )}
        {kind === "security" && (
          <fieldset>
            <legend>What Must Be True</legend>
            {check("diskEncryption", "The disks are encrypted")}
            {check("secureBoot", "Secure Boot is on")}
            {check("securityUpdates", "No security update waits")}
            {check("restarted", "No restart is needed")}
          </fieldset>
        )}
        {kind === "security" && (
          <fieldset>
            <legend>Windows Only</legend>
            {check("antivirus", "An antivirus is on and up to date")}
            {check("firewall", "The firewall is on for every network")}
            {check("supported", "Microsoft still gives security updates")}
          </fieldset>
        )}
        {(kind === "software" || kind === "security") && (
          <Field
            label="Trust a Report For (Days)"
            hint="Older reports count as not known, never as compliant."
          >
            <input
              type="number"
              min={1}
              max={90}
              value={spec.reportDays || 7}
              onChange={(e) => set({ reportDays: Number(e.target.value) })}
            />
          </Field>
        )}
        {kind === "script" && (
          <>
            <Field
              label="Action"
              hint="Only Actions that run on Server hosts work here."
            >
              <select
                required
                value={spec.actionId ?? ""}
                onChange={(e) => set({ actionId: e.target.value })}
              >
                <option value="">Choose an Action</option>
                {scripts.data
                  ?.filter((s) => s.settings?.placement === "host")
                  .map((s) => (
                    <option key={s.id} value={s.id}>
                      {s.name}
                    </option>
                  ))}
              </select>
            </Field>
            {check("catchUp", "Ask to run it on devices that missed it")}
            <p className="muted">Each run waits for its approval.</p>
          </>
        )}
        <fieldset>
          <legend>Groups</legend>
          {groups.data?.length ? (
            groups.data.map((g) => (
              <label className="check" key={g.id}>
                <input
                  type="checkbox"
                  checked={groupIds.includes(g.id)}
                  onChange={(e) =>
                    setGroups(
                      e.target.checked
                        ? [...groupIds, g.id]
                        : groupIds.filter((x) => x !== g.id),
                    )
                  }
                />
                {g.name}
              </label>
            ))
          ) : (
            <p className="muted">Make a group in Fleets first.</p>
          )}
        </fieldset>
        <label className="check">
          <input
            type="checkbox"
            checked={enabled}
            onChange={(e) => setEnabled(e.target.checked)}
          />
          Check this policy
        </label>
        <div className="button-row">
          <button className="primary" type="submit" disabled={busy}>
            Save Policy
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
