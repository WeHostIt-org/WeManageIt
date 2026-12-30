// The service desk's staff side (WK6): the Service Desk section
// of Project Settings (settings, who may use it, request types, SLAs, queues
// and reports), a project's Queues tab, the request panel on an issue, canned responses, and
// the SLA calendars, organisations and customers of Work Settings.
import { workHash } from "../../lib/workroute";
import { CustomerPanels } from "../marketplace/Contributions";
import { useEffect, useMemo, useState } from "react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Badge, Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { Panel, Tabs } from "../../components/workspace";
import { SettingScope } from "../../components/SettingsSection";
import {
  can,
  deskApi,
  issueHash,
  minutesText,
  priorityLabels,
  slaStateLabels,
  workApi,
  type Canned,
  type Customer,
  type CustomerContext,
  type Desk,
  portalAccents,
  type DeskAccess,
  type Field as WorkField,
  type Issue,
  type IssueRow,
  type IssueType,
  type KBFeedback,
  type Org,
  type Principal,
  type Project,
  type Queue,
  type RequestField,
  type RequestType,
  type SLA,
  type SLACalendar,
  type SLAReport,
  type SLAState,
  type Status,
} from "./model";
import {
  AssetOptions,
  CustomerApprovals,
  DeskExtras,
  RaiseRequest,
} from "./Customers";
import { Participants } from "./Participants";
import { useInstanceAdmin } from "./ProjectIntegrations";
import { edited, ProjectScope } from "./ProjectScope";
import { TabHead } from "./ui";
import "./work.css";

const formFieldTypes = [
  "text",
  "longtext",
  "url",
  "number",
  "date",
  "select",
  "multiselect",
  "checkbox",
  "asset",
];
const enc = encodeURIComponent;

/** SLAChips shows where a request stands against its goals. */
export function SLAChips({ states }: { states: SLAState[] }) {
  if (!states.length) return null;
  return (
    <span className="work-sla">
      {states.map((s) => (
        <Badge
          key={s.slaId}
          tone={
            s.state === "breached"
              ? "bad"
              : s.state === "met"
                ? "good"
                : "neutral"
          }
        >
          {s.name}: {slaStateLabels[s.state]}
          {(s.state === "running" || s.state === "paused") &&
            ` (${minutesText(s.remainingMinutes)} left)`}
        </Badge>
      ))}
    </span>
  );
}

/** ServiceDeskPanel is a project's Service Desk tab. */
export function ServiceDeskPanel({
  project,
  types,
  onChange,
}: {
  project: Project;
  types: IssueType[];
  onChange?: () => void;
}) {
  const [tab, setTab] = useState("settings");
  const admin = can(project, "administer");
  return (
    <Tabs
      label="Service Desk"
      active={tab}
      onChange={setTab}
      tabs={[
        { id: "settings", label: "Settings" },
        { id: "types", label: "Request Types" },
        { id: "slas", label: "SLAs" },
        { id: "queues", label: "Queues" },
        { id: "report", label: "Report" },
      ]}
    >
      {tab === "settings" && (
        <>
          <DeskSettings project={project} admin={admin} onChange={onChange} />
          {admin && <DeskAccessPanel project={project} />}
        </>
      )}
      {tab === "types" && (
        <RequestTypes project={project} types={types} admin={admin} />
      )}
      {tab === "slas" && <SLAs project={project} admin={admin} />}
      {tab === "queues" && <QueuesEditor project={project} admin={admin} />}
      {tab === "report" && <DeskReport project={project} />}
    </Tabs>
  );
}

function DeskSettings({
  project,
  admin,
  onChange,
}: {
  project: Project;
  admin: boolean;
  onChange?: () => void;
}) {
  const instanceAdmin = useInstanceAdmin();
  const [d, setD] = useState<Desk | null>(null);
  const [saved, setSaved] = useState<Desk | null>(null);
  // take shows what Core has.
  const take = (d: Desk) => {
    setD(d);
    setSaved(d);
  };
  const [error, setError] = useState("");
  const [said, setSaid] = useState("");
  const [schedules, setSchedules] = useState<{ id: string; name: string }[]>(
    [],
  );
  const [policies, setPolicies] = useState<{ id: string; name: string }[]>([]);
  const [types, setTypes] = useState<RequestType[]>([]);
  const [statuses, setStatuses] = useState<Status[]>([]);
  useEffect(() => {
    api<{ id: string; name: string }[]>("/escalation-policies")
      .then((l) => setPolicies(Array.isArray(l) ? l : []))
      .catch(() => setPolicies([]));
    deskApi
      .requestTypes(project.key)
      .then(setTypes)
      .catch(() => setTypes([]));
    workApi
      .statuses(project.id)
      .then((l) => setStatuses(l.filter((s) => !s.archived)))
      .catch(() => setStatuses([]));
    deskApi
      .desk(project.key)
      .then(take)
      .catch((e) => setError(message(e)));
    api<{ id: string; name: string }[]>("/oncall/schedules")
      .then((l) => setSchedules(Array.isArray(l) ? l : []))
      .catch(() => setSchedules([]));
  }, [project.key]);
  async function logo(file: File | undefined) {
    if (!file) return;
    setError("");
    setSaid("");
    try {
      const data = await new Promise<string>((ok, bad) => {
        const r = new FileReader();
        r.onload = () => ok(String(r.result).replace(/^data:[^,]*,/, ""));
        r.onerror = () => bad(new Error("The file could not be read."));
        r.readAsDataURL(file);
      });
      take(
        await api<Desk>(
          "/work/projects/" + encodeURIComponent(project.key) + "/desk/logo",
          "PUT",
          { data },
        ),
      );
      setSaid("Saved the portal logo.");
    } catch (e) {
      setError(message(e));
    }
  }
  async function clearLogo() {
    setError("");
    try {
      take(
        await api<Desk>(
          "/work/projects/" +
            encodeURIComponent(project.key) +
            "/desk/logo/clear",
          "POST",
        ),
      );
      setSaid("Removed the portal logo.");
    } catch (e) {
      setError(message(e));
    }
  }
  if (!d)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading the desk" />
    );
  const set = (c: Partial<Desk>) => setD({ ...d, ...c });
  async function save() {
    setError("");
    setSaid("");
    try {
      take(await deskApi.saveDesk(project.key, d!));
      setSaid("Saved the service desk.");
      // The project's Queues tab comes and goes with its desk.
      onChange?.();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="Service Desk">
      <ProjectScope project={project} changed={edited(d, saved)} />
      <p className="help-text">
        Customers raise requests on the support portal at{" "}
        <a href="/support/">/support/</a>. Agents work them here as issues; only
        public comments and files shown on the portal reach customers.
      </p>
      <fieldset className="work-checks" disabled={!admin}>
        <legend>Portal</legend>
        <label className="check">
          <input
            type="checkbox"
            checked={d.enabled}
            onChange={(e) => set({ enabled: e.target.checked })}
          />
          Open the Desk on the Portal
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={d.allCustomers}
            onChange={(e) => set({ allCustomers: e.target.checked })}
          />
          Every Customer Account May Use It
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={d.csat}
            onChange={(e) => set({ csat: e.target.checked })}
          />
          Ask Customers to Rate Resolved Requests
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={!!d.answers}
            disabled={!d.knowledgeSpace && !d.answers}
            onChange={(e) => set({ answers: e.target.checked })}
          />
          Answer Questions From the Knowledge Base
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={d.hideAgentNames}
            onChange={(e) => set({ hideAgentNames: e.target.checked })}
          />
          Show Staff Replies as From Support
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={d.inCalendarFeed}
            onChange={(e) => set({ inCalendarFeed: e.target.checked })}
          />
          Include Requests in Calendar App Feeds
        </label>
      </fieldset>
      <div className="work-form">
        <Field label="Portal Name" hint="Empty uses the project's name.">
          <input
            value={d.name}
            maxLength={120}
            disabled={!admin}
            onChange={(e) => set({ name: e.target.value })}
          />
        </Field>
        <Field
          label="Email Customers From"
          hint="An address your mail server may send from, such as support@example.com. Empty uses WeManageIt's. Instance administrators set it."
        >
          <input
            type="email"
            value={d.mailFrom ?? ""}
            maxLength={254}
            disabled={!admin || !instanceAdmin}
            onChange={(e) => set({ mailFrom: e.target.value })}
          />
        </Field>
        <Field
          label="Knowledge Base Space"
          hint="The key of a public Docs space; everything in it is shown to customers."
        >
          <input
            value={d.knowledgeSpace}
            maxLength={40}
            disabled={!admin}
            onChange={(e) => set({ knowledgeSpace: e.target.value.trim() })}
          />
        </Field>
        <Field
          label="Files per Customer (MB)"
          hint="What each customer may upload through the portal, across desks."
        >
          <input
            type="number"
            min={1}
            max={102400}
            value={d.customerQuotaMb}
            disabled={!admin}
            onChange={(e) => set({ customerQuotaMb: Number(e.target.value) })}
          />
        </Field>
        <Field
          label="Files for This Desk (MB)"
          hint="What all customers together may upload to this desk."
        >
          <input
            type="number"
            min={1}
            max={1048576}
            value={d.deskQuotaMb}
            disabled={!admin}
            onChange={(e) => set({ deskQuotaMb: Number(e.target.value) })}
          />
        </Field>
        <Field
          label="New Requests per Minute"
          hint="For the whole desk; each customer also has their own limit."
        >
          <input
            type="number"
            min={1}
            max={10000}
            value={d.requestsPerMinute}
            disabled={!admin}
            onChange={(e) => set({ requestsPerMinute: Number(e.target.value) })}
          />
        </Field>
      </div>
      <Field label="Introduction">
        <textarea
          className="work-wide"
          value={d.intro}
          maxLength={2000}
          disabled={!admin}
          onChange={(e) => set({ intro: e.target.value })}
        />
      </Field>
      <div className="work-form">
        <Field
          label="On-Call Schedule"
          hint={
            d.onCallSchedule
              ? d.onCallNow
                ? `New requests go to ${d.onCallNow}, who is on call now.`
                : "Nobody is on call now; new requests wait unassigned."
              : "New requests go to whoever is on call, when they may browse this project."
          }
        >
          <select
            value={d.onCallSchedule ?? ""}
            disabled={!admin}
            onChange={(e) => set({ onCallSchedule: e.target.value })}
          >
            <option value="">Nobody (Unassigned)</option>
            {schedules.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </Field>
        <Field
          label="Escalation Policy"
          hint="Paged through an incident, until someone acknowledges, for the requests chosen below."
        >
          <select
            value={d.escalationPolicy ?? ""}
            disabled={!admin}
            onChange={(e) => set({ escalationPolicy: e.target.value })}
          >
            <option value="">None</option>
            {d.escalationPolicy &&
              !policies.some((p) => p.id === d.escalationPolicy) && (
                <option value={d.escalationPolicy}>Another Policy</option>
              )}
            {policies.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
        <Field
          label="Portal Accent"
          hint="A tone from the theme, so it reads well in every theme."
        >
          <select
            value={d.accent ?? "default"}
            disabled={!admin}
            onChange={(e) => set({ accent: e.target.value as Desk["accent"] })}
          >
            {Object.entries(portalAccents).map(([k, l]) => (
              <option key={k} value={k}>
                {l}
              </option>
            ))}
          </select>
        </Field>
      </div>
      <Field
        label="Portal Footer"
        hint="Plain text under every portal page, such as opening hours or a phone number."
      >
        <input
          className="work-wide"
          value={d.footer ?? ""}
          maxLength={300}
          disabled={!admin}
          onChange={(e) => set({ footer: e.target.value })}
        />
      </Field>
      {d.escalationPolicy && (
        <fieldset className="work-fieldset">
          <legend>Page On-Call For</legend>
          {types.map((t) => (
            <label className="check" key={t.id}>
              <input
                type="checkbox"
                checked={!!d.pageTypes?.includes(t.id)}
                disabled={!admin}
                onChange={(e) =>
                  set({
                    pageTypes: e.target.checked
                      ? [...(d.pageTypes ?? []), t.id]
                      : (d.pageTypes ?? []).filter((id) => id !== t.id),
                  })
                }
              />
              New Requests: {t.name}
            </label>
          ))}
          <label className="check">
            <input
              type="checkbox"
              checked={!!d.pageOnBreach}
              disabled={!admin}
              onChange={(e) => set({ pageOnBreach: e.target.checked })}
            />
            Requests That Miss an SLA
          </label>
        </fieldset>
      )}
      <Field
        label="Portal Logo"
        hint={
          (d.logo ? "A logo is set. " : "") +
          "A PNG or JPEG of at most 200 KB, 16 to 1024 pixels a side."
        }
      >
        <div className="toolbar">
          <input
            type="file"
            accept="image/png,image/jpeg"
            disabled={!admin}
            onChange={(e) => void logo(e.target.files?.[0])}
          />
          {admin && d.logo && <Button onClick={clearLogo}>Remove Logo</Button>}
        </div>
      </Field>
      <DeskExtras desk={d} admin={admin} statuses={statuses} onChange={set} />
      {admin && (
        <div>
          <Button className="primary" onClick={save}>
            Save Service Desk
          </Button>
        </div>
      )}
      {said && <p role="status">{said}</p>}
      <ErrorBox error={error} />
    </Panel>
  );
}

function DeskAccessPanel({ project }: { project: Project }) {
  const [list, setList] = useState<DeskAccess[] | null>(null);
  const [orgs, setOrgs] = useState<Org[]>([]);
  const [customers, setCustomers] = useState<Customer[]>([]);
  const [pick, setPick] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    deskApi
      .access(project.key)
      .then(setList)
      .catch((e) => setError(message(e)));
    deskApi
      .orgs()
      .then(setOrgs)
      .catch(() => {});
    deskApi
      .customers()
      .then(setCustomers)
      .catch(() => {});
  }, [project.key]);
  async function save(next: DeskAccess[]) {
    setError("");
    try {
      setList(await deskApi.saveAccess(project.key, next));
    } catch (e) {
      setError(message(e));
    }
  }
  if (!list)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading access" />
    );
  const has = (k: string, id: string) =>
    list.some((a) => a.kind === k && a.principalId === id);
  return (
    <Panel title="Who May Use It" meta={String(list.length)}>
      <ProjectScope project={project} />
      <p className="help-text">
        People who may browse the project always may. Add organisations and
        customers here.
      </p>
      {list.length > 0 && (
        <ul className="work-list">
          {list.map((a) => (
            <li key={a.kind + a.principalId}>
              <span>
                {a.name || a.principalId}{" "}
                <span className="work-muted">
                  {a.kind === "org" ? "Organisation" : "Person"}
                </span>
              </span>
              <Button
                aria-label={`Remove ${a.name}`}
                onClick={() =>
                  save(
                    list.filter(
                      (x) =>
                        !(x.kind === a.kind && x.principalId === a.principalId),
                    ),
                  )
                }
              >
                Remove
              </Button>
            </li>
          ))}
        </ul>
      )}
      <div className="work-filters">
        <Field label="Add">
          <select value={pick} onChange={(e) => setPick(e.target.value)}>
            <option value="">Choose</option>
            {orgs
              .filter((o) => !has("org", o.id))
              .map((o) => (
                <option key={o.id} value={"org:" + o.id}>
                  {o.name} (Organisation)
                </option>
              ))}
            {customers
              .filter((c) => !has("user", c.id))
              .map((c) => (
                <option key={c.id} value={"user:" + c.id}>
                  {c.name} (Customer)
                </option>
              ))}
          </select>
        </Field>
        <Button
          disabled={!pick}
          onClick={() => {
            const [kind, id] = pick.split(":");
            setPick("");
            void save([
              ...list,
              { kind: kind as "user" | "org", principalId: id, name: "" },
            ]);
          }}
        >
          Add Access
        </Button>
      </div>
      <ErrorBox error={error} />
    </Panel>
  );
}

const blankType = (
  types: IssueType[],
  project: Project,
): Partial<RequestType> => ({
  name: "",
  description: "",
  group: "",
  icon: "help",
  typeId:
    project.issueTypeIds.find((id) => types.some((t) => t.id === id)) || "",
  fields: [],
  position: 0,
  hidden: false,
});

function RequestTypes({
  project,
  types,
  admin,
}: {
  project: Project;
  types: IssueType[];
  admin: boolean;
}) {
  const [list, setList] = useState<RequestType[] | null>(null);
  const [fields, setFields] = useState<WorkField[]>([]);
  const [editing, setEditing] = useState<Partial<RequestType> | null>(null);
  const [error, setError] = useState("");
  const load = () =>
    deskApi
      .requestTypes(project.key)
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
    workApi
      .fields(project.id)
      .then(setFields)
      .catch(() => {});
  }, [project.key]);
  async function remove(t: RequestType) {
    setError("");
    try {
      await deskApi.removeRequestType(project.key, t.id);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel
      title="Request Types"
      meta={list ? String(list.length) : undefined}
      action={
        admin && (
          <Button onClick={() => setEditing(blankType(types, project))}>
            Add Request Type
          </Button>
        )
      }
    >
      <ProjectScope project={project} />
      <p className="help-text">
        What customers choose on the portal. Each opens an issue of its type
        with the form's fields.
      </p>
      {!list ? (
        <LoadingPlaceholder label="Loading request types" />
      ) : list.length === 0 ? (
        <p className="muted">No request types yet.</p>
      ) : (
        <ul className="work-list">
          {list.map((t) => (
            <li key={t.id}>
              <span>
                <strong>{t.name}</strong>{" "}
                <span className="work-muted">
                  {t.group || "Requests"} ·{" "}
                  {types.find((x) => x.id === t.typeId)?.name}
                  {t.hidden && " · Hidden"} · {t.fields.length} fields
                </span>
              </span>
              {admin && (
                <span className="work-actions">
                  <Button onClick={() => setEditing(t)}>Edit</Button>
                  <Button
                    aria-label={`Remove ${t.name}`}
                    onClick={() => remove(t)}
                  >
                    Remove
                  </Button>
                </span>
              )}
            </li>
          ))}
        </ul>
      )}
      <ErrorBox error={error} />
      {editing && (
        <RequestTypeEditor
          project={project}
          types={types}
          fields={fields}
          value={editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
    </Panel>
  );
}

function RequestTypeEditor({
  project,
  types,
  fields,
  value,
  onClose,
  onSaved,
}: {
  project: Project;
  types: IssueType[];
  fields: WorkField[];
  value: Partial<RequestType>;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [t, setT] = useState(value);
  const [error, setError] = useState("");
  const set = (c: Partial<RequestType>) => setT({ ...t, ...c });
  const usable = fields.filter(
    (f) =>
      formFieldTypes.includes(f.type) &&
      !f.archived &&
      (!f.projectIds?.length || f.projectIds.includes(project.id)) &&
      (!f.typeIds?.length || f.typeIds.includes(t.typeId || "")),
  );
  const list = t.fields || [];
  const setField = (i: number, c: Partial<RequestField>) =>
    set({ fields: list.map((x, j) => (i === j ? { ...x, ...c } : x)) });
  async function save() {
    setError("");
    try {
      await deskApi.saveRequestType(project.key, t);
      onSaved();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal
      title={t.id ? "Edit Request Type" : "Add Request Type"}
      onClose={onClose}
      wide
    >
      <div className="work-filters">
        <Field label="Name">
          <input
            value={t.name}
            maxLength={80}
            onChange={(e) => set({ name: e.target.value })}
          />
        </Field>
        <Field label="Group" hint="Groups the catalogue on the portal.">
          <input
            value={t.group}
            maxLength={60}
            onChange={(e) => set({ group: e.target.value })}
          />
        </Field>
        <Field label="Issue Type">
          <select
            value={t.typeId}
            onChange={(e) => set({ typeId: e.target.value })}
          >
            {types
              .filter((x) => project.issueTypeIds.includes(x.id))
              .map((x) => (
                <option key={x.id} value={x.id}>
                  {x.name}
                </option>
              ))}
          </select>
        </Field>
        <Field label="Icon" hint="A name such as help, server or key.">
          <input
            value={t.icon}
            maxLength={30}
            onChange={(e) => set({ icon: e.target.value.trim() })}
          />
        </Field>
      </div>
      <Field label="Description">
        <textarea
          className="work-wide"
          value={t.description}
          maxLength={500}
          onChange={(e) => set({ description: e.target.value })}
        />
      </Field>
      <label className="check">
        <input
          type="checkbox"
          checked={!!t.hidden}
          onChange={(e) => set({ hidden: e.target.checked })}
        />
        Hide From the Portal
      </label>
      <Field
        label="Plugin Form"
        hint="Optional: a plugin's request form, such as example-plugin/access. Its questions are added on the portal and the plugin checks the answers; it needs an administrator's grant for request forms and the project's plugin switch on."
      >
        <input
          value={t.pluginForm ?? ""}
          maxLength={140}
          spellCheck={false}
          onChange={(e) => set({ pluginForm: e.target.value.trim() })}
        />
      </Field>
      <h3>Form Fields</h3>
      <p className="help-text">
        Summary and description are always asked. A hidden field takes its
        default; a field shown only when another has a value appears below that
        field.
      </p>
      {list.map((x, i) => {
        const f = fields.find((y) => y.id === x.fieldId);
        const above = list.slice(0, i);
        return (
          <fieldset key={x.fieldId} className="work-checks">
            <legend>{f?.name ?? "Field"}</legend>
            <div className="work-filters">
              <Field label="Label">
                <input
                  value={x.label}
                  maxLength={80}
                  onChange={(e) => setField(i, { label: e.target.value })}
                />
              </Field>
              <Field label="Help">
                <input
                  value={x.help}
                  maxLength={300}
                  onChange={(e) => setField(i, { help: e.target.value })}
                />
              </Field>
              <Field label="Default" hint='A value as JSON, such as "text".'>
                <input
                  value={
                    x.default === undefined ? "" : JSON.stringify(x.default)
                  }
                  onChange={(e) => {
                    let v: unknown = undefined;
                    try {
                      v = e.target.value
                        ? JSON.parse(e.target.value)
                        : undefined;
                    } catch {
                      v = e.target.value;
                    }
                    setField(i, { default: v });
                  }}
                />
              </Field>
              {above.length > 0 && (
                <Field label="Show Only When">
                  <select
                    value={x.showWhen?.fieldId || ""}
                    onChange={(e) =>
                      setField(i, {
                        showWhen: e.target.value
                          ? {
                              fieldId: e.target.value,
                              equals: x.showWhen?.equals || "",
                            }
                          : null,
                      })
                    }
                  >
                    <option value="">Always</option>
                    {above.map((a) => (
                      <option key={a.fieldId} value={a.fieldId}>
                        {fields.find((y) => y.id === a.fieldId)?.name}
                      </option>
                    ))}
                  </select>
                </Field>
              )}
              {x.showWhen && (
                <Field label="Has the Value" hint="An option's ID, or text.">
                  <input
                    value={x.showWhen.equals}
                    maxLength={200}
                    onChange={(e) =>
                      setField(i, {
                        showWhen: {
                          fieldId: x.showWhen!.fieldId,
                          equals: e.target.value,
                        },
                      })
                    }
                  />
                </Field>
              )}
            </div>
            {f?.type === "asset" && (
              <AssetOptions
                value={x.assets ?? []}
                onChange={(assets) => setField(i, { assets })}
              />
            )}
            <label className="check">
              <input
                type="checkbox"
                checked={x.required}
                onChange={(e) => setField(i, { required: e.target.checked })}
              />
              Required
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={x.hidden}
                onChange={(e) => setField(i, { hidden: e.target.checked })}
              />
              Hidden
            </label>
            <Button
              onClick={() => set({ fields: list.filter((_, j) => j !== i) })}
            >
              Remove Field
            </Button>
          </fieldset>
        );
      })}
      <Field label="Add a Field">
        <select
          value=""
          onChange={(e) =>
            e.target.value &&
            set({
              fields: [
                ...list,
                {
                  fieldId: e.target.value,
                  label: "",
                  help: "",
                  required: false,
                  hidden: false,
                },
              ],
            })
          }
        >
          <option value="">Choose a field</option>
          {usable
            .filter((f) => !list.some((x) => x.fieldId === f.id))
            .map((f) => (
              <option key={f.id} value={f.id}>
                {f.name}
              </option>
            ))}
        </select>
      </Field>
      <ErrorBox error={error} />
      <div className="work-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button className="primary" onClick={save}>
          Save Request Type
        </Button>
      </div>
    </Modal>
  );
}

function SLAs({ project, admin }: { project: Project; admin: boolean }) {
  const [list, setList] = useState<SLA[] | null>(null);
  const [calendars, setCalendars] = useState<SLACalendar[]>([]);
  const [statuses, setStatuses] = useState<Status[]>([]);
  const [requestTypes, setRequestTypes] = useState<RequestType[]>([]);
  const [editing, setEditing] = useState<Partial<SLA> | null>(null);
  const [error, setError] = useState("");
  const load = () =>
    deskApi
      .slas(project.key)
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
    deskApi
      .calendars()
      .then(setCalendars)
      .catch(() => {});
    workApi
      .statuses(project.id)
      .then(setStatuses)
      .catch(() => {});
    deskApi
      .requestTypes(project.key)
      .then(setRequestTypes)
      .catch(() => {});
  }, [project.key]);
  async function save() {
    setError("");
    try {
      await deskApi.saveSLA(project.key, editing!);
      setEditing(null);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function remove(s: SLA) {
    setError("");
    try {
      await deskApi.removeSLA(project.key, s.id);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  const e = editing;
  const toggle = (list: string[], id: string, on: boolean) =>
    on ? [...list.filter((x) => x !== id), id] : list.filter((x) => x !== id);
  return (
    <Panel
      title="SLAs"
      meta={list ? String(list.length) : undefined}
      action={
        admin && (
          <Button
            onClick={() =>
              setEditing({
                name: "",
                metric: "first_response",
                targetMinutes: 240,
                warnPercent: 75,
                calendarId: "",
                pauseStatusIds: [],
                match: { requestTypeIds: [], priorities: [] },
              })
            }
          >
            Add SLA
          </Button>
        )
      }
    >
      <ProjectScope project={project} />
      <p className="help-text">
        Goals for the time to the first public reply and to resolution, in
        business time on a calendar or in all hours without one. The assignee
        (or the lead) hears when a goal is at risk and when it is breached; a
        breach also starts Flows on the work.issue.sla_breached event.
      </p>
      {!list ? (
        <LoadingPlaceholder label="Loading SLAs" />
      ) : list.length === 0 ? (
        <p className="muted">No SLAs yet.</p>
      ) : (
        <ul className="work-list">
          {list.map((s) => (
            <li key={s.id}>
              <span>
                <strong>{s.name}</strong>{" "}
                <span className="work-muted">
                  {s.metric === "first_response"
                    ? "First Response"
                    : "Resolution"}{" "}
                  · {minutesText(s.targetMinutes)} ·{" "}
                  {calendars.find((c) => c.id === s.calendarId)?.name ||
                    "All Hours"}
                </span>
              </span>
              {admin && (
                <span className="work-actions">
                  <Button onClick={() => setEditing(s)}>Edit</Button>
                  <Button
                    aria-label={`Remove ${s.name}`}
                    onClick={() => remove(s)}
                  >
                    Remove
                  </Button>
                </span>
              )}
            </li>
          ))}
        </ul>
      )}
      <ErrorBox error={error} />
      {e && (
        <Modal
          title={e.id ? "Edit SLA" : "Add SLA"}
          onClose={() => setEditing(null)}
          wide
        >
          <div className="work-filters">
            <Field label="Name">
              <input
                value={e.name}
                maxLength={80}
                onChange={(x) => setEditing({ ...e, name: x.target.value })}
              />
            </Field>
            <Field label="Goal">
              <select
                value={e.metric}
                onChange={(x) =>
                  setEditing({ ...e, metric: x.target.value as SLA["metric"] })
                }
              >
                <option value="first_response">Time to First Response</option>
                <option value="resolution">Time to Resolution</option>
              </select>
            </Field>
            <Field label="Target (Minutes)">
              <input
                type="number"
                min={1}
                value={e.targetMinutes}
                onChange={(x) =>
                  setEditing({ ...e, targetMinutes: Number(x.target.value) })
                }
              />
            </Field>
            <Field label="Warn At (Percent)">
              <input
                type="number"
                min={1}
                max={99}
                value={e.warnPercent}
                onChange={(x) =>
                  setEditing({ ...e, warnPercent: Number(x.target.value) })
                }
              />
            </Field>
            <Field label="Calendar">
              <select
                value={e.calendarId}
                onChange={(x) =>
                  setEditing({ ...e, calendarId: x.target.value })
                }
              >
                <option value="">All Hours</option>
                {calendars.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name}
                  </option>
                ))}
              </select>
            </Field>
          </div>
          <fieldset className="work-checks">
            <legend>Request Types (None Means All)</legend>
            {requestTypes.map((t) => (
              <label key={t.id} className="check">
                <input
                  type="checkbox"
                  checked={!!e.match?.requestTypeIds.includes(t.id)}
                  onChange={(x) =>
                    setEditing({
                      ...e,
                      match: {
                        priorities: e.match?.priorities || [],
                        requestTypeIds: toggle(
                          e.match?.requestTypeIds || [],
                          t.id,
                          x.target.checked,
                        ),
                      },
                    })
                  }
                />
                {t.name}
              </label>
            ))}
          </fieldset>
          <fieldset className="work-checks">
            <legend>Priorities (None Means All)</legend>
            {Object.entries(priorityLabels).map(([id, label]) => (
              <label key={id} className="check">
                <input
                  type="checkbox"
                  checked={!!e.match?.priorities.includes(id)}
                  onChange={(x) =>
                    setEditing({
                      ...e,
                      match: {
                        requestTypeIds: e.match?.requestTypeIds || [],
                        priorities: toggle(
                          e.match?.priorities || [],
                          id,
                          x.target.checked,
                        ),
                      },
                    })
                  }
                />
                {label}
              </label>
            ))}
          </fieldset>
          <fieldset className="work-checks">
            <legend>Pause While In</legend>
            {statuses
              .filter((s) => !s.archived)
              .map((s) => (
                <label key={s.id} className="check">
                  <input
                    type="checkbox"
                    checked={!!e.pauseStatusIds?.includes(s.id)}
                    onChange={(x) =>
                      setEditing({
                        ...e,
                        pauseStatusIds: toggle(
                          e.pauseStatusIds || [],
                          s.id,
                          x.target.checked,
                        ),
                      })
                    }
                  />
                  {s.name}
                </label>
              ))}
          </fieldset>
          <ErrorBox error={error} />
          <div className="work-actions">
            <button type="button" onClick={() => setEditing(null)}>
              Cancel
            </button>
            <Button className="primary" onClick={save}>
              Save SLA
            </Button>
          </div>
        </Modal>
      )}
    </Panel>
  );
}

const columnLabels: Record<string, string> = {
  key: "Key",
  summary: "Summary",
  status: "Status",
  priority: "Priority",
  assignee: "Assignee",
  reporter: "Reporter",
  created: "Created",
  updated: "Updated",
  sla: "SLA",
};

function QueuesEditor({
  project,
  admin,
}: {
  project: Project;
  admin: boolean;
}) {
  const [list, setList] = useState<Queue[] | null>(null);
  const [editing, setEditing] = useState<Partial<Queue> | null>(null);
  const [error, setError] = useState("");
  const load = () =>
    deskApi
      .queues(project.key)
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [project.key]);
  async function save() {
    setError("");
    try {
      await deskApi.saveQueue(project.key, editing!);
      setEditing(null);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function remove(q: Queue) {
    try {
      await deskApi.removeQueue(project.key, q.id);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel
      title="Queues"
      meta={list ? String(list.length) : undefined}
      action={
        admin && (
          <Button
            onClick={() =>
              setEditing({
                name: "",
                wql: "",
                columns: ["key", "summary", "status", "assignee", "sla"],
              })
            }
          >
            Add Queue
          </Button>
        )
      }
    >
      <ProjectScope project={project} />
      <p className="help-text">
        Saved views of the desk's requests, worked from the project's{" "}
        <a href={workHash(project.key, "queues")}>Queues</a> tab. Each is a WQL
        filter within this project.
      </p>
      {list && list.length > 0 ? (
        <ul className="work-list">
          {list.map((q) => (
            <li key={q.id}>
              <span>
                <strong>{q.name}</strong>{" "}
                <span className="work-muted work-mono">
                  {q.wql || "All requests"}
                </span>
              </span>
              {admin && (
                <span className="work-actions">
                  <Button onClick={() => setEditing(q)}>Edit</Button>
                  <Button
                    aria-label={`Remove ${q.name}`}
                    onClick={() => remove(q)}
                  >
                    Remove
                  </Button>
                </span>
              )}
            </li>
          ))}
        </ul>
      ) : (
        list && <p className="muted">No queues yet.</p>
      )}
      <ErrorBox error={error} />
      {editing && (
        <Modal
          title={editing.id ? "Edit Queue" : "Add Queue"}
          onClose={() => setEditing(null)}
        >
          <Field label="Name">
            <input
              value={editing.name}
              maxLength={80}
              onChange={(e) => setEditing({ ...editing, name: e.target.value })}
            />
          </Field>
          <Field
            label="Filter (WQL)"
            hint="For example: status != Done AND assignee is empty"
          >
            <textarea
              className="work-wide work-mono"
              value={editing.wql}
              maxLength={4000}
              onChange={(e) => setEditing({ ...editing, wql: e.target.value })}
            />
          </Field>
          <fieldset className="work-checks">
            <legend>Columns</legend>
            {Object.entries(columnLabels).map(([id, label]) => (
              <label key={id} className="check">
                <input
                  type="checkbox"
                  checked={!!editing.columns?.includes(id)}
                  onChange={(e) =>
                    setEditing({
                      ...editing,
                      columns: e.target.checked
                        ? [...(editing.columns || []), id]
                        : (editing.columns || []).filter((c) => c !== id),
                    })
                  }
                />
                {label}
              </label>
            ))}
          </fieldset>
          <ErrorBox error={error} />
          <div className="work-actions">
            <button type="button" onClick={() => setEditing(null)}>
              Cancel
            </button>
            <Button className="primary" onClick={save}>
              Save Queue
            </Button>
          </div>
        </Modal>
      )}
    </Panel>
  );
}

function DeskReport({ project }: { project: Project }) {
  const [days, setDays] = useState(30);
  const [report, setReport] = useState<SLAReport | null>(null);
  const [feedback, setFeedback] = useState<KBFeedback[]>([]);
  const [error, setError] = useState("");
  useEffect(() => {
    deskApi
      .report(project.key, days)
      .then(setReport)
      .catch((e) => setError(message(e)));
    deskApi
      .kbFeedback(project.key)
      .then(setFeedback)
      .catch(() => {});
  }, [project.key, days]);
  return (
    <>
      <Panel title="SLA Report">
        <Field label="Requests Raised In">
          <select
            value={days}
            onChange={(e) => setDays(Number(e.target.value))}
          >
            <option value={7}>The Last 7 Days</option>
            <option value={30}>The Last 30 Days</option>
            <option value={90}>The Last 90 Days</option>
          </select>
        </Field>
        <ErrorBox error={error} />
        {report && (
          <>
            {report.goals.length === 0 ? (
              <p className="muted">No SLAs yet.</p>
            ) : (
              <ul className="work-list">
                {report.goals.map((g) => (
                  <li key={g.slaId}>
                    <strong>{g.name}</strong>
                    <span className="work-muted">
                      {g.metPercent}% met · {g.met} met · {g.breached} breached
                      · {g.open} open
                    </span>
                  </li>
                ))}
              </ul>
            )}
            <p className="work-note">
              Satisfaction:{" "}
              {report.csat.count
                ? `${report.csat.average.toFixed(1)} of 5 from ${report.csat.count} ratings`
                : "no ratings yet"}
              .
            </p>
          </>
        )}
      </Panel>
      <Panel title="Article Feedback">
        {feedback.length === 0 ? (
          <p className="muted">No feedback on articles yet.</p>
        ) : (
          <ul className="work-list">
            {feedback.map((f) => (
              <li key={f.pageId}>
                <span>{f.title || f.pageId}</span>
                <span className="work-muted">
                  {f.helpful} helpful · {f.notHelpful} not helpful
                </span>
              </li>
            ))}
          </ul>
        )}
      </Panel>
    </>
  );
}

/** RequestPanel shows a request's customer and SLAs beside the issue, and
 * starts a knowledge base article once it is resolved. */
export function RequestPanel({ issue }: { issue: Issue }) {
  const [c, setC] = useState<CustomerContext | null>(null);
  const [sla, setSla] = useState<SLAState[]>([]);
  const [error, setError] = useState("");
  const [said, setSaid] = useState("");
  useEffect(() => {
    if (!issue.requestTypeId) return;
    deskApi
      .customer(issue.key)
      .then(setC)
      .catch(() => {});
    deskApi
      .issueSLA(issue.key)
      .then(setSla)
      .catch(() => {});
  }, [issue.key, issue.requestTypeId, issue.statusId]);
  if (!issue.requestTypeId) return null;
  async function article() {
    setError("");
    try {
      const page = await deskApi.article(issue.key);
      setSaid(page.id);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <Panel title="Customer Request">
        {c && (
          <div className="work-customer">
            <strong>{c.name}</strong>
            {c.customer && <Badge>Customer</Badge>}
            {c.email && <span className="work-muted">{c.email}</span>}
            {c.org && <span className="work-muted">{c.org}</span>}
          </div>
        )}
        <SLAChips states={sla} />
        <Participants issue={issue} />
        <CustomerApprovals issue={issue} />
        {c && c.requests.length > 0 && (
          <>
            <h3 className="work-small-title">Other Requests</h3>
            <ul className="work-list">
              {c.requests.map((r) => (
                <li key={r.key}>
                  <a href={issueHash(r.key)}>
                    {r.key} {r.summary}
                  </a>
                  <span className="work-muted">{r.status}</span>
                </li>
              ))}
            </ul>
          </>
        )}
        {issue.resolvedAt && can(issue, "edit") && (
          <div>
            <p className="help-text">
              Saves a draft in the knowledge base from the description and the
              public replies. Customers and public readers do not see it until a
              space administrator reviews it and moves it out of Article Drafts
              From Requests.
            </p>
            <Button onClick={article}>Draft Article</Button>
          </div>
        )}
        {said && (
          <p role="status">
            Saved a draft for review in the knowledge base.{" "}
            <a href={"#Docs?page=" + enc(said)}>Open It</a>
          </p>
        )}
        <ErrorBox error={error} />
      </Panel>
      {c?.plugins && c.plugins.length > 0 && (
        <CustomerPanels
          issueKey={issue.key}
          plugins={c.plugins}
          load={(plugin) => deskApi.customerPlugin(issue.key, plugin)}
        />
      )}
    </>
  );
}

/** CannedPicker inserts a canned response into a reply. */
export function CannedPicker({
  project,
  onPick,
}: {
  project: string;
  onPick: (body: string) => void;
}) {
  const [list, setList] = useState<Canned[]>([]);
  useEffect(() => {
    deskApi
      .canned(project)
      .then(setList)
      .catch(() => {});
  }, [project]);
  if (list.length === 0) return null;
  return (
    <Field label="Canned Response">
      <select
        value=""
        onChange={(e) => {
          const c = list.find((x) => x.id === e.target.value);
          if (c) onPick(c.body);
        }}
      >
        <option value="">Insert a response</option>
        {list.map((c) => (
          <option key={c.id} value={c.id}>
            {c.name}
            {c.shared ? " (Shared)" : ""}
          </option>
        ))}
      </select>
    </Field>
  );
}

/** WorkQueues is a service project's Queues tab, for its agents: the
 * desk's queues with counts, and the chosen queue's requests with their
 * SLAs. */
export default function WorkQueues({ project: open }: { project: Project }) {
  const project = open.key;
  const [queues, setQueues] = useState<Queue[]>([]);
  const [queue, setQueue] = useState("");
  const [counts, setCounts] = useState<Record<string, number>>({});
  const [rows, setRows] = useState<IssueRow[] | null>(null);
  const [sla, setSla] = useState<Record<string, SLAState[]>>({});
  const [error, setError] = useState("");
  const [raising, setRaising] = useState(false);
  const wqlOf = (q?: Queue) =>
    `project = ${project}` +
    (q?.wql ? ` AND (${q.wql})` : "") +
    " ORDER BY created DESC";
  useEffect(() => {
    if (!open.desk) return;
    setQueues([]);
    setCounts({});
    deskApi
      .queues(project)
      .then(async (list) => {
        setQueues(list);
        setQueue((cur) =>
          list.some((q) => q.id === cur) ? cur : list[0]?.id || "",
        );
        const c: Record<string, number> = {};
        for (const q of list) {
          const page = await api<{ total: number }>("/work/search", "POST", {
            wql: wqlOf(q),
            limit: 1,
          }).catch(() => null);
          if (page) c[q.id] = page.total;
        }
        setCounts(c);
      })
      .catch((e) => setError(message(e)));
  }, [project, open.desk]);
  const current = useMemo(
    () => queues.find((q) => q.id === queue),
    [queues, queue],
  );
  useEffect(() => {
    if (!open.desk) return;
    setRows(null);
    api<{ items: IssueRow[] }>("/work/search", "POST", {
      wql: wqlOf(current),
      limit: 50,
    })
      .then(async (page) => {
        setRows(page.items);
        if (page.items.length)
          setSla(
            await deskApi
              .slaStatus(
                project,
                page.items.map((i) => i.key),
              )
              .catch(() => ({})),
          );
      })
      .catch((e) => setError(message(e)));
  }, [project, open.desk, current?.id]);
  const columns = current?.columns?.length
    ? current.columns
    : ["key", "summary", "status", "assignee", "sla"];
  return (
    <div className="work-page">
      <TabHead title="Queues">
        {open.desk && can(open, "create") && !open.archivedAt && (
          <button type="button" onClick={() => setRaising(true)}>
            Raise a Request
          </button>
        )}
      </TabHead>
      {raising && (
        <RaiseRequest project={open} onClose={() => setRaising(false)} />
      )}
      <ErrorBox error={error} />
      {!open.desk ? (
        <Empty title="No Service Desk">
          This project has no service desk. A project administrator turns one on
          in Project Settings, Service Desk.
        </Empty>
      ) : (
        <>
          {queues.length > 0 && (
            <nav className="work-queue-list" aria-label="Queues">
              {queues.map((q) => (
                <button
                  key={q.id}
                  type="button"
                  aria-pressed={q.id === queue}
                  onClick={() => setQueue(q.id)}
                >
                  {q.name}
                  {counts[q.id] !== undefined && (
                    <span className="work-count">{counts[q.id]}</span>
                  )}
                </button>
              ))}
            </nav>
          )}
          <Panel title={current?.name || "All Requests"}>
            {!rows ? (
              <LoadingPlaceholder label="Loading requests" />
            ) : rows.length === 0 ? (
              <p className="muted">Nothing in this queue.</p>
            ) : (
              <ul className="work-queue-rows">
                {rows.map((r) => (
                  <li key={r.key}>
                    {columns.includes("key") && (
                      <a className="work-mono" href={issueHash(r.key)}>
                        {r.key}
                      </a>
                    )}
                    {columns.includes("summary") && (
                      <a href={issueHash(r.key)} className="work-queue-summary">
                        {r.summary}
                      </a>
                    )}
                    <span className="work-queue-meta">
                      {columns.includes("status") && (
                        <Badge>{r.statusName}</Badge>
                      )}
                      {columns.includes("priority") && (
                        <span>{priorityLabels[r.priority] ?? r.priority}</span>
                      )}
                      {columns.includes("assignee") && (
                        <span className="work-muted">
                          {r.assigneeName || "Unassigned"}
                        </span>
                      )}
                      {columns.includes("sla") && (
                        <SLAChips states={sla[r.key] || []} />
                      )}
                    </span>
                  </li>
                ))}
              </ul>
            )}
          </Panel>
        </>
      )}
    </div>
  );
}

/** SLACalendars lists and edits the SLA calendars (Work Settings). */
export function SLACalendars({ admin }: { admin: boolean }) {
  const [list, setList] = useState<SLACalendar[] | null>(null);
  const [editing, setEditing] = useState<Partial<SLACalendar> | null>(null);
  const [error, setError] = useState("");
  const load = () =>
    deskApi
      .calendars()
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, []);
  async function save() {
    setError("");
    try {
      await deskApi.saveCalendar(editing!);
      setEditing(null);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  const days = [
    "Sunday",
    "Monday",
    "Tuesday",
    "Wednesday",
    "Thursday",
    "Friday",
    "Saturday",
  ];
  const e = editing;
  return (
    <Panel
      title="SLA Calendars"
      meta={list ? String(list.length) : undefined}
      action={
        admin && (
          <Button
            onClick={() =>
              setEditing({
                name: "",
                timeZone: "America/Toronto",
                hours: [1, 2, 3, 4, 5].map((d) => ({
                  day: d,
                  start: "09:00",
                  end: "17:00",
                })),
                holidays: [],
              })
            }
          >
            Add Calendar
          </Button>
        )
      }
    >
      <SettingScope scope="workspace" detail="in every service desk" />
      <p className="help-text">
        Business hours and holidays in a time zone; SLAs on a calendar count
        only that time.
      </p>
      {list && list.length > 0 ? (
        <ul className="work-list">
          {list.map((c) => (
            <li key={c.id}>
              <span>
                <strong>{c.name}</strong>{" "}
                <span className="work-muted">
                  {c.timeZone} · {c.hours.length} windows · {c.holidays.length}{" "}
                  holidays
                </span>
              </span>
              {admin && <Button onClick={() => setEditing(c)}>Edit</Button>}
            </li>
          ))}
        </ul>
      ) : (
        list && <p className="muted">No calendars yet.</p>
      )}
      <ErrorBox error={error} />
      {e && (
        <Modal
          title={e.id ? "Edit Calendar" : "Add Calendar"}
          onClose={() => setEditing(null)}
        >
          <Field label="Name">
            <input
              value={e.name}
              maxLength={80}
              onChange={(x) => setEditing({ ...e, name: x.target.value })}
            />
          </Field>
          <Field label="Time Zone" hint="Such as America/Toronto.">
            <input
              value={e.timeZone}
              maxLength={64}
              onChange={(x) =>
                setEditing({ ...e, timeZone: x.target.value.trim() })
              }
            />
          </Field>
          {days.map((name, d) => {
            const w = e.hours?.find((h) => h.day === d);
            const others = (e.hours || []).filter((h) => h.day !== d);
            return (
              <fieldset key={d} className="work-checks">
                <legend>{name}</legend>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={!!w}
                    onChange={(x) =>
                      setEditing({
                        ...e,
                        hours: x.target.checked
                          ? [
                              ...others,
                              { day: d, start: "09:00", end: "17:00" },
                            ]
                          : others,
                      })
                    }
                  />
                  Working Day
                </label>
                {w && (
                  <div className="work-filters">
                    <Field label="From">
                      <input
                        type="time"
                        value={w.start}
                        onChange={(x) =>
                          setEditing({
                            ...e,
                            hours: [...others, { ...w, start: x.target.value }],
                          })
                        }
                      />
                    </Field>
                    <Field label="To">
                      <input
                        type="time"
                        value={w.end}
                        onChange={(x) =>
                          setEditing({
                            ...e,
                            hours: [...others, { ...w, end: x.target.value }],
                          })
                        }
                      />
                    </Field>
                  </div>
                )}
              </fieldset>
            );
          })}
          <Field
            label="Holidays"
            hint="Dates such as 2026-12-25, separated by commas."
          >
            <input
              value={(e.holidays || []).join(", ")}
              onChange={(x) =>
                setEditing({
                  ...e,
                  holidays: x.target.value
                    .split(",")
                    .map((s) => s.trim())
                    .filter(Boolean),
                })
              }
            />
          </Field>
          <ErrorBox error={error} />
          <div className="work-actions">
            <button type="button" onClick={() => setEditing(null)}>
              Cancel
            </button>
            <Button className="primary" onClick={save}>
              Save Calendar
            </Button>
          </div>
        </Modal>
      )}
    </Panel>
  );
}

/** CustomersPanel lists organisations and customer accounts, and lets
 * instance administrators make them (Work Settings). */
export function CustomersPanel({ admin }: { admin: boolean }) {
  const [orgs, setOrgs] = useState<Org[] | null>(null);
  const [customers, setCustomers] = useState<Customer[]>([]);
  const [error, setError] = useState("");
  const [said, setSaid] = useState("");
  const [orgName, setOrgName] = useState("");
  const [creating, setCreating] = useState<{
    username: string;
    displayName: string;
    email: string;
    orgId: string;
    sendSetup: boolean;
  } | null>(null);
  const [adding, setAdding] = useState<Record<string, string>>({});
  const load = () => {
    deskApi
      .orgs()
      .then(setOrgs)
      .catch((e) => setError(message(e)));
    deskApi
      .customers()
      .then(setCustomers)
      .catch(() => {});
  };
  useEffect(load, []);
  async function run(f: () => Promise<unknown>, done?: string) {
    setError("");
    setSaid("");
    try {
      await f();
      if (done) setSaid(done);
      load();
      return true;
    } catch (e) {
      setError(message(e));
      return false;
    }
  }
  const people: Principal[] = customers.map((c) => ({
    id: c.id,
    name: c.name,
  }));
  return (
    <>
      <SettingScope scope="workspace" detail="in every service desk" />
      <Panel
        title="Organisations"
        meta={orgs ? String(orgs.length) : undefined}
      >
        <p className="help-text">
          Customers in an organisation see the requests shared with it.
        </p>
        <ErrorBox error={error} />
        {said && <p role="status">{said}</p>}
        {orgs?.map((o) => (
          <fieldset key={o.id} className="work-checks">
            <legend>{o.name}</legend>
            {o.members.length === 0 && <p className="muted">No members yet.</p>}
            <ul className="work-list">
              {o.members.map((m) => (
                <li key={m.userId}>
                  <span>{m.name}</span>
                  {admin && (
                    <Button
                      aria-label={`Remove ${m.name} from ${o.name}`}
                      onClick={() =>
                        run(() => deskApi.member(o.id, m.userId, false))
                      }
                    >
                      Remove
                    </Button>
                  )}
                </li>
              ))}
            </ul>
            {admin && (
              <div className="work-filters">
                <Field label="Add a Customer">
                  <select
                    value={adding[o.id] || ""}
                    onChange={(e) =>
                      setAdding({ ...adding, [o.id]: e.target.value })
                    }
                  >
                    <option value="">Choose</option>
                    {people
                      .filter((p) => !o.members.some((m) => m.userId === p.id))
                      .map((p) => (
                        <option key={p.id} value={p.id}>
                          {p.name}
                        </option>
                      ))}
                  </select>
                </Field>
                <Button
                  disabled={!adding[o.id]}
                  onClick={() =>
                    run(() => deskApi.member(o.id, adding[o.id], true))
                  }
                >
                  Add Member
                </Button>
              </div>
            )}
          </fieldset>
        ))}
        {admin && (
          <div className="work-filters">
            <Field label="New Organisation">
              <input
                value={orgName}
                maxLength={120}
                onChange={(e) => setOrgName(e.target.value)}
              />
            </Field>
            <Button
              disabled={!orgName.trim()}
              onClick={async () => {
                if (await run(() => deskApi.createOrg(orgName))) setOrgName("");
              }}
            >
              Add Organisation
            </Button>
          </div>
        )}
      </Panel>
      <Panel
        title="Customers"
        meta={String(customers.length)}
        action={
          admin && (
            <Button
              onClick={() =>
                setCreating({
                  username: "",
                  displayName: "",
                  email: "",
                  orgId: "",
                  sendSetup: true,
                })
              }
            >
              Add Customer
            </Button>
          )
        }
      >
        <p className="help-text">
          Customer accounts reach only the support portal and their own account.
          Desk administrators see the customers on their own desks' access
          lists, with addresses masked; instance administrators see everyone.
        </p>

        {customers.length === 0 ? (
          <p className="muted">No customers yet.</p>
        ) : (
          <ul className="work-list">
            {customers.map((c) => (
              <li key={c.id}>
                <span>
                  <strong>{c.name}</strong>{" "}
                  <span className="work-muted">
                    {c.email}
                    {c.orgs.length > 0 && " · " + c.orgs.join(", ")}
                  </span>
                </span>
                {admin && (
                  <Button
                    onClick={() =>
                      run(
                        () => deskApi.resendSetup(c.id),
                        `Sent ${c.name} a new set-up link; earlier links stop working.`,
                      )
                    }
                  >
                    Send Set-Up Link
                  </Button>
                )}
              </li>
            ))}
          </ul>
        )}
      </Panel>
      {creating && (
        <Modal title="Add Customer" onClose={() => setCreating(null)}>
          <Field label="Username">
            <input
              value={creating.username}
              maxLength={63}
              onChange={(e) =>
                setCreating({ ...creating, username: e.target.value })
              }
            />
          </Field>
          <Field label="Name">
            <input
              value={creating.displayName}
              maxLength={120}
              onChange={(e) =>
                setCreating({ ...creating, displayName: e.target.value })
              }
            />
          </Field>
          <Field label="Email">
            <input
              type="email"
              value={creating.email}
              maxLength={254}
              onChange={(e) =>
                setCreating({ ...creating, email: e.target.value })
              }
            />
          </Field>
          <Field label="Organisation">
            <select
              value={creating.orgId}
              onChange={(e) =>
                setCreating({ ...creating, orgId: e.target.value })
              }
            >
              <option value="">None</option>
              {orgs?.map((o) => (
                <option key={o.id} value={o.id}>
                  {o.name}
                </option>
              ))}
            </select>
          </Field>
          <label className="check">
            <input
              type="checkbox"
              checked={creating.sendSetup}
              onChange={(e) =>
                setCreating({ ...creating, sendSetup: e.target.checked })
              }
            />
            Email a Link to Choose a Password
          </label>
          <ErrorBox error={error} />
          <div className="work-actions">
            <button type="button" onClick={() => setCreating(null)}>
              Cancel
            </button>
            <Button
              className="primary"
              onClick={async () => {
                if (
                  await run(
                    () => deskApi.createCustomer(creating),
                    "Added the customer.",
                  )
                )
                  setCreating(null);
              }}
            >
              Add Customer
            </Button>
          </div>
        </Modal>
      )}
    </>
  );
}

/** CannedResponses lists and edits the caller's canned responses. */
export function CannedResponses() {
  const [list, setList] = useState<Canned[] | null>(null);
  const [editing, setEditing] = useState<Partial<Canned> | null>(null);
  const [error, setError] = useState("");
  const load = () =>
    deskApi
      .canned()
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, []);
  async function run(f: () => Promise<unknown>) {
    setError("");
    try {
      await f();
      setEditing(null);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel
      title="Canned Responses"
      meta={list ? String(list.length) : undefined}
      action={
        <Button
          onClick={() =>
            setEditing({ name: "", body: "", projectId: "", shared: false })
          }
        >
          Add Response
        </Button>
      }
    >
      <SettingScope
        scope="account"
        detail="and the desks you share a response with"
      />
      <p className="help-text">
        Replies you use often. Shared ones belong to a desk and are offered to
        its agents.
      </p>
      {list && list.length > 0 ? (
        <ul className="work-list">
          {list.map((c) => (
            <li key={c.id}>
              <span>
                <strong>{c.name}</strong> {c.shared && <Badge>Shared</Badge>}
              </span>
              {c.mine && (
                <span className="work-actions">
                  <Button onClick={() => setEditing(c)}>Edit</Button>
                  <Button
                    aria-label={`Remove ${c.name}`}
                    onClick={() => run(() => deskApi.removeCanned(c.id))}
                  >
                    Remove
                  </Button>
                </span>
              )}
            </li>
          ))}
        </ul>
      ) : (
        list && <p className="muted">No canned responses yet.</p>
      )}
      <ErrorBox error={error} />
      {editing && (
        <Modal
          title={editing.id ? "Edit Response" : "Add Response"}
          onClose={() => setEditing(null)}
        >
          <Field label="Name">
            <input
              value={editing.name}
              maxLength={80}
              onChange={(e) => setEditing({ ...editing, name: e.target.value })}
            />
          </Field>
          <Field label="Text">
            <textarea
              className="work-wide"
              value={editing.body}
              maxLength={16384}
              onChange={(e) => setEditing({ ...editing, body: e.target.value })}
            />
          </Field>
          <Field label="Desk" hint="A project key; needed to share it.">
            <input
              value={editing.projectId}
              maxLength={40}
              onChange={(e) =>
                setEditing({ ...editing, projectId: e.target.value.trim() })
              }
            />
          </Field>
          <label className="check">
            <input
              type="checkbox"
              checked={!!editing.shared}
              onChange={(e) =>
                setEditing({ ...editing, shared: e.target.checked })
              }
            />
            Share with the Desk's Agents
          </label>
          <ErrorBox error={error} />
          <div className="work-actions">
            <button type="button" onClick={() => setEditing(null)}>
              Cancel
            </button>
            <Button
              className="primary"
              onClick={() => run(() => deskApi.saveCanned(editing))}
            >
              Save Response
            </Button>
          </div>
        </Modal>
      )}
    </Panel>
  );
}
