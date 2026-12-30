import {
  useCallback,
  useContext,
  useEffect,
  useState,
  type FormEvent,
} from "react";
import { Plus, Send } from "lucide-react";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Ago, Panel, ResourceHeader, Status } from "../../components/workspace";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { InTenant } from "../../lib/in-tenant";
import { confirmAction } from "../../components/ConfirmDialog";
import { SeverityTag, StateText } from "./Incidents";
import {
  metric,
  incidentHash,
  kindWord,
  type ContactMethod,
  type Incident,
  type Policy,
  type Report,
  type Rule,
  type Shift,
} from "./model";
import { MyAvailability } from "./OnCallPeople";
import { PushPanel } from "../notify/PushPanel";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import { SettingScope } from "../../components/SettingsSection";

const contactKinds: [string, string, string[]][] = [
  ["email", "Email", ["address"]],
  ["sms", "SMS", ["number"]],
  ["ntfy", "ntfy", ["url", "token"]],
  ["pushover", "Pushover", ["userKey", "appToken"]],
  ["slack", "Slack webhook", ["url"]],
  ["discord", "Discord webhook", ["url"]],
  ["teams", "Teams workflow", ["webhookUrl"]],
  ["telegram", "Telegram", ["token", "chatId"]],
  ["apprise", "Apprise", ["url", "targets", "tag"]],
  ["webhook", "Webhook", ["url", "secret"]],
];

type FieldInfo = {
  label: string;
  hint?: string;
  placeholder?: string;
  optional?: boolean;
  secret?: boolean;
  lines?: boolean;
};

// fieldInfo labels a contact method's field; secret fields are masked and
// optional ones may stay empty.
function fieldInfo(kind: string, key: string): FieldInfo {
  if (kind === "apprise") {
    return (
      {
        url: {
          label: "Apprise API address",
          hint: "The Apprise Core add-on or your own Apprise API, /notify/<key> or /notify. Put credentials in the address.",
          placeholder: "http://wmi:password@apprise:8000/notify/oncall",
        },
        targets: {
          label: "Apprise URLs",
          hint: "Only with /notify: one per line, such as matrix://…, signal://…, msteams://… or gotify://…",
          optional: true,
          lines: true,
        },
        tag: {
          label: "Tag",
          hint: "Only with /notify/<key>: send to the saved URLs with this tag. Commas mean any, spaces all.",
          optional: true,
        },
      } as Record<string, FieldInfo>
    )[key];
  }
  const labels: Record<string, FieldInfo> = {
    address: { label: "Email address" },
    number: {
      label: "Phone number",
      hint: "International form, such as +447700900123",
    },
    url: { label: "URL" },
    token: { label: "Token", optional: true, secret: true },
    secret: { label: "Signing secret", optional: true, secret: true },
    chatId: { label: "Chat ID" },
    userKey: { label: "User key", secret: true },
    appToken: { label: "App token", secret: true },
    webhookUrl: { label: "Webhook URL" },
  };
  return labels[key] ?? { label: key, secret: /token|secret|key/i.test(key) };
}

// MyOnCall is the person's own page: shifts, incidents, contact methods
// and notification rules.
export function MyOnCall({ userId }: { userId: string }) {
  const [me, setMe] = useState<{
    shifts: Shift[];
    incidents: Incident[];
    onCallNow: boolean;
    unavailableNow: boolean;
  } | null>(null);
  const [methods, setMethods] = useState<ContactMethod[] | null>(null);
  const [rules, setRules] = useState<{
    high: { delayMinutes: number; contactMethodId: string }[];
    low: { delayMinutes: number; contactMethodId: string }[];
  }>({ high: [], low: [] });
  const [adding, setAdding] = useState(false);
  const [verifying, setVerifying] = useState<ContactMethod | null>(null);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const load = useCallback(() => {
    api<typeof me>("/me/oncall")
      .then(setMe)
      .catch((e) => setError(message(e)));
    api<ContactMethod[]>("/me/contact-methods")
      .then(setMethods)
      .catch(() => {});
    api<typeof rules>("/me/notification-rules")
      .then(setRules)
      .catch(() => {});
  }, []);
  useEffect(load, [load]);
  useLive(
    ["api:/me/contact-methods", "api:/me/notification-rules", "api:/me/oncall"],
    load,
  );
  async function test(c: ContactMethod) {
    try {
      const r = await api<{ ok: boolean; message: string; codeSent: boolean }>(
        `/me/contact-methods/${c.id}/test`,
        "POST",
        {},
      );
      setNote(
        r.codeSent
          ? "A code was sent; enter it to verify."
          : r.ok
            ? "Test sent."
            : "Test failed: " + r.message,
      );
      if (r.codeSent) setVerifying(c);
      load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function remove(c: ContactMethod) {
    try {
      await api(`/me/contact-methods/${c.id}`, "DELETE");
      load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function saveRule(
    urgency: "high" | "low",
    id: string,
    delay: number,
    on: boolean,
  ) {
    const list = rules[urgency].filter(
      (r) => !(r.contactMethodId === id && r.delayMinutes === delay),
    );
    if (on) list.push({ contactMethodId: id, delayMinutes: delay });
    try {
      setRules(
        await api<typeof rules>("/me/notification-rules", "PUT", {
          ...rules,
          [urgency]: list,
        }),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <div className="workspace-page inc-page">
      <ResourceHeader
        title="My On-Call"
        meta={
          me?.unavailableNow
            ? "You are unavailable now"
            : me?.onCallNow
              ? "You are on call now"
              : "Not on call now"
        }
      />
      <ErrorBox error={error} />
      {note && <p role="status">{note}</p>}
      <Panel title="Your Shifts" meta="Next 30 days" flush>
        <ul className="inc-list">
          {me?.shifts.length === 0 && <li>No shifts</li>}
          {me?.shifts.map((s, n) => (
            <li key={n}>
              {s.name}: {formatDateTime(s.starts)} – {formatDateTime(s.ends)}
            </li>
          ))}
        </ul>
      </Panel>
      <Panel title="Incidents You Are On" flush>
        <ul className="inc-list">
          {me?.incidents.length === 0 && <li>None open</li>}
          {me?.incidents.map((i) => (
            <li key={i.id}>
              <a href={incidentHash(i.number)}>
                INC-{i.number}: {i.title}
              </a>{" "}
              <SeverityTag severity={i.severity} /> <StateText incident={i} />
            </li>
          ))}
        </ul>
      </Panel>
      <MyAvailability me={userId} onChange={load} />
      <PushPanel onChange={load} />
      <Panel
        title="Contact Methods"
        action={
          <button type="button" onClick={() => setAdding(true)}>
            <Plus size={16} aria-hidden="true" /> Add
          </button>
        }
        flush
      >
        {methods?.length === 0 ? (
          <Empty
            title="No Contact Methods"
            action={
              <button
                type="button"
                className="primary"
                onClick={() => setAdding(true)}
              >
                <Plus size={16} aria-hidden="true" /> Add a Contact Method
              </button>
            }
          >
            Add how incident pages reach you.
          </Empty>
        ) : (
          <TableWrap>
            <table className="inc-table">
              <caption className="sr-only">
                Contact methods and when each pages you
              </caption>
              <thead>
                <tr>
                  <th scope="col">Method</th>
                  <th scope="col">Verified</th>
                  <th scope="col">High Urgency</th>
                  <th scope="col">Low Urgency</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {methods?.map((c) => (
                  <tr key={c.id}>
                    <td>
                      {c.label}{" "}
                      <small>
                        {[kindWord(c.kind), c.hint].filter(Boolean).join(" · ")}
                      </small>
                    </td>
                    <td>
                      <Status tone={c.verified ? "good" : "warn"}>
                        {c.verified ? "Verified" : "Not verified"}
                      </Status>
                    </td>
                    {(["high", "low"] as const).map((u) => (
                      <td key={u}>
                        <select
                          aria-label={`${u} urgency delay for ${c.label}`}
                          value={String(
                            rules[u].find((r) => r.contactMethodId === c.id)
                              ?.delayMinutes ?? "off",
                          )}
                          onChange={async (e) => {
                            const old = rules[u].find(
                              (r) => r.contactMethodId === c.id,
                            );
                            if (old)
                              await saveRule(u, c.id, old.delayMinutes, false);
                            if (e.target.value !== "off")
                              await saveRule(
                                u,
                                c.id,
                                Number(e.target.value),
                                true,
                              );
                          }}
                        >
                          <option value="off">Off</option>
                          <option value="0">At once</option>
                          <option value="5">After 5 min</option>
                          <option value="15">After 15 min</option>
                        </select>
                      </td>
                    ))}
                    <td className="inc-actions">
                      <button type="button" onClick={() => test(c)}>
                        <Send size={14} aria-hidden="true" /> Test
                      </button>
                      <button
                        type="button"
                        className="danger"
                        onClick={() => remove(c)}
                      >
                        Remove
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </Panel>
      {adding && (
        <AddContact
          onClose={() => setAdding(false)}
          onSaved={() => {
            setAdding(false);
            load();
          }}
        />
      )}
      {verifying && (
        <Verify
          method={verifying}
          onClose={() => setVerifying(null)}
          onSaved={() => {
            setVerifying(null);
            load();
          }}
        />
      )}
    </div>
  );
}

export function AddContact({
  onClose,
  onSaved,
  base = "/me/contact-methods",
}: {
  onClose: () => void;
  onSaved: () => void;
  // base is where the method is added: your own, or an external
  // subscriber's (Notifications).
  base?: string;
}) {
  const [kind, setKind] = useState("email");
  const [label, setLabel] = useState("");
  const [fields, setFields] = useState<Record<string, string>>({});
  const [error, setError] = useState("");
  const keys = contactKinds.find((k) => k[0] === kind)?.[2] ?? [];
  async function save(e: FormEvent) {
    e.preventDefault();
    const sent: Record<string, string> = {};
    keys.forEach((k) => fields[k] && (sent[k] = fields[k]));
    try {
      await api(base, "POST", { kind, label, fields: sent });
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title="Add a Contact Method" onClose={onClose}>
      <form className="inc-form" onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Kind">
          <select value={kind} onChange={(e) => setKind(e.target.value)}>
            {contactKinds.map(([k, name]) => (
              <option key={k} value={k}>
                {name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Label">
          <input
            required
            maxLength={60}
            value={label}
            onChange={(e) => setLabel(e.target.value)}
          />
        </Field>
        {keys.map((k) => {
          const info = fieldInfo(kind, k);
          return (
            <Field
              helpDoc="incidents"
              key={kind + k}
              label={info.optional ? info.label + " (optional)" : info.label}
              hint={info.hint}
            >
              {info.lines ? (
                <textarea
                  rows={3}
                  spellCheck={false}
                  autoComplete="off"
                  value={fields[k] ?? ""}
                  onChange={(e) =>
                    setFields({ ...fields, [k]: e.target.value })
                  }
                />
              ) : (
                <input
                  required={!info.optional}
                  type={info.secret ? "password" : "text"}
                  autoComplete="off"
                  placeholder={info.placeholder}
                  value={fields[k] ?? ""}
                  onChange={(e) =>
                    setFields({ ...fields, [k]: e.target.value })
                  }
                />
              )}
            </Field>
          );
        })}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Add
          </button>
        </div>
      </form>
    </Modal>
  );
}

export function Verify({
  method,
  onClose,
  onSaved,
  base = "/me/contact-methods",
}: {
  method: ContactMethod;
  onClose: () => void;
  onSaved: () => void;
  base?: string;
}) {
  const [code, setCode] = useState("");
  const [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      await api(`${base}/${method.id}/verify`, "POST", { code });
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title={"Verify " + method.label} onClose={onClose}>
      <form className="inc-form" onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Code">
          <input
            required
            inputMode="numeric"
            autoComplete="one-time-code"
            maxLength={6}
            value={code}
            onChange={(e) => setCode(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="submit" className="primary">
            Verify
          </button>
        </div>
      </form>
    </Modal>
  );
}

// IncidentRules lists the rules in order, with a test against a sample.
export function IncidentRules() {
  const [rules, setRules] = useState<Rule[] | null>(null);
  const [error, setError] = useState("");
  const [sample, setSample] = useState({
    type: "container_state",
    level: "critical",
    title: "web-1 stopped",
  });
  const [result, setResult] = useState<{
    action: string;
    severity: number;
    title: string;
    matched: Rule | null;
  } | null>(null);
  const load = useCallback(() => {
    api<Rule[]>("/incident-rules")
      .then(setRules)
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(load, [load]);
  async function toggle(r: Rule) {
    try {
      await api("/incident-rules/" + r.id, "PUT", {
        ...r,
        enabled: !r.enabled,
      });
      load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function move(index: number, by: number) {
    if (!rules) return;
    const ids = rules.map((r) => r.id);
    const [x] = ids.splice(index, 1);
    ids.splice(index + by, 0, x);
    try {
      setRules(await api<Rule[]>("/incident-rules/reorder", "POST", { ids }));
    } catch (e) {
      setError(message(e));
    }
  }
  async function test(e: FormEvent) {
    e.preventDefault();
    try {
      setResult(await api("/incident-rules/test", "POST", sample));
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <div className="workspace-page inc-page">
      <ResourceHeader
        title="Incident Rules"
        meta={
          <HelpTip as="span" doc="incidents">
            Evaluated in order; the first that matches decides
          </HelpTip>
        }
      />
      <ErrorBox error={error} />
      <Panel title="Rules" flush>
        <ol className="inc-rules">
          {rules?.map((r, n) => (
            <li key={r.id}>
              <label className="inc-check">
                <input
                  type="checkbox"
                  checked={r.enabled}
                  onChange={() => toggle(r)}
                />{" "}
                {r.name}
              </label>
              <small>
                {r.source} → {r.action}
                {r.severity ? ` SEV${r.severity}` : ""}
                {r.escalationPolicyId ? " · pages" : " · no policy"}
              </small>
              <span className="inc-actions">
                <button
                  type="button"
                  disabled={n === 0}
                  onClick={() => move(n, -1)}
                  aria-label={"Move " + r.name + " up"}
                >
                  ↑
                </button>
                <button
                  type="button"
                  disabled={n === rules.length - 1}
                  onClick={() => move(n, 1)}
                  aria-label={"Move " + r.name + " down"}
                >
                  ↓
                </button>
              </span>
            </li>
          ))}
        </ol>
      </Panel>
      <Panel title="Test the Rules">
        <form className="inc-inline" onSubmit={test}>
          <input
            aria-label="Alert type"
            value={sample.type}
            onChange={(e) => setSample({ ...sample, type: e.target.value })}
          />
          <select
            aria-label="Level"
            value={sample.level}
            onChange={(e) => setSample({ ...sample, level: e.target.value })}
          >
            <option>info</option>
            <option>warning</option>
            <option>critical</option>
          </select>
          <input
            aria-label="Title"
            value={sample.title}
            onChange={(e) => setSample({ ...sample, title: e.target.value })}
          />
          <button type="submit">Test</button>
        </form>
        {result && (
          <p role="status">
            {result.matched
              ? `“${result.matched.name}”: ${result.action}, SEV${result.severity}, titled “${result.title}”`
              : "No rule matches; no incident opens."}
          </p>
        )}
      </Panel>
    </div>
  );
}

type Integration = {
  id: string;
  name: string;
  format: string;
  tokenHint: string;
  endpoint: string;
  eventsTotal: number;
  lastEventAt: string | null;
  lastError: string;
  enabled: boolean;
  defaultSeverity: number;
  escalationPolicyId?: string;
  assetId?: string;
  version: number;
};

// IncidentIntegrations manages inbound event endpoints.
export function IncidentIntegrations() {
  const [list, setList] = useState<Integration[] | null>(null);
  const [created, setCreated] = useState<{
    endpoint: string;
    token: string;
  } | null>(null);
  const [name, setName] = useState("");
  const [format, setFormat] = useState("alertmanager");
  const [severity, setSeverity] = useState(3);
  const [policy, setPolicy] = useState("");
  const [policies, setPolicies] = useState<Policy[]>([]);
  const [error, setError] = useState("");
  const load = useCallback(() => {
    api<Integration[]>("/incident-integrations")
      .then(setList)
      .catch((e) => setError(message(e)));
    api<Policy[]>("/escalation-policies")
      .then(setPolicies)
      .catch(() => {});
  }, []);
  useEffect(load, [load]);
  async function add(e: FormEvent) {
    e.preventDefault();
    try {
      setCreated(
        await api("/incident-integrations", "POST", {
          name,
          format,
          defaultSeverity: severity,
          escalationPolicyId: policy || undefined,
        }),
      );
      setName("");
      load();
    } catch (err) {
      setError(message(err));
    }
  }
  async function route(x: Integration, escalationPolicyId: string) {
    try {
      await api("/incident-integrations/" + x.id, "PUT", {
        name: x.name,
        format: x.format,
        enabled: x.enabled,
        defaultSeverity: x.defaultSeverity,
        assetId: x.assetId,
        version: x.version,
        escalationPolicyId: escalationPolicyId || undefined,
      });
      load();
    } catch (err) {
      setError(message(err));
    }
  }
  async function renew(x: Integration) {
    if (
      !(await confirmAction({
        title: `Make a New Token for ${x.name}?`,
        body: "The current token stops working at once.",
        confirmLabel: "New Token",
      }))
    )
      return;
    try {
      setCreated(await api(`/incident-integrations/${x.id}/token`, "POST"));
      load();
    } catch (err) {
      setError(message(err));
    }
  }
  async function remove(x: Integration) {
    if (
      !(await confirmAction({
        title: `Delete ${x.name}?`,
        body: "Its events are refused from now on. Incidents they opened stay.",
        confirmLabel: "Delete Integration",
        danger: true,
      }))
    )
      return;
    try {
      await api("/incident-integrations/" + x.id, "DELETE");
      load();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <div className="workspace-page inc-page">
      <ResourceHeader
        title="Inbound Integrations"
        meta={
          <HelpTip as="span" doc="incidents">
            Events from Alertmanager, Grafana and other systems
          </HelpTip>
        }
      />
      <ErrorBox error={error} />
      {created && (
        <Panel title="Copy the Token Now">
          <p>
            Send events to <code>{created.endpoint}</code> with the header{" "}
            <code>Authorization: Token {created.token}</code>. The token is not
            shown again.
          </p>
        </Panel>
      )}
      <Panel title="Integrations" flush>
        <ul className="inc-list">
          {list?.length === 0 && <li>No integrations</li>}
          {list?.map((x) => (
            <li key={x.id}>
              <strong>{x.name}</strong>{" "}
              <span className="kind-tag">{x.format}</span>{" "}
              <small>token …{x.tokenHint}</small>
              <small>
                {" "}
                · {x.eventsTotal} events
                {x.lastEventAt && (
                  <>
                    , last <Ago at={x.lastEventAt} />
                  </>
                )}
              </small>
              {x.lastError && <Status tone="bad">{x.lastError}</Status>}
              <span className="inc-actions">
                <label>
                  Pages{" "}
                  <select
                    value={x.escalationPolicyId ?? ""}
                    onChange={(e) => route(x, e.target.value)}
                  >
                    <option value="">Nobody</option>
                    {policies.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.name}
                      </option>
                    ))}
                  </select>
                </label>
                <button type="button" onClick={() => renew(x)}>
                  New Token
                </button>
                <button
                  type="button"
                  className="danger"
                  onClick={() => remove(x)}
                >
                  Delete
                </button>
              </span>
            </li>
          ))}
        </ul>
        <form className="inc-inline" onSubmit={add}>
          <input
            aria-label="Name"
            required
            placeholder="Name"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
          <select
            aria-label="Format"
            value={format}
            onChange={(e) => setFormat(e.target.value)}
          >
            <option value="alertmanager">Alertmanager</option>
            <option value="grafana">Grafana</option>
            <option value="events_v2">Events v2 (PagerDuty-shaped)</option>
            <option value="generic">Generic</option>
          </select>
          <select
            aria-label="Severity when an event names none"
            value={severity}
            onChange={(e) => setSeverity(Number(e.target.value))}
          >
            {[1, 2, 3, 4].map((s) => (
              <option key={s} value={s}>
                SEV{s}
              </option>
            ))}
          </select>
          <select
            aria-label="Escalation policy"
            value={policy}
            onChange={(e) => setPolicy(e.target.value)}
          >
            <option value="">Pages Nobody</option>
            {policies.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
          <button type="submit">Add</button>
        </form>
      </Panel>
    </div>
  );
}

// IncidentReports shows MTTA, MTTR and on-call load.
export function IncidentReports() {
  const [groupBy, setGroupBy] = useState("severity");
  const tenant = useContext(InTenant);
  const [report, setReport] = useState<Report | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    api<Report>("/incidents/reports?groupBy=" + groupBy)
      .then(setReport)
      .catch((e) => setError(message(e)));
  }, [groupBy]);
  return (
    <div className="workspace-page inc-page">
      <ResourceHeader
        title="Incident Reports"
        meta={
          report
            ? `Last 30 days, ${formatDate(report.from)} to ${formatDate(report.to)}`
            : "Last 30 days"
        }
        actions={
          <label>
            Group by{" "}
            <select
              value={groupBy}
              onChange={(e) => setGroupBy(e.target.value)}
            >
              <option value="severity">Severity</option>
              <option value="source">Source</option>
              {!tenant && <option value="team">Team</option>}
              <option value="week">Week</option>
              {!tenant && <option value="asset">Asset</option>}
            </select>
          </label>
        }
      />
      <ErrorBox error={error} />
      <Panel title="Time to Acknowledge and Resolve" flush>
        <TableWrap>
          <table className="inc-table">
            <caption className="sr-only">Incident metrics by {groupBy}</caption>
            <thead>
              <tr>
                <th scope="col">{groupBy}</th>
                <th scope="col">Incidents</th>
                <th scope="col">MTTA</th>
                <th scope="col">Median TTA</th>
                <th scope="col">p90 TTA</th>
                <th scope="col">MTTR</th>
                <th scope="col">Median TTR</th>
                <th scope="col">p90 TTR</th>
              </tr>
            </thead>
            <tbody>
              {report &&
                [report.total, ...report.groups].map((g) => (
                  <tr key={g.key}>
                    <th scope="row">{g.key || "—"}</th>
                    <td>{g.count}</td>
                    <td>{metric(g.mtta, g.acknowledged)}</td>
                    <td>{metric(g.medianTta, g.acknowledged)}</td>
                    <td>{metric(g.p90Tta, g.acknowledged)}</td>
                    <td>{metric(g.mttr, g.resolved)}</td>
                    <td>{metric(g.medianTtr, g.resolved)}</td>
                    <td>{metric(g.p90Ttr, g.resolved)}</td>
                  </tr>
                ))}
            </tbody>
          </table>
        </TableWrap>
      </Panel>
      <Panel title="On-Call Load" flush>
        {report?.people.length === 0 ? (
          <p className="inc-pad">No pages</p>
        ) : (
          <TableWrap>
            <table className="inc-table">
              <caption className="sr-only">Pages per person</caption>
              <thead>
                <tr>
                  <th scope="col">Person</th>
                  <th scope="col">Pages</th>
                  <th scope="col">Incidents</th>
                  <th scope="col">Off-Hours Pages</th>
                  <th scope="col">Off-Hours Incidents</th>
                  <th scope="col">Acknowledged</th>
                  <th scope="col">Median Time to Acknowledge</th>
                  <th scope="col">Failed</th>
                </tr>
              </thead>
              <tbody>
                {report?.people.map((p) => (
                  <tr key={p.username}>
                    <th scope="row">{p.username}</th>
                    <td>{p.pages}</td>
                    <td>{p.incidents}</td>
                    <td>{p.offHours}</td>
                    <td>{p.offHoursIncidents}</td>
                    <td>{p.acknowledged}</td>
                    <td>{metric(p.medianTta, p.acknowledged)}</td>
                    <td>{p.failed}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
        {report && (
          <p className="inc-pad inc-quiet">
            Off-hours is any time outside {report.officeHours}.{" "}
            <a href="#Incident%20settings">Incident Settings</a> sets office
            hours.
          </p>
        )}
      </Panel>
    </div>
  );
}

type Settings = {
  groupMinutes: number;
  reopenMinutes: number;
  linkHours: number;
  retentionDays: number;
  timelineAuditDetails: boolean;
  privateHosts: string[];
  pushConfirmSeconds: number;
  holdLowUrgency: boolean;
  officeStart: string;
  officeEnd: string;
  officeTimezone: string;
  officeWeekends: boolean;
  version: number;
};

// IncidentSettings are the instance's incident settings.
export function IncidentSettings() {
  const [s, setS] = useState<Settings | null>(null);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  const tenant = useContext(InTenant);
  useEffect(() => {
    api<Settings>("/incidents/settings")
      .then(setS)
      .catch((e) => setError(message(e)));
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      setS(await api<Settings>("/incidents/settings", "PUT", s));
      setSaved(true);
    } catch (err) {
      setError(message(err));
    }
  }
  if (!s) return <ErrorBox error={error} />;
  const num = (k: keyof Settings, label: string, min: number, max: number) => (
    <Field label={label}>
      <input
        type="number"
        min={min}
        max={max}
        value={s[k] as number}
        onChange={(e) => setS({ ...s, [k]: Number(e.target.value) })}
      />
    </Field>
  );
  return (
    <div className="workspace-page inc-page">
      <ResourceHeader title="Incident Settings" />
      <ErrorBox error={error} />
      <form className="inc-form" onSubmit={save}>
        {!tenant && <SettingScope scope="instance" value={s} />}

        {num(
          "groupMinutes",
          "Group signals about the same service within (minutes)",
          0,
          1440,
        )}
        {num(
          "reopenMinutes",
          "Reopen instead of opening again within (minutes)",
          0,
          1440,
        )}
        {num("linkHours", "Acknowledge links last (hours)", 1, 168)}
        {num(
          "retentionDays",
          "Keep resolved incidents and reviews (days)",
          90,
          3650,
        )}
        {!tenant && (
          <>
            <Field
              label="Private hosts people may page through"
              keepHint
              hint="One per line, such as ntfy.internal; others on private addresses are refused"
            >
              <textarea
                rows={3}
                value={s.privateHosts.join("\n")}
                onChange={(e) =>
                  setS({
                    ...s,
                    privateHosts: e.target.value
                      .split("\n")
                      .map((x) => x.trim())
                      .filter(Boolean),
                  })
                }
              />
            </Field>
            <label className="inc-check">
              <input
                type="checkbox"
                checked={s.timelineAuditDetails}
                onChange={(e) =>
                  setS({ ...s, timelineAuditDetails: e.target.checked })
                }
              />{" "}
              Show audit details on timelines to everyone who can read the
              incident
            </label>
          </>
        )}
        <Field
          label="Wait for a push page to reach its device (seconds)"
          keepHint
          hint="15 to 900. With no confirmation by then, the person's next method is used. 0 never waits."
        >
          <input
            type="number"
            min={0}
            max={900}
            value={s.pushConfirmSeconds}
            onChange={(e) =>
              setS({ ...s, pushConfirmSeconds: Number(e.target.value) })
            }
          />
        </Field>
        <label className="inc-check">
          <input
            type="checkbox"
            checked={s.holdLowUrgency}
            onChange={(e) => setS({ ...s, holdLowUrgency: e.target.checked })}
          />{" "}
          Hold low-urgency pages until a person's quiet hours end
        </label>
        <fieldset className="inc-people">
          <legend>Office Hours in Reports</legend>
          <Field label="From">
            <input
              type="time"
              required
              value={s.officeStart}
              onChange={(e) => setS({ ...s, officeStart: e.target.value })}
            />
          </Field>
          <Field label="Until">
            <input
              type="time"
              required
              value={s.officeEnd}
              onChange={(e) => setS({ ...s, officeEnd: e.target.value })}
            />
          </Field>
          <Field label="Time zone" hint="An IANA zone such as Europe/London">
            <input
              required
              value={s.officeTimezone}
              onChange={(e) => setS({ ...s, officeTimezone: e.target.value })}
            />
          </Field>
          <label className="inc-check">
            <input
              type="checkbox"
              checked={s.officeWeekends}
              onChange={(e) => setS({ ...s, officeWeekends: e.target.checked })}
            />{" "}
            Weekends count as office hours
          </label>
        </fieldset>
        <div className="form-actions">
          <button type="submit" className="primary">
            Save
          </button>
          {saved && <span role="status">Saved</span>}
        </div>
      </form>
    </div>
  );
}
