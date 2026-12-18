import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Badge, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { type IssueType, type Project, type Version } from "./model";

/** The project's notification rules, and the caller's own mute. */
type ProjectNotifications = {
  rules: Record<string, string[]>;
  defaults: Record<string, string[]>;
  muted: boolean;
  canEdit: boolean;
};

const notifyEvents: [string, string][] = [
  ["created", "Created"],
  ["commented", "Commented"],
  ["transitioned", "Status Changed"],
  ["resolved", "Resolved"],
  ["updated", "Updated"],
];
const notifyRoles: [string, string][] = [
  ["assignee", "Assignee"],
  ["reporter", "Reporter"],
  ["watchers", "Watchers"],
  ["lead", "Project Lead"],
];

const base = (p: Project) => `/work/projects/${encodeURIComponent(p.key)}`;

/** ProjectNotificationsPanel sets who hears of what in a project. */
export function ProjectNotificationsPanel({ project }: { project: Project }) {
  const [data, setData] = useState<ProjectNotifications | null>(null);
  const [error, setError] = useState("");
  const [said, setSaid] = useState("");
  useEffect(() => {
    api<ProjectNotifications>(base(project) + "/notifications")
      .then(setData)
      .catch((e) => setError(message(e)));
  }, [project.key]);
  if (!data)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading notifications" />
    );
  const toggle = (ev: string, role: string) => {
    const cur = data.rules[ev] ?? [];
    const next = cur.includes(role)
      ? cur.filter((r) => r !== role)
      : [...cur, role];
    setData({ ...data, rules: { ...data.rules, [ev]: next } });
  };
  async function save(rules: Record<string, string[]>) {
    setError("");
    setSaid("");
    try {
      setData(
        await api<ProjectNotifications>(
          base(project) + "/notifications",
          "PUT",
          { rules },
        ),
      );
      setSaid("Saved the notification rules.");
    } catch (e) {
      setError(message(e));
    }
  }
  async function mute(muted: boolean) {
    setError("");
    try {
      setData(
        await api<ProjectNotifications>(base(project) + "/mute", "PUT", {
          muted,
        }),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="Notifications">
      <p className="help-text">
        Who hears of each change in this project. Assignment and mentions always
        reach the person named, and nobody hears of their own change. Each
        person's channels, quiet hours and digests are their own, under
        Notifications.
      </p>
      <TableWrap label="Notification rules">
        <table className="work-table">
          <thead>
            <tr>
              <th scope="col">Event</th>
              {notifyRoles.map(([id, label]) => (
                <th key={id} scope="col">
                  {label}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {notifyEvents.map(([ev, label]) => (
              <tr key={ev}>
                <th scope="row">{label}</th>
                {notifyRoles.map(([role, roleLabel]) => (
                  <td key={role}>
                    <input
                      type="checkbox"
                      aria-label={`${label}: ${roleLabel}`}
                      checked={(data.rules[ev] ?? []).includes(role)}
                      disabled={!data.canEdit}
                      onChange={() => toggle(ev, role)}
                    />
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
      <div className="work-actions">
        {data.canEdit && (
          <>
            <Button className="primary" onClick={() => save(data.rules)}>
              Save Rules
            </Button>
            <Button onClick={() => save(data.defaults)}>Use Defaults</Button>
          </>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={data.muted}
            onChange={(e) => mute(e.target.checked)}
          />
          Mute This Project for Me
        </label>
      </div>
      {said && (
        <p className="work-note" role="status">
          {said}
        </p>
      )}
      <ErrorBox error={error} />
    </Panel>
  );
}

type AlertIntake = {
  enabled: boolean;
  sources: string[];
  minLevel: string;
  types: string[];
  typeId: string;
  actorId: string;
  onCallSchedule: string;
  resolveTransition: string;
  labels: string[];
};

const words = (s: string) =>
  s
    .split(/[\s,]+/)
    .map((x) => x.trim())
    .filter(Boolean);

/** AlertIntakePanel opens issues for alerts and recovery runs. */
export function AlertIntakePanel({
  project,
  types,
}: {
  project: Project;
  types: IssueType[];
}) {
  const [data, setData] = useState<AlertIntake | null>(null);
  const [error, setError] = useState("");
  const [said, setSaid] = useState("");
  useEffect(() => {
    api<AlertIntake>(base(project) + "/alert-intake")
      .then(setData)
      .catch((e) => setError(message(e)));
  }, [project.key]);
  if (!data)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading alert intake" />
    );
  const set = (c: Partial<AlertIntake>) => setData({ ...data, ...c });
  const source = (s: string, on: boolean) =>
    set({
      sources: on
        ? [...data.sources.filter((x) => x !== s), s]
        : data.sources.filter((x) => x !== s),
    });
  async function save() {
    setError("");
    setSaid("");
    try {
      setData(
        await api<AlertIntake>(base(project) + "/alert-intake", "PUT", data),
      );
      setSaid("Saved the alert intake.");
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="Alert Intake">
      <p className="help-text">
        Open an issue for each alert (security detections are alerts too) or
        recovery run that needs someone. Repeats and escalations comment on the
        same issue; a resolved alert comments and can move it along. Everything
        is done as the person you choose, with their rights.
      </p>
      <label className="check">
        <input
          type="checkbox"
          checked={data.enabled}
          onChange={(e) => set({ enabled: e.target.checked })}
        />
        Open Issues From Alerts
      </label>
      <div className="work-filters">
        <label className="check">
          <input
            type="checkbox"
            checked={data.sources.includes("alert")}
            onChange={(e) => source("alert", e.target.checked)}
          />
          Alerts
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={data.sources.includes("recovery")}
            onChange={(e) => source("recovery", e.target.checked)}
          />
          Recovery Runs
        </label>
        <Field label="Lowest Alert Level">
          <select
            value={data.minLevel}
            onChange={(e) => set({ minLevel: e.target.value })}
          >
            <option value="info">Info</option>
            <option value="warning">Warning</option>
            <option value="critical">Critical</option>
          </select>
        </Field>
        <Field label="Alert Types" hint="Empty takes every type.">
          <input
            value={data.types.join(", ")}
            onChange={(e) => set({ types: words(e.target.value) })}
          />
        </Field>
        <Field label="Issue Type">
          <select
            value={data.typeId}
            onChange={(e) => set({ typeId: e.target.value })}
          >
            <option value="">Choose a type</option>
            {types
              .filter((t) => project.issueTypeIds.includes(t.id))
              .map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name}
                </option>
              ))}
          </select>
        </Field>
        <Field label="Act As" hint="The person's ID; they must create issues.">
          <input
            value={data.actorId}
            onChange={(e) => set({ actorId: e.target.value.trim() })}
          />
        </Field>
        <Field label="Assign From On-Call Schedule" hint="A schedule's ID.">
          <input
            value={data.onCallSchedule}
            onChange={(e) => set({ onCallSchedule: e.target.value.trim() })}
          />
        </Field>
        <Field label="When Resolved, Use Transition">
          <input
            value={data.resolveTransition}
            maxLength={80}
            onChange={(e) => set({ resolveTransition: e.target.value })}
          />
        </Field>
        <Field label="Labels">
          <input
            value={data.labels.join(" ")}
            onChange={(e) => set({ labels: words(e.target.value) })}
          />
        </Field>
      </div>
      <Button className="primary" onClick={save}>
        Save Alert Intake
      </Button>
      {said && (
        <p className="work-note" role="status">
          {said}
        </p>
      )}
      <ErrorBox error={error} />
    </Panel>
  );
}

type Hook = {
  id: string;
  name: string;
  kind: string;
  url: string;
  events: string[];
  actorId: string;
  enabled: boolean;
  endpoint: string;
  secret?: string;
  lastDeliveryAt: string | null;
  lastStatus: string;
};

const hookKinds: Record<string, string> = {
  gitlab: "GitLab Events",
  generic: "Incoming (Signed)",
  outbound: "Outgoing (Signed)",
};

/** HooksPanel manages a project's webhooks. */
export function HooksPanel({ project }: { project: Project }) {
  const [list, setList] = useState<Hook[] | null>(null);
  const [error, setError] = useState("");
  const [secret, setSecret] = useState<{ name: string; secret: string }>();
  const [removing, setRemoving] = useState("");
  const [form, setForm] = useState({
    name: "",
    kind: "gitlab",
    url: "",
    events: ["transitioned", "resolved"],
    actorId: "",
  });
  const load = () =>
    api<Hook[]>(base(project) + "/hooks")
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [project.key]);
  async function add() {
    setError("");
    try {
      const h = await api<Hook>(base(project) + "/hooks", "POST", {
        ...form,
        enabled: true,
      });
      if (h.secret) setSecret({ name: h.name, secret: h.secret });
      setForm({ ...form, name: "", url: "" });
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function change(h: Hook, c: Partial<Hook> & { rotate?: boolean }) {
    setError("");
    try {
      const out = await api<Hook>(base(project) + "/hooks/" + h.id, "PUT", {
        ...h,
        ...c,
      });
      if (out.secret) setSecret({ name: out.name, secret: out.secret });
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function remove(h: Hook) {
    setRemoving("");
    try {
      await api(base(project) + "/hooks/" + h.id, "DELETE");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="Webhooks" meta={list ? String(list.length) : undefined}>
      <p className="help-text">
        GitLab events link pipelines, deployments, merge requests and commits to
        the issues they name. Incoming webhooks create issues or comments,
        signed with the secret. Outgoing webhooks post this project's issue
        events, signed the same way, to an https address.
      </p>
      {list && list.length > 0 && (
        <TableWrap label="Webhooks">
          <table className="work-table">
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Kind</th>
                <th scope="col">Address</th>
                <th scope="col">Last Delivery</th>
                <th scope="col">Actions</th>
              </tr>
            </thead>
            <tbody>
              {list.map((h) => (
                <tr key={h.id}>
                  <td>
                    {h.name} {!h.enabled && <Badge>Off</Badge>}
                  </td>
                  <td>{hookKinds[h.kind] ?? h.kind}</td>
                  <td className="work-mono">{h.url || h.endpoint}</td>
                  <td>
                    {h.lastDeliveryAt
                      ? `${formatDateTime(h.lastDeliveryAt)}: ${h.lastStatus}`
                      : "None yet"}
                  </td>
                  <td>
                    <div className="work-actions">
                      <button
                        type="button"
                        onClick={() => change(h, { enabled: !h.enabled })}
                      >
                        {h.enabled ? "Turn Off" : "Turn On"}
                      </button>
                      <button
                        type="button"
                        onClick={() => change(h, { rotate: true })}
                      >
                        New Secret
                      </button>
                      {removing === h.id ? (
                        <Button className="danger" onClick={() => remove(h)}>
                          Confirm Remove
                        </Button>
                      ) : (
                        <button type="button" onClick={() => setRemoving(h.id)}>
                          Remove
                        </button>
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      <div className="work-filters">
        <Field label="Name">
          <input
            value={form.name}
            maxLength={80}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        </Field>
        <Field label="Kind">
          <select
            value={form.kind}
            onChange={(e) => setForm({ ...form, kind: e.target.value })}
          >
            {Object.entries(hookKinds).map(([id, label]) => (
              <option key={id} value={id}>
                {label}
              </option>
            ))}
          </select>
        </Field>
        {form.kind === "outbound" ? (
          <>
            <Field label="Address">
              <input
                type="url"
                value={form.url}
                placeholder="https://hooks.example.com/work"
                onChange={(e) => setForm({ ...form, url: e.target.value })}
              />
            </Field>
            <fieldset className="work-checks">
              <legend>Events</legend>
              {notifyEvents.map(([ev, label]) => (
                <label key={ev} className="check">
                  <input
                    type="checkbox"
                    checked={form.events.includes(ev)}
                    onChange={(e) =>
                      setForm({
                        ...form,
                        events: e.target.checked
                          ? [...form.events, ev]
                          : form.events.filter((x) => x !== ev),
                      })
                    }
                  />
                  {label}
                </label>
              ))}
            </fieldset>
          </>
        ) : (
          <Field
            label="Act As"
            hint="The person's ID; the webhook acts as them."
          >
            <input
              value={form.actorId}
              onChange={(e) =>
                setForm({ ...form, actorId: e.target.value.trim() })
              }
            />
          </Field>
        )}
        <div>
          <Button disabled={!form.name.trim()} onClick={add}>
            Add Webhook
          </Button>
        </div>
      </div>
      <ErrorBox error={error} />
      {secret && (
        <Modal
          title={`Secret for ${secret.name}`}
          onClose={() => setSecret(undefined)}
        >
          <p>
            Copy it now: it is not shown again. GitLab takes it as the secret
            token; other systems sign each body with it (HMAC-SHA256, in
            X-WMI-Signature).
          </p>
          <input
            readOnly
            className="work-mono"
            value={secret.secret}
            aria-label="Webhook secret"
            onFocus={(e) => e.target.select()}
          />
        </Modal>
      )}
    </Panel>
  );
}

type EmailIn = {
  enabled: boolean;
  senders: string[];
  requireDkim: boolean;
  typeId: string;
};

/** EmailInPanel takes mail into a project. */
export function EmailInPanel({
  project,
  types,
}: {
  project: Project;
  types: IssueType[];
}) {
  const [data, setData] = useState<EmailIn | null>(null);
  const [error, setError] = useState("");
  const [said, setSaid] = useState("");
  useEffect(() => {
    api<EmailIn>(base(project) + "/email-in")
      .then(setData)
      .catch((e) => setError(message(e)));
  }, [project.key]);
  if (!data)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading email in" />
    );
  async function save() {
    if (!data) return;
    setError("");
    setSaid("");
    try {
      setData(await api<EmailIn>(base(project) + "/email-in", "PUT", data));
      setSaid("Saved email in.");
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="Email In">
      <p className="help-text">
        An Email trigger starts a Flow whose Work Issue node (operation email)
        hands each message here. Mail from the senders listed creates an issue,
        or comments on the issue its subject names or whose thread it answers.
        Automatic mail and mail marked as spam are refused.
      </p>
      <label className="check">
        <input
          type="checkbox"
          checked={data.enabled}
          onChange={(e) => setData({ ...data, enabled: e.target.checked })}
        />
        Take Email
      </label>
      <div className="work-filters">
        <Field
          label="Allowed Senders"
          hint="Addresses or domains, such as @example.com."
        >
          <textarea
            rows={3}
            value={data.senders.join("\n")}
            onChange={(e) =>
              setData({ ...data, senders: words(e.target.value) })
            }
          />
        </Field>
        <Field label="Issue Type">
          <select
            value={data.typeId}
            onChange={(e) => setData({ ...data, typeId: e.target.value })}
          >
            <option value="">Choose a type</option>
            {types
              .filter((t) => project.issueTypeIds.includes(t.id))
              .map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name}
                </option>
              ))}
          </select>
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={data.requireDkim}
            onChange={(e) =>
              setData({ ...data, requireDkim: e.target.checked })
            }
          />
          Require DKIM to Pass
        </label>
      </div>
      <Button className="primary" onClick={save}>
        Save Email In
      </Button>
      {said && (
        <p className="work-note" role="status">
          {said}
        </p>
      )}
      <ErrorBox error={error} />
    </Panel>
  );
}

/** ReleaseNotesButton shows a version's release notes to copy. */
export function ReleaseNotesButton({ version }: { version: Version }) {
  const [notes, setNotes] = useState<{
    markdown: string;
    issues: number;
  } | null>(null);
  const [error, setError] = useState("");
  async function open() {
    setError("");
    try {
      setNotes(await api("/work/versions/" + version.id + "/notes"));
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <button type="button" onClick={open}>
        Release Notes
      </button>
      <ErrorBox error={error} />
      {notes && (
        <Modal
          title={`Release Notes: ${version.name}`}
          wide
          onClose={() => setNotes(null)}
        >
          <p className="work-note">
            {notes.issues} resolved issues you may see, as Markdown.
          </p>
          <textarea
            readOnly
            rows={16}
            className="work-mono"
            value={notes.markdown}
            aria-label="Release notes"
          />
        </Modal>
      )}
    </>
  );
}
