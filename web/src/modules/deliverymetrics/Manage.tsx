// Delivery Metrics' services, webhook sources and settings.
import { useState, type FormEvent, type ReactNode } from "react";
import { Pencil, Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { invalidateCached } from "../../lib/pagecache";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import RowMenu from "../../components/RowMenu";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import {
  listOf,
  textOf,
  type Definitions,
  type Service,
  type Settings,
  type Source,
  type SourceSecret,
} from "./model";

const changed = () => invalidateCached("/delivery-metrics");

export function Services({ manage }: { manage: boolean }) {
  const read = useList<Service[]>("/delivery-metrics/services");
  const [editing, setEditing] = useState<Service | null>(null);
  const names = new Map(read.data?.map((s) => [s.id, s.name]));
  return (
    <ListState
      read={read}
      loading="Loading services…"
      empty={
        <Empty title="No Services Yet">
          A service appears with its first deployment.
        </Empty>
      }
    >
      <TableWrap label="Services">
        <table>
          <thead>
            <tr>
              <th scope="col">Service</th>
              <th scope="col">Team</th>
              <th scope="col">Environment</th>
              <th scope="col">Comes From</th>
              <th scope="col">Last Deployment</th>
              {manage && (
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              )}
            </tr>
          </thead>
          <tbody>
            {read.data?.map((s) => (
              <tr key={s.id}>
                <th scope="row">
                  {s.name}
                  {s.mergedInto && (
                    <small>
                      Counted as {names.get(s.mergedInto) ?? "another service"}
                    </small>
                  )}
                </th>
                <td>{s.team || "None"}</td>
                <td>{s.environment || "From each deployment"}</td>
                <td>
                  {{ stack: "Stack", gitops: "GitOps Sync", server: "Server" }[
                    s.origin
                  ] ?? s.origin}
                </td>
                <td>{s.lastAt ? <Ago at={s.lastAt} /> : "None kept"}</td>
                {manage && (
                  <td>
                    <button
                      type="button"
                      aria-label={`Edit ${s.name}`}
                      onClick={() => setEditing(s)}
                    >
                      <Pencil size={16} aria-hidden="true" />
                      Edit
                    </button>
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
      {editing && (
        <ServiceForm
          service={editing}
          all={read.data ?? []}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            changed();
            void read.reload();
          }}
        />
      )}
    </ListState>
  );
}

function ServiceForm({
  service: s,
  all,
  onClose,
  onSaved,
}: {
  service: Service;
  all: Service[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [f, setF] = useState(s),
    [error, setError] = useState("");
  const into = all.filter((x) => x.id !== s.id && !x.mergedInto);
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      await api(`/delivery-metrics/services/${s.id}`, "PUT", {
        name: f.name,
        team: f.team,
        environment: f.environment,
        mergedInto: f.mergedInto,
        revision: s.revision,
      });
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title={`Edit ${s.name}`} onClose={onClose}>
      <form onSubmit={(e) => void save(e)}>
        <Field label="Name" required>
          <input
            required
            maxLength={120}
            value={f.name}
            onChange={(e) => setF({ ...f, name: e.target.value })}
          />
        </Field>
        <Field label="Team (Optional)">
          <input
            maxLength={60}
            value={f.team}
            onChange={(e) => setF({ ...f, team: e.target.value })}
          />
        </Field>
        <Field
          label="Environment (Optional)"
          hint="Replaces the environment its deployments name, such as production or staging."
        >
          <input
            maxLength={60}
            value={f.environment}
            onChange={(e) => setF({ ...f, environment: e.target.value })}
          />
        </Field>
        <Field
          label="Count As"
          hint="Use this when a pipeline and a stack deploy the same thing, so both count as one service."
        >
          <select
            value={f.mergedInto}
            onChange={(e) => setF({ ...f, mergedInto: e.target.value })}
          >
            <option value="">Its Own Service</option>
            {into.map((x) => (
              <option key={x.id} value={x.id}>
                {x.name}
              </option>
            ))}
          </select>
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Save Service
          </button>
        </div>
      </form>
    </Modal>
  );
}

const kindLabels = {
  gitlab: "GitLab",
  github: "GitHub",
  generic: "Any Other Pipeline",
};
const setup: Record<Source["kind"], string> = {
  gitlab:
    "Add a webhook with this address and secret token, and turn on deployment and push events.",
  github:
    "Add a webhook with this address and secret, content type application/json, and the deployment status and push events.",
  generic:
    "Send a POST request with a JSON body to this address after each deployment, with the secret as a bearer token.",
};

export function Sources() {
  const read = useList<Source[]>("/delivery-metrics/sources");
  const [adding, setAdding] = useState(false),
    [removing, setRemoving] = useState<Source | null>(null),
    [secret, setSecret] = useState<
      (SourceSecret & Pick<Source, "kind">) | null
    >(null),
    [error, setError] = useState("");
  const reload = () => {
    changed();
    void read.reload();
  };
  const run = async (work: () => Promise<unknown>) => {
    try {
      await work();
      setError("");
      reload();
    } catch (e) {
      setError(message(e));
    }
  };
  const rotate = async (s: Source) => {
    if (
      await confirmAction({
        title: `Rotate the secret of “${s.name}”?`,
        body: "The old secret stops working at once. The pipeline needs the new one.",
        confirmLabel: "Rotate Secret",
      })
    )
      await run(async () =>
        setSecret({
          ...(await api<SourceSecret>(
            `/delivery-metrics/sources/${s.id}/rotate`,
            "POST",
          )),
          kind: s.kind,
        }),
      );
  };
  const add = (
    <button type="button" className="primary" onClick={() => setAdding(true)}>
      <Plus size={17} aria-hidden="true" />
      New Source
    </button>
  );
  return (
    <>
      <ErrorBox error={error} />
      <ListState
        read={read}
        loading="Loading sources…"
        empty={
          <Empty title="No Webhook Sources Yet" action={add}>
            Deployments made here count on their own. Add a source for pipelines
            that deploy elsewhere.
          </Empty>
        }
      >
        <Panel title="Webhook Sources" action={add} flush>
          <TableWrap label="Webhook sources">
            <table>
              <thead>
                <tr>
                  <th scope="col">Source</th>
                  <th scope="col">State</th>
                  <th scope="col">Last Delivery</th>
                  <th scope="col">Deployments</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {read.data?.map((s) => (
                  <tr key={s.id}>
                    <th scope="row">
                      {s.name}
                      <small>{kindLabels[s.kind]}</small>
                    </th>
                    <td>
                      <Status tone={s.enabled ? "good" : "neutral"}>
                        {s.enabled ? "On" : "Off"}
                      </Status>
                    </td>
                    <td>
                      {s.lastAt ? <Ago at={s.lastAt} /> : "Never"}
                      <small>{s.lastResult}</small>
                    </td>
                    <td>{s.deployments}</td>
                    <td>
                      <RowMenu
                        label={`Actions for ${s.name}`}
                        actions={[
                          {
                            label: s.enabled ? "Turn Off" : "Turn On",
                            onSelect: () =>
                              run(() =>
                                api(
                                  `/delivery-metrics/sources/${s.id}`,
                                  "PUT",
                                  {
                                    name: s.name,
                                    kind: s.kind,
                                    enabled: !s.enabled,
                                    revision: s.revision,
                                  },
                                ),
                              ),
                          },
                          {
                            label: "Rotate Secret",
                            onSelect: () => rotate(s),
                          },
                          {
                            label: "Remove Source",
                            danger: true,
                            onSelect: () => setRemoving(s),
                          },
                        ]}
                      />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </Panel>
      </ListState>
      {adding && (
        <SourceForm
          onClose={() => setAdding(false)}
          onSaved={(s) => {
            setAdding(false);
            setSecret(s);
            reload();
          }}
        />
      )}
      {removing && (
        <RemoveSource
          source={removing}
          onClose={() => setRemoving(null)}
          onRemoved={() => {
            setRemoving(null);
            reload();
          }}
        />
      )}
      {secret && (
        <Modal title="Connect the Pipeline" onClose={() => setSecret(null)}>
          <p>{setup[secret.kind]}</p>
          <Field label="Address">
            <input
              readOnly
              value={location.origin + secret.path}
              onFocus={(e) => e.target.select()}
            />
          </Field>
          <Field label="Secret" hint="Shown once." keepHint>
            <input
              readOnly
              className="dm-secret"
              value={secret.secret}
              onFocus={(e) => e.target.select()}
            />
          </Field>
          <div className="form-actions">
            <button
              type="button"
              className="primary"
              onClick={() => setSecret(null)}
            >
              Done
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}

function RemoveSource({
  source,
  onClose,
  onRemoved,
}: {
  source: Source;
  onClose: () => void;
  onRemoved: () => void;
}) {
  const [what, setWhat] = useState<"keep" | "remove">("keep"),
    [error, setError] = useState("");
  const many = countOf(source.deployments);
  async function remove(e: FormEvent) {
    e.preventDefault();
    try {
      await api(
        `/delivery-metrics/sources/${source.id}?deployments=${what}`,
        "DELETE",
      );
      onRemoved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title={`Remove Source “${source.name}”`} onClose={onClose}>
      <form onSubmit={(e) => void remove(e)}>
        <p>
          It takes no more deliveries, and its secret stops working at once.{" "}
          {many} came from it.
        </p>
        {source.deployments > 0 && (
          <Field
            label="Its Deployments"
            hint={
              what === "keep"
                ? "They stay in every number."
                : `${many} will be deleted for good, and past numbers change.`
            }
            keepHint
          >
            <select
              value={what}
              onChange={(e) => setWhat(e.target.value as "keep" | "remove")}
            >
              <option value="keep">Keep History</option>
              <option value="remove">Remove Its Deployments</option>
            </select>
          </Field>
        )}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="danger">
            {what === "keep"
              ? "Remove Source"
              : "Remove Source and Deployments"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

const countOf = (n: number) =>
  `${n.toLocaleString()} ${n === 1 ? "deployment" : "deployments"}`;
function SourceForm({
  onClose,
  onSaved,
}: {
  onClose: () => void;
  onSaved: (s: SourceSecret & Pick<Source, "kind">) => void;
}) {
  const [name, setName] = useState(""),
    [kind, setKind] = useState<Source["kind"]>("gitlab"),
    [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      const s = await api<SourceSecret>("/delivery-metrics/sources", "POST", {
        name,
        kind,
        enabled: true,
      });
      onSaved({ ...s, kind });
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title="New Webhook Source" onClose={onClose}>
      <form onSubmit={(e) => void save(e)}>
        <Field label="Name" required>
          <input
            required
            maxLength={80}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label="Kind">
          <select
            value={kind}
            onChange={(e) => setKind(e.target.value as Source["kind"])}
          >
            {Object.entries(kindLabels).map(([k, label]) => (
              <option key={k} value={k}>
                {label}
              </option>
            ))}
          </select>
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Create Source
          </button>
        </div>
      </form>
    </Modal>
  );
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

export function SettingsForm({ manage }: { manage: boolean }) {
  const read = useList<Settings>("/delivery-metrics/settings", {
    isEmpty: () => false,
  });
  const [f, setF] = useState<Settings | null>(null),
    // Lists are typed as text, and read when they are saved.
    [lists, setLists] = useState<Record<string, string>>({}),
    [error, setError] = useState(""),
    [notice, setNotice] = useState("");
  const s = f ?? read.data;
  const d = s?.definitions;
  const set = (next: Partial<Definitions>) =>
    setF({ ...s!, definitions: { ...d!, ...next } });
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!s) return;
    setNotice("");
    const { kinds: _, ...rest } = s;
    const definitions = { ...s.definitions };
    for (const [k, v] of Object.entries(lists))
      definitions[k as "production"] = listOf(v);
    try {
      setF(
        await api<Settings>("/delivery-metrics/settings", "PUT", {
          ...rest,
          definitions,
        }),
      );
      setLists({});
      changed();
      setError("");
      setNotice("Settings saved.");
    } catch (err) {
      setError(message(err));
    }
  }
  async function send() {
    setNotice("");
    try {
      await api("/delivery-metrics/report", "POST");
      setError("");
      setNotice("Report sent to the Alerters.");
    } catch (err) {
      setError(message(err));
    }
  }
  const list = (
    label: string,
    key: "production" | "rollbackWords" | "hotfixWords",
    hint: string,
  ) => (
    <Field label={label} hint={hint}>
      <input
        disabled={!manage}
        value={lists[key] ?? textOf(d![key])}
        onChange={(e) => setLists({ ...lists, [key]: e.target.value })}
      />
    </Field>
  );
  const number = (
    label: string,
    value: number,
    min: number,
    max: number,
    hint: string,
    onChange: (n: number) => void,
  ) => (
    <Field label={label} hint={hint}>
      <input
        required
        type="number"
        min={min}
        max={max}
        disabled={!manage}
        value={value}
        onChange={(e) => onChange(Number(e.target.value))}
      />
    </Field>
  );
  const check = (
    label: string,
    checked: boolean,
    onChange: (on: boolean) => void,
  ) => (
    <label className="check">
      <input
        type="checkbox"
        disabled={!manage}
        checked={checked}
        onChange={(e) => onChange(e.target.checked)}
      />
      <span>{label}</span>
    </label>
  );
  const part = (title: string, children: ReactNode) => (
    <Panel title={title}>{children}</Panel>
  );
  return (
    <ListState read={read} loading="Loading settings…" empty={null}>
      {s && d && (
        <form onSubmit={(e) => void save(e)}>
          {part(
            "What Counts as a Deployment",
            <>
              <div className="form-grid">
                {list(
                  "Production Environments",
                  "production",
                  "Names, separated by commas. Only these count until another environment is chosen.",
                )}
                <Field
                  label="Environment Without a Name"
                  hint="Used when a server has no env: tag and a pipeline names no environment."
                >
                  <input
                    disabled={!manage}
                    maxLength={60}
                    value={d.untagged}
                    onChange={(e) => set({ untagged: e.target.value })}
                  />
                </Field>
              </div>
              <fieldset disabled={!manage}>
                <legend>Execution Kinds</legend>
                {s.kinds.map((k) => (
                  <div key={k}>
                    {check(k, d.kinds.includes(k), (on) =>
                      set({
                        kinds: on
                          ? [...d.kinds, k]
                          : d.kinds.filter((x) => x !== k),
                      }),
                    )}
                  </div>
                ))}
              </fieldset>
            </>,
          )}
          {part(
            "What Counts as a Failed Change",
            <>
              {check("A deployment that failed", d.failedDeploys, (on) =>
                set({ failedDeploys: on }),
              )}
              {check("A deployment that was rolled back", d.rollbacks, (on) =>
                set({ rollbacks: on }),
              )}
              {check("A deployment that needed a hotfix", d.hotfixes, (on) =>
                set({ hotfixes: on }),
              )}
              <div className="form-grid">
                {number(
                  "Incident Within (Hours)",
                  d.incidentHours,
                  0,
                  720,
                  "Counts against the last deployment of the same service. 0 turns it off.",
                  (n) => set({ incidentHours: n }),
                )}
                {number(
                  "Unhealthy Stack Within (Minutes)",
                  d.unhealthyMinutes,
                  0,
                  1440,
                  "Counts against the last deployment of the stack. 0 turns it off.",
                  (n) => set({ unhealthyMinutes: n }),
                )}
                {list(
                  "Rollback Words",
                  "rollbackWords",
                  "A deployment whose title has one is a rollback.",
                )}
                {list(
                  "Hotfix Words",
                  "hotfixWords",
                  "A deployment whose title has one is a hotfix.",
                )}
              </div>
            </>,
          )}
          {part(
            "When Service Is Restored",
            <>
              <div className="form-grid">
                <Field label="Incident Is">
                  <select
                    disabled={!manage}
                    value={d.restored}
                    onChange={(e) =>
                      set({
                        restored: e.target.value as Definitions["restored"],
                      })
                    }
                  >
                    <option value="resolved">Resolved</option>
                    <option value="mitigated">Mitigated or Resolved</option>
                  </select>
                </Field>
                <Field label="Least Severe Incident">
                  <select
                    disabled={!manage}
                    value={d.severity}
                    onChange={(e) => set({ severity: Number(e.target.value) })}
                  >
                    {[1, 2, 3, 4].map((n) => (
                      <option key={n} value={n}>
                        Severity {n}
                      </option>
                    ))}
                  </select>
                </Field>
              </div>
              {check(
                "Only incidents counted against a deployment",
                d.onlyAfterDeploy,
                (on) => set({ onlyAfterDeploy: on }),
              )}
            </>,
          )}
          {part(
            "History and Report",
            <>
              <div className="form-grid">
                {number(
                  "Keep Deployments (Days)",
                  s.keepDays,
                  30,
                  3650,
                  "30 to 3650 days.",
                  (n) => setF({ ...s, keepDays: n }),
                )}
                <Field
                  label="Time Zone"
                  hint="Where days, weeks and months begin."
                >
                  <input
                    required
                    maxLength={64}
                    disabled={!manage}
                    value={d.timezone}
                    onChange={(e) => set({ timezone: e.target.value })}
                  />
                </Field>
              </div>
              {check(
                "Send a weekly report to the Alerters",
                s.report.weekly,
                (on) => setF({ ...s, report: { ...s.report, weekly: on } }),
              )}
              {s.report.weekly && (
                <div className="form-grid">
                  <Field label="Day">
                    <select
                      disabled={!manage}
                      value={s.report.day}
                      onChange={(e) =>
                        setF({
                          ...s,
                          report: { ...s.report, day: Number(e.target.value) },
                        })
                      }
                    >
                      {days.map((name, n) => (
                        <option key={name} value={n}>
                          {name}
                        </option>
                      ))}
                    </select>
                  </Field>
                  {number(
                    "Hour",
                    s.report.hour,
                    0,
                    23,
                    "0 to 23, in the time zone above.",
                    (hour) => setF({ ...s, report: { ...s.report, hour } }),
                  )}
                </div>
              )}
            </>,
          )}
          <ErrorBox error={error} />
          {notice && (
            <div className="success" role="status">
              {notice}
            </div>
          )}
          {manage && (
            <div className="form-actions">
              <button type="button" onClick={() => void send()}>
                Send Report Now
              </button>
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
