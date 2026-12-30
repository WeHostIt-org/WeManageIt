import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Badge, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { edited, ProjectScope } from "./ProjectScope";
import { NoticeWording } from "./Customers";
import {
  workApi,
  type BranchRepository,
  type IssueType,
  type Principal,
  type Project,
  type Status,
  type Version,
} from "./model";

/** useInstanceAdmin says whether the person is an instance administrator,
 * who alone lets automations act as someone else. */
export function useInstanceAdmin() {
  const [admin, setAdmin] = useState(false);
  useEffect(() => {
    workApi
      .settings()
      .then((s) => setAdmin(!!s.canAdminister))
      .catch(() => {});
  }, []);
  return admin;
}

/** ActAs picks who an automation acts as: the person themselves, or, for
 * instance administrators, anyone who may work in the project. */
function ActAs({
  project,
  admin,
  value,
  onChange,
}: {
  project: Project;
  admin: boolean;
  value: string;
  onChange: (id: string) => void;
}) {
  const [people, setPeople] = useState<Principal[]>([]);
  useEffect(() => {
    if (!admin) return;
    workApi
      .principals("", project.key)
      .then((p) => setPeople(p.people))
      .catch(() => {});
  }, [admin, project.key]);
  if (!admin)
    return (
      <Field label="Act As">
        <p className="work-note">
          You. Only instance administrators choose someone else.
        </p>
      </Field>
    );
  return (
    <Field label="Act As">
      <select value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="">Me</option>
        {people.map((p) => (
          <option key={p.id} value={p.id}>
            {p.name}
          </option>
        ))}
      </select>
    </Field>
  );
}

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

/** ProjectNotificationsPanel sets who hears of what in a project, and in
 * which words. */
export function ProjectNotificationsPanel({ project }: { project: Project }) {
  return (
    <>
      <NotifyRulesPanel project={project} />
      <NoticeWording project={project} />
    </>
  );
}

function NotifyRulesPanel({ project }: { project: Project }) {
  const [data, setData] = useState<ProjectNotifications | null>(null);
  const [saved, setSaved] = useState<ProjectNotifications | null>(null);
  // take shows what Core has.
  const take = (d: ProjectNotifications) => {
    setData(d);
    setSaved(d);
  };
  const [error, setError] = useState("");
  const [said, setSaid] = useState("");
  useEffect(() => {
    api<ProjectNotifications>(base(project) + "/notifications")
      .then(take)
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
      take(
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
      const now = await api<ProjectNotifications>(
        base(project) + "/mute",
        "PUT",
        { muted },
      );
      // Rules changed here and not saved yet stay as they are.
      setData((d) => d && { ...d, muted: now.muted });
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="Notifications">
      <ProjectScope
        project={project}
        changed={edited(data.rules, saved?.rules)}
      />
      <p className="help-text">
        Who hears of each change in this project. Assignment and mentions always
        reach the person named, and nobody hears of their own change. Each
        person's channels, quiet hours and digests are their own, under
        Notifications.
      </p>
      {notifyEvents.map(([ev, label]) => (
        <fieldset key={ev} className="work-checks">
          <legend>{label}</legend>
          {notifyRoles.map(([role, roleLabel]) => (
            <label key={role} className="check">
              <input
                type="checkbox"
                aria-label={`${label}: ${roleLabel}`}
                checked={(data.rules[ev] ?? []).includes(role)}
                disabled={!data.canEdit}
                onChange={() => toggle(ev, role)}
              />
              {roleLabel}
            </label>
          ))}
        </fieldset>
      ))}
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
  const [saved, setSaved] = useState<AlertIntake | null>(null);
  // take shows what Core has.
  const take = (d: AlertIntake) => {
    setData(d);
    setSaved(d);
  };
  const [error, setError] = useState("");
  const [said, setSaid] = useState("");
  const admin = useInstanceAdmin();
  useEffect(() => {
    api<AlertIntake>(base(project) + "/alert-intake")
      .then(take)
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
      take(
        await api<AlertIntake>(base(project) + "/alert-intake", "PUT", data),
      );
      setSaid("Saved the alert intake.");
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="Alert Intake">
      <ProjectScope project={project} changed={edited(data, saved)} />
      <p className="help-text">
        Open an issue for each alert (security detections are alerts too) or
        recovery run that needs someone. Repeats and escalations comment on the
        same issue; a resolved alert comments and can move it along. Everything
        is done as the person you choose, with their rights, and only alerts and
        runs that person may read are taken.
      </p>
      <p className="work-note">
        Everyone who may browse this project sees what the acting person sees in
        these issues. Only instance administrators set up alert intake.
      </p>
      <label className="check">
        <input
          type="checkbox"
          checked={data.enabled}
          onChange={(e) => set({ enabled: e.target.checked })}
        />
        Open Issues From Alerts
      </label>
      <div className="work-form">
        <label className="check work-wide">
          <input
            type="checkbox"
            checked={data.sources.includes("alert")}
            onChange={(e) => source("alert", e.target.checked)}
          />
          Alerts
        </label>
        <label className="check work-wide">
          <input
            type="checkbox"
            checked={data.sources.includes("recovery")}
            onChange={(e) => source("recovery", e.target.checked)}
          />
          Recovery Runs
        </label>
        <label className="check work-wide">
          <input
            type="checkbox"
            checked={data.sources.includes("case")}
            onChange={(e) => source("case", e.target.checked)}
          />
          Security Cases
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
        <ActAs
          project={project}
          admin={admin}
          value={data.actorId}
          onChange={(actorId) => set({ actorId })}
        />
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
  /** The Git connection of Delivery Metrics it takes its events from. */
  sourceId: string;
  sourceName: string;
  secret?: string;
  lastDeliveryAt: string | null;
  lastStatus: string;
};

type GitSource = { id: string; name: string; kind: string; enabled: boolean };

const hookKinds: Record<string, string> = {
  gitlab: "GitLab Events",
  github: "GitHub Events",
  generic: "Incoming (Signed)",
  outbound: "Outgoing (Signed)",
};

/** HooksPanel manages a project's webhooks. */
export function HooksPanel({ project }: { project: Project }) {
  const [list, setList] = useState<Hook[] | null>(null);
  const [error, setError] = useState("");
  const [secret, setSecret] = useState<{ name: string; secret: string }>();
  const [removing, setRemoving] = useState("");
  const admin = useInstanceAdmin();
  const [form, setForm] = useState({
    name: "",
    kind: "gitlab",
    url: "",
    events: ["transitioned", "resolved"],
    actorId: "",
    sourceId: "",
  });
  const [sources, setSources] = useState<GitSource[]>([]);
  // Only instance administrators are given any.
  useEffect(() => {
    api<GitSource[]>(base(project) + "/git-sources")
      .then(setSources)
      .catch(() => {});
  }, [project.key]);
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
      setForm({
        ...form,
        name: "",
        url: "",
        kind: form.sourceId ? "gitlab" : form.kind,
        sourceId: "",
      });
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
      <ProjectScope project={project} />
      <p className="help-text">
        GitLab and GitHub events link pipelines, deployments, merge requests and
        commits to the issues they name; Gitea and Forgejo send GitHub events.
        Incoming webhooks create issues or comments, signed with the secret.
        Outgoing webhooks post this project's issue events, signed the same way,
        to an https address.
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
                  <td className={h.sourceId ? undefined : "work-mono"}>
                    {h.sourceId
                      ? h.sourceName
                        ? `Delivery Metrics: ${h.sourceName}`
                        : "Its Git connection was removed"
                      : h.url || h.endpoint}
                  </td>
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
                      {!h.sourceId && (
                        <button
                          type="button"
                          onClick={() => change(h, { rotate: true })}
                        >
                          New Secret
                        </button>
                      )}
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
      <div className="work-form">
        <Field label="Name">
          <input
            value={form.name}
            maxLength={80}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        </Field>
        <Field label="Kind">
          <select
            value={form.sourceId ? "source:" + form.sourceId : form.kind}
            onChange={(e) => {
              const v = e.target.value;
              const s = sources.find((x) => "source:" + x.id === v);
              setForm({
                ...form,
                kind: s ? s.kind : v,
                sourceId: s ? s.id : "",
                name: s && !form.name.trim() ? s.name : form.name,
              });
            }}
          >
            {Object.entries(hookKinds).map(([id, label]) => (
              <option key={id} value={id}>
                {label}
              </option>
            ))}
            {sources.length > 0 && (
              <optgroup label="From Delivery Metrics">
                {sources
                  .filter((s) => !list?.some((h) => h.sourceId === s.id))
                  .map((s) => (
                    <option key={s.id} value={"source:" + s.id}>
                      {s.name}
                    </option>
                  ))}
              </optgroup>
            )}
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
            <fieldset className="work-checks work-wide">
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
          <ActAs
            project={project}
            admin={admin}
            value={form.actorId}
            onChange={(actorId) => setForm({ ...form, actorId })}
          />
        )}
        <div className="work-wide">
          <Button disabled={!form.name.trim()} onClick={add}>
            Add Webhook
          </Button>
        </div>
      </div>
      <ErrorBox error={error} />
      {secret && (
        <Modal
          closeOnBackdrop={false}
          title={`Secret for ${secret.name}`}
          onClose={() => setSecret(undefined)}
        >
          <p>
            Copy it now: it is not shown again. GitLab takes it as the secret
            token and GitHub as the webhook's secret; other systems sign
            "timestamp.body" with it (HMAC-SHA256, in X-WMI-Signature, with
            X-WMI-Timestamp and a unique X-WMI-Delivery). Deliveries older than
            5 minutes are refused.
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

type DevRule = { event: string; statusId: string; environment: string };

const devEvents: [string, string][] = [
  ["branch_created", "Branch Created"],
  ["merge_request_opened", "Merge Request Opened"],
  ["merge_request_merged", "Merge Request Merged"],
  ["deployment_succeeded", "Deployment Succeeded"],
];

/** BranchPanel chooses the Git repositories Create Branch makes branches in.
 * Instance administrators choose; others see the choice. */
export function BranchPanel({ project }: { project: Project }) {
  type Choice = {
    repositories: BranchRepository[];
    available: BranchRepository[];
  };
  const [data, setData] = useState<Choice | null>(null);
  const [chosen, setChosen] = useState<string[]>([]);
  const [error, setError] = useState("");
  const admin = useInstanceAdmin();
  const path = base(project) + "/branch-repositories";
  function took(d: Choice) {
    setData(d);
    setChosen(d.repositories.map((r) => r.id));
  }
  useEffect(() => {
    api<Choice>(path)
      .then(took)
      .catch((e) => setError(message(e)));
  }, [project.key]);
  async function save() {
    setError("");
    try {
      took(await api<Choice>(path, "PUT", { repositories: chosen }));
    } catch (e) {
      setError(message(e));
    }
  }
  const was = data?.repositories.map((r) => r.id) ?? [];
  const changed =
    was.length !== chosen.length || was.some((id) => !chosen.includes(id));
  return (
    <Panel title="Create Branch">
      <ProjectScope project={project} />
      <p className="help-text">
        Create Branch on an issue makes the branch at the Git server, in one of
        these repositories and with the repository's own account, for everyone
        who may edit the issue. Without any, it shows the command to run.
      </p>
      {data &&
        (admin ? (
          data.available.length === 0 ? (
            <p className="muted">
              No Git repository with an account yet. Add one under Git
              Repositories.
            </p>
          ) : (
            <fieldset className="work-checks">
              <legend>Repositories</legend>
              {data.available.map((r) => (
                <label key={r.id}>
                  <input
                    type="checkbox"
                    checked={chosen.includes(r.id)}
                    onChange={(e) =>
                      setChosen(
                        e.target.checked
                          ? [...chosen, r.id]
                          : chosen.filter((id) => id !== r.id),
                      )
                    }
                  />
                  <span>
                    {r.name} <span className="work-muted">from {r.branch}</span>
                  </span>
                </label>
              ))}
            </fieldset>
          )
        ) : (
          <p className="muted">
            {data.repositories.length
              ? data.repositories.map((r) => r.name).join(", ")
              : "None chosen. An instance administrator chooses them."}
          </p>
        ))}
      {admin && data && data.available.length > 0 && (
        <Button className="primary" disabled={!changed} onClick={save}>
          Save Repositories
        </Button>
      )}
      <ErrorBox error={error} />
    </Panel>
  );
}

/** DevRulesPanel moves issues when their code moves. */
export function DevRulesPanel({ project }: { project: Project }) {
  const [rules, setRules] = useState<DevRule[] | null>(null);
  const [saved, setSaved] = useState<DevRule[] | null>(null);
  // take shows what Core has.
  const take = (d: DevRule[]) => {
    setRules(d);
    setSaved(d);
  };
  // An event without a status has no rule.
  const moving = (l: DevRule[] | null) => l?.filter((r) => r.statusId);
  const [statuses, setStatuses] = useState<Status[]>([]);
  const [error, setError] = useState("");
  const [said, setSaid] = useState("");
  useEffect(() => {
    api<DevRule[]>(base(project) + "/dev-rules")
      .then(take)
      .catch((e) => setError(message(e)));
    workApi
      .statuses(project.id)
      .then(setStatuses)
      .catch(() => {});
  }, [project.key]);
  const set = (event: string, c: Partial<DevRule>) => {
    const was = rules?.find((r) => r.event === event) ?? {
      event,
      statusId: "",
      environment: "",
    };
    setSaid("");
    setRules([
      ...(rules ?? []).filter((r) => r.event !== event),
      { ...was, ...c },
    ]);
  };
  async function save() {
    setError("");
    try {
      take(
        await api<DevRule[]>(
          base(project) + "/dev-rules",
          "PUT",
          moving(rules) ?? [],
        ),
      );
      setSaid("Saved the development rules.");
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="Development Rules">
      <ProjectScope
        project={project}
        changed={edited(moving(rules), moving(saved))}
      />
      <p className="help-text">
        Move an issue when a GitLab or GitHub webhook names it. The issue moves
        as the webhook's person, through a transition they may use; finished
        issues stay finished.
      </p>
      {!rules ? (
        !error && <LoadingPlaceholder label="Loading the rules" />
      ) : (
        <>
          <div className="work-form">
            {devEvents.map(([event, label]) => (
              <Field key={event} label={label}>
                <select
                  value={rules.find((r) => r.event === event)?.statusId ?? ""}
                  onChange={(e) => set(event, { statusId: e.target.value })}
                >
                  <option value="">Do Not Move</option>
                  {statuses
                    .filter((s) => !s.archived)
                    .map((s) => (
                      <option key={s.id} value={s.id}>
                        Move to {s.name}
                      </option>
                    ))}
                </select>
              </Field>
            ))}
            {rules.some(
              (r) => r.event === "deployment_succeeded" && r.statusId,
            ) && (
              <Field label="Environment" hint="Empty takes every one.">
                <input
                  value={
                    rules.find((r) => r.event === "deployment_succeeded")
                      ?.environment ?? ""
                  }
                  maxLength={100}
                  placeholder="production"
                  onChange={(e) =>
                    set("deployment_succeeded", { environment: e.target.value })
                  }
                />
              </Field>
            )}
          </div>
          <Button className="primary" onClick={save}>
            Save Rules
          </Button>
        </>
      )}
      {said && (
        <p className="work-note" role="status">
          {said}
        </p>
      )}
      <ErrorBox error={error} />
    </Panel>
  );
}

type EmailIn = {
  enabled: boolean;
  senders: string[];
  authservIds: string[];
  allowUnauthenticated: boolean;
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
  const [saved, setSaved] = useState<EmailIn | null>(null);
  // take shows what Core has.
  const take = (d: EmailIn) => {
    setData(d);
    setSaved(d);
  };
  const [error, setError] = useState("");
  const [said, setSaid] = useState("");
  useEffect(() => {
    api<EmailIn>(base(project) + "/email-in")
      .then(take)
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
      take(await api<EmailIn>(base(project) + "/email-in", "PUT", data));
      setSaid("Saved email in.");
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="Email In">
      <ProjectScope project={project} changed={edited(data, saved)} />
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
      <div className="work-form">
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
        <Field
          label="Trusted Mail Servers"
          hint="The authserv-id your receiving server writes in Authentication-Results, such as mx.example.com."
        >
          <input
            value={data.authservIds.join(", ")}
            onChange={(e) =>
              setData({ ...data, authservIds: words(e.target.value) })
            }
          />
        </Field>
        <label className="check work-wide">
          <input
            type="checkbox"
            checked={data.allowUnauthenticated}
            onChange={(e) =>
              setData({ ...data, allowUnauthenticated: e.target.checked })
            }
          />
          Take Mail Without DKIM or DMARC (Instance Administrators)
        </label>
      </div>
      {data.allowUnauthenticated && (
        <p className="work-note" role="alert">
          Anyone can write any sender address. Without DKIM or DMARC, mail from
          forged senders is taken too.
        </p>
      )}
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

const chatEvents: Record<string, string> = {
  created: "Created",
  transitioned: "Status Changed",
  resolved: "Resolved",
  commented: "Commented",
  updated: "Updated",
  sla_breached: "Past Due",
  major: "Major Incidents",
};

type ChatSettings = { alerterId: string; events: string[]; alerter?: string };

/** ChatPanel posts the project's issue events to a chat Alerter (instance
 * administrators). Posts carry the key, summary, status and who acted,
 * never descriptions or comments. */
export function ChatPanel({ project }: { project: Project }) {
  const admin = useInstanceAdmin();
  const [chat, setChat] = useState<ChatSettings | null>(null);
  const [saved, setSaved] = useState<ChatSettings | null>(null);
  // take shows what Core has.
  const take = (d: ChatSettings) => {
    setChat(d);
    setSaved(d);
  };
  const [alerters, setAlerters] = useState<
    { id: string; name: string; kind: string; enabled: boolean }[]
  >([]);
  const [error, setError] = useState("");
  const [said, setSaid] = useState("");
  const path = "/work/projects/" + encodeURIComponent(project.key) + "/chat";
  useEffect(() => {
    if (!admin) return;
    api<ChatSettings>(path)
      .then(take)
      .catch((e) => setError(message(e)));
    // Only enabled chat Alerters can carry a project's posts.
    Promise.all([
      api<{ id: string; name: string; kind: string; enabled: boolean }[]>(
        "/alerters",
      ),
      api<{ name: string; group: string }[]>("/alerters/kinds"),
    ])
      .then(([l, kinds]) => {
        const chat = new Set(
          (Array.isArray(kinds) ? kinds : [])
            .filter((k) => k.group === "chat")
            .map((k) => k.name),
        );
        setAlerters(
          Array.isArray(l)
            ? l.filter((a) => a.enabled && chat.has(a.kind))
            : [],
        );
      })
      .catch(() => setAlerters([]));
  }, [admin, project.key]);
  async function save() {
    if (!chat) return;
    setError("");
    setSaid("");
    try {
      take(
        await api<ChatSettings>(path, "PUT", {
          alerterId: chat.alerterId,
          events: chat.events,
        }),
      );
      setSaid("Saved the chat connector.");
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="Chat">
      <ProjectScope project={project} changed={edited(chat, saved)} />
      <p className="help-text">
        Posts this project&apos;s issue events to a chat channel through a chat
        Alerter (set up under Alerts). A post names the issue, its summary and
        status and who acted, with a link; never descriptions or comments.
      </p>
      {!admin ? (
        <p className="work-note">
          Only instance administrators set up the chat connector.
        </p>
      ) : !chat ? (
        error ? (
          <ErrorBox error={error} />
        ) : (
          <LoadingPlaceholder label="Loading the chat connector" />
        )
      ) : (
        <>
          <Field label="Alerter">
            <select
              value={chat.alerterId}
              onChange={(e) => setChat({ ...chat, alerterId: e.target.value })}
            >
              <option value="">None</option>
              {alerters.map((a) => (
                <option key={a.id} value={a.id}>
                  {a.name}
                </option>
              ))}
            </select>
          </Field>
          <fieldset className="work-checks">
            <legend>Events</legend>
            {Object.entries(chatEvents).map(([k, l]) => (
              <label key={k} className="check">
                <input
                  type="checkbox"
                  checked={chat.events.includes(k)}
                  onChange={(e) =>
                    setChat({
                      ...chat,
                      events: e.target.checked
                        ? [...chat.events, k]
                        : chat.events.filter((x) => x !== k),
                    })
                  }
                />
                {l}
              </label>
            ))}
          </fieldset>
          <div>
            <Button className="primary" onClick={save}>
              Save Chat Connector
            </Button>
          </div>
          {said && <p role="status">{said}</p>}
          <ErrorBox error={error} />
        </>
      )}
    </Panel>
  );
}
