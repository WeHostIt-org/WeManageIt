// Cloud settings (docs/CLOUD.md): the kill switch, what a new server gets,
// firewall templates, and which changes wait for an approval.
import { useEffect, useState, type FormEvent } from "react";
import { OctagonX, Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import ActionGroup from "../../components/ActionGroup";
import { confirmAction } from "../../components/ConfirmDialog";
import { Ago, Panel, Status } from "../../components/workspace";
import { SettingScope } from "../../components/SettingsSection";
import {
  letsIn,
  ruleProblem,
  type FirewallRule,
  type FirewallTemplate,
} from "./account";
import type { Settings } from "./model";

export function SettingsTab({
  settings,
  admin,
  onSaved,
}: {
  settings: Settings;
  admin: boolean;
  onSaved: () => Promise<void>;
}) {
  const [s, setS] = useState(settings),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  // A reload with nothing new must not undo what is being typed.
  useEffect(() => setS(settings), [settings.version]);
  const set = (p: Partial<Settings>) => setS({ ...s, ...p });
  async function save(next: Settings) {
    setBusy(true);
    try {
      setS(await api<Settings>("/cloud/settings", "PUT", next));
      setError("");
      await onSaved();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function kill(on: boolean) {
    if (
      !(await confirmAction(
        on
          ? {
              title: "Stop All Cloud Changes?",
              body: "Nothing is created, resized, stopped or destroyed by anyone or the autoscaler until it is turned off. Reading accounts goes on.",
              confirmLabel: "Stop All Cloud Changes",
              danger: true,
            }
          : {
              title: "Allow Cloud Changes Again?",
              body: "Connections with changes allowed may create, resize, stop, start and destroy servers within their rails again.",
              confirmLabel: "Allow Changes",
            },
      ))
    )
      return;
    await save({
      ...settings,
      paused: on,
      pauseReason: on ? s.pauseReason : "",
    });
  }
  const submit = (e: FormEvent) => {
    e.preventDefault();
    void save(s);
  };
  const check = (
    key: "approveCreate" | "approveDestroy" | "approveChange" | "selfApproval",
    label: string,
  ) => (
    <label className="check">
      <input
        type="checkbox"
        checked={s[key]}
        onChange={(e) => set({ [key]: e.target.checked })}
      />
      {label}
    </label>
  );
  const saveButton = admin && (
    <div className="form-actions">
      <button className="primary" type="submit">
        Save Settings
      </button>
    </div>
  );
  return (
    <>
      <ErrorBox error={error} />
      <Panel title="Kill Switch">
        <p>
          <Status tone={s.paused ? "bad" : "good"}>
            {s.paused ? "Cloud Changes Stopped" : "Cloud Changes Allowed"}
          </Status>
          {s.paused && s.pausedAt && (
            <span className="muted">
              {" "}
              by {s.pausedBy} <Ago at={s.pausedAt} />
              {s.pauseReason && `: ${s.pauseReason}`}
            </span>
          )}
        </p>
        <p className="help-text">
          Stops everything that creates, resizes, stops or destroys a cloud
          server or resource, on every connection, at once. Turning it off asks
          you to sign in again.
        </p>
        {admin && !s.paused && (
          <>
            <Field label="Reason (optional)">
              <input
                value={s.pauseReason}
                maxLength={300}
                onChange={(e) => set({ pauseReason: e.target.value })}
              />
            </Field>
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={() => void kill(true)}
            >
              <OctagonX size={16} aria-hidden="true" /> Stop All Cloud Changes
            </button>
          </>
        )}
        {admin && s.paused && (
          <button
            type="button"
            disabled={busy}
            onClick={() => void kill(false)}
          >
            Allow Changes Again
          </button>
        )}
      </Panel>
      <Panel title="New Servers">
        <SettingScope scope="instance" value={s} />
        <form onSubmit={submit}>
          <fieldset disabled={!admin || busy}>
            <label className="check">
              <input
                type="checkbox"
                checked={s.baseline}
                onChange={(e) => set({ baseline: e.target.checked })}
              />
              Harden a New Server on Its First Boot
            </label>
            <p>
              Sign-in with keys only, automatic security updates, a firewall and
              time sync. What the server&apos;s firewall template lets in stays
              open.
            </p>
            <div className="form-grid">
              <Field
                label="Minutes to Enrol"
                hint="How long a new server has to install the agent, 5 to 120."
              >
                <input
                  type="number"
                  min={5}
                  max={120}
                  value={s.enrolMinutes}
                  onChange={(e) =>
                    set({ enrolMinutes: Number(e.target.value) })
                  }
                />
              </Field>
              <Field
                label="If the Agent Never Enrols"
                hint="The server is billed for as long as it exists."
              >
                <select
                  value={s.enrolCleanup}
                  onChange={(e) =>
                    set({
                      enrolCleanup: e.target.value as Settings["enrolCleanup"],
                    })
                  }
                >
                  <option value="ask">Ask to Destroy It</option>
                  <option value="leave">Leave It</option>
                  <option value="destroy">Destroy It</option>
                </select>
              </Field>
              <Field
                label="Most a Last Snapshot May Cost a Month"
                hint="In the connection's currency. Empty for no limit."
                keepHint
              >
                <input
                  inputMode="decimal"
                  value={s.finalSnapshotMax}
                  onChange={(e) => set({ finalSnapshotMax: e.target.value })}
                />
              </Field>
            </div>
            {saveButton}
          </fieldset>
        </form>
      </Panel>
      <Templates admin={admin} />
      <Panel title="Approvals">
        <form onSubmit={submit}>
          <fieldset disabled={!admin || busy}>
            {check("approveCreate", "Creating a server needs an approval")}
            {check("approveDestroy", "Destroying a server needs an approval")}
            {check(
              "approveChange",
              "Resizing, stopping or starting a server needs an approval",
            )}
            {check("selfApproval", "The person who asked may approve it")}
            <Field
              label="Approver Groups"
              hint="Comma-separated. Empty: any administrator."
            >
              <input
                value={s.approvalGroups.join(", ")}
                onChange={(e) =>
                  set({
                    approvalGroups: e.target.value
                      .split(",")
                      .map((g) => g.trim())
                      .filter(Boolean),
                  })
                }
              />
            </Field>
            <p>
              Deleting a volume, an address or a snapshot always needs an
              approval.
            </p>
            {saveButton}
          </fieldset>
        </form>
        {!admin && (
          <p className="help-text">Only administrators change these.</p>
        )}
      </Panel>
    </>
  );
}

function Templates({ admin }: { admin: boolean }) {
  const [list, setList] = useState<FirewallTemplate[] | null>(null),
    [error, setError] = useState(""),
    [editing, setEditing] = useState<FirewallTemplate | null | undefined>(
      undefined,
    );
  async function load() {
    try {
      setList(await api<FirewallTemplate[]>("/cloud/firewall-templates"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function archive(t: FirewallTemplate) {
    if (
      !(await confirmAction({
        title: `Archive Firewall Template “${t.name}”?`,
        body: "It can no longer be chosen. Servers and firewalls made from it stay as they are.",
        confirmLabel: "Archive Template",
        danger: true,
      }))
    )
      return;
    try {
      await api(`/cloud/firewall-templates/${t.id}/archive`, "POST");
      setError("");
    } catch (e) {
      setError(message(e));
    }
    void load();
  }
  return (
    <Panel
      title="Firewall Templates"
      detail="The provider's firewall and the server's own let in the same."
      flush
      action={
        admin && (
          <button type="button" onClick={() => setEditing(null)}>
            <Plus size={16} aria-hidden="true" /> New Template
          </button>
        )
      }
    >
      <ErrorBox error={error} />
      {list && !list.length && (
        <p className="panel-note muted">
          None yet. A template can cover a new server from its first boot.
        </p>
      )}
      {list && list.length > 0 && (
        <TableWrap label="Firewall templates">
          <table>
            <thead>
              <tr>
                <th>Template</th>
                <th>Lets In</th>
                <th>Changed</th>
                {admin && <th aria-label="Actions" />}
              </tr>
            </thead>
            <tbody>
              {list.map((t) => (
                <tr key={t.id}>
                  <td>
                    <strong>{t.name}</strong>
                  </td>
                  <td>{letsIn(t.rules)}</td>
                  <td>
                    {t.updatedBy}
                    <small>
                      <Ago at={t.updatedAt} />
                    </small>
                  </td>
                  {admin && (
                    <td>
                      <ActionGroup
                        target={t.name}
                        main={[
                          { label: "Edit", onSelect: () => setEditing(t) },
                        ]}
                        more={[
                          {
                            label: "Archive",
                            danger: true,
                            onSelect: () => void archive(t),
                          },
                        ]}
                      />
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {editing !== undefined && (
        <TemplateDialog
          template={editing}
          onClose={() => setEditing(undefined)}
          onSaved={() => {
            setEditing(undefined);
            void load();
          }}
        />
      )}
    </Panel>
  );
}

const newRule = (ports = "", description = ""): FirewallRule => ({
  protocol: "tcp",
  ports,
  sources: [],
  description,
});

function TemplateDialog({
  template,
  onClose,
  onSaved,
}: {
  template: FirewallTemplate | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(template?.name ?? ""),
    // sources stay text while they are typed.
    [rules, setRules] = useState(() =>
      (template?.rules ?? [newRule("22", "SSH")]).map((r) => ({
        ...r,
        from: r.sources.join(", "),
      })),
    ),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const change = (i: number, p: Partial<(typeof rules)[number]>) =>
    setRules(rules.map((r, n) => (n === i ? { ...r, ...p } : r)));
  const problem = rules.map(ruleProblem).find(Boolean) ?? "";
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    const body = {
      name,
      version: template?.version ?? 0,
      rules: rules.map(({ from, ...r }) => ({
        ...r,
        sources: from
          .split(/[\s,]+/)
          .map((x) => x.trim())
          .filter(Boolean),
      })),
    };
    try {
      if (template)
        await api("/cloud/firewall-templates/" + template.id, "PUT", body);
      else await api("/cloud/firewall-templates", "POST", body);
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={template ? "Edit " + template.name : "New Firewall Template"}
      onClose={onClose}
      wide
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            value={name}
            maxLength={60}
            onChange={(e) => setName(e.target.value)}
            required
          />
        </Field>
        <div className="cl-rules">
          {rules.map((r, i) => (
            <div key={i} role="group" aria-label={`Rule ${i + 1}`}>
              <Field label="Protocol">
                <select
                  value={r.protocol}
                  onChange={(e) =>
                    change(i, {
                      protocol: e.target.value as FirewallRule["protocol"],
                    })
                  }
                >
                  <option value="tcp">TCP</option>
                  <option value="udp">UDP</option>
                  <option value="icmp">ICMP</option>
                </select>
              </Field>
              <Field label="Ports">
                <input
                  className="mono"
                  value={r.protocol === "icmp" ? "" : r.ports}
                  placeholder={r.protocol === "icmp" ? "" : "All"}
                  disabled={r.protocol === "icmp"}
                  onChange={(e) => change(i, { ports: e.target.value.trim() })}
                />
              </Field>
              <Field label="From">
                <input
                  className="mono"
                  value={r.from}
                  placeholder="Everywhere"
                  onChange={(e) => change(i, { from: e.target.value })}
                />
              </Field>
              <Field label="Note">
                <input
                  value={r.description}
                  maxLength={60}
                  onChange={(e) => change(i, { description: e.target.value })}
                />
              </Field>
              <button
                type="button"
                aria-label={`Remove rule ${i + 1}`}
                disabled={rules.length === 1}
                onClick={() => setRules(rules.filter((_, n) => n !== i))}
              >
                Remove
              </button>
            </div>
          ))}
        </div>
        <button
          type="button"
          disabled={rules.length >= 30}
          onClick={() => setRules([...rules, { ...newRule(), from: "" }])}
        >
          <Plus size={16} aria-hidden="true" /> Add Rule
        </button>
        {template && (
          <p>
            A change reaches servers created after it. Servers that run already
            keep their firewall as it is.
          </p>
        )}
        {problem && (
          <p className="help-text" role="status">
            {problem}
          </p>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || !name.trim() || !!problem}
          >
            Save Template
          </button>
        </div>
      </form>
    </Modal>
  );
}
