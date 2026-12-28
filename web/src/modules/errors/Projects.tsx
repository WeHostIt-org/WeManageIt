// Errors' projects: their settings, keys, setup steps, releases and source
// maps.
import { useState, type FormEvent, type ReactNode } from "react";
import { Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { invalidateCached } from "../../lib/pagecache";
import { confirmAction } from "../../components/ConfirmDialog";
import { serves, useEdition } from "../../lib/edition";
import { ListState } from "../../components/ListState";
import RowMenu from "../../components/RowMenu";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Ago, Panel, bytes } from "../../components/workspace";
import type { Go } from "./Errors";
import {
  address,
  cleared,
  count,
  guides,
  listOf,
  settingsOf,
  type Key,
  type Project,
  type ProjectList,
  type ProjectSettings,
  type Release,
  type Rule,
  type SourceMap,
} from "./model";

/** useRun runs a change and keeps its error to show. */
function useRun() {
  const [error, setError] = useState("");
  const run = async (work: () => Promise<unknown>) => {
    try {
      await work();
      setError("");
    } catch (e) {
      setError(message(e));
    }
  };
  return { error, run };
}

export function Projects({
  list,
  manage,
  go,
  reload,
}: {
  list: ProjectList;
  manage: boolean;
  go: Go;
  reload: () => void;
}) {
  const [editing, setEditing] = useState<Project | null>(null);
  const { error, run } = useRun();
  const remove = async (p: Project) => {
    if (
      !(await confirmAction({
        title: `Remove “${p.name}”?`,
        body: "Its issues, events, releases, source maps and keys are deleted with it. This cannot be undone. Turn it off instead to keep them.",
        confirmLabel: "Remove Project",
        danger: true,
      }))
    )
      return;
    await run(async () => {
      await api("/errors/projects/" + p.id, "DELETE");
      go({ project: "" });
      reload();
    });
  };
  return (
    <>
      <ErrorBox error={error} />
      <TableWrap label="Projects">
        <table>
          <thead>
            <tr>
              <th scope="col">Project</th>
              <th scope="col">Unresolved</th>
              <th scope="col">Events This Month</th>
              <th scope="col">Left Out</th>
              <th scope="col">Refused</th>
              <th scope="col">Last Event</th>
              {manage && (
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              )}
            </tr>
          </thead>
          <tbody>
            {list.projects.map((p) => (
              <tr key={p.id}>
                <th scope="row">
                  {p.name}
                  {!p.enabled && <span className="muted small"> Off</span>}
                </th>
                <td>
                  <button
                    type="button"
                    className="link"
                    onClick={() =>
                      go({
                        ...cleared,
                        project: p.id,
                        tab: "issues",
                        status: "unresolved",
                      })
                    }
                  >
                    {count(p.unresolved)} issues
                    <span className="sr-only"> of {p.name}</span>
                  </button>
                </td>
                <td>{count(p.events)}</td>
                <td>{count(p.filtered)}</td>
                <td>{count(p.refused)}</td>
                <td>{p.lastAt ? <Ago at={p.lastAt} /> : "Never"}</td>
                {manage && (
                  <td>
                    <RowMenu
                      label={`Actions for ${p.name}`}
                      actions={[
                        { label: "Settings", onSelect: () => setEditing(p) },
                        {
                          label: "Setup Steps",
                          onSelect: () => go({ project: p.id, tab: "setup" }),
                        },
                        {
                          label: "Remove Project",
                          danger: true,
                          onSelect: () => remove(p),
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
      {editing && (
        <ProjectForm
          title={`Settings of ${editing.name}`}
          settings={editing}
          tenant={list.tenant}
          onClose={() => setEditing(null)}
          onSave={async (body) => {
            await api("/errors/projects/" + editing.id, "PUT", {
              ...body,
              revision: editing.revision,
            });
            setEditing(null);
            reload();
          }}
        />
      )}
    </>
  );
}

function Check({
  checked,
  onChange,
  children,
}: {
  checked: boolean;
  onChange: (on: boolean) => void;
  children: ReactNode;
}) {
  return (
    <label className="check">
      <input
        type="checkbox"
        checked={checked}
        onChange={(e) => onChange(e.target.checked)}
      />
      {children}
    </label>
  );
}

const ruleFields: [string, string][] = [
  ["type", "Error Type"],
  ["message", "Message"],
  ["file", "File"],
  ["transaction", "Transaction"],
  ["logger", "Logger"],
  ["release", "Release"],
];

export function ProjectForm({
  title,
  settings,
  tenant,
  onClose,
  onSave,
}: {
  title: string;
  settings: ProjectSettings;
  tenant: boolean;
  onClose: () => void;
  onSave: (s: ProjectSettings) => Promise<void>;
}) {
  const [f, setF] = useState(() => settingsOf(settings)),
    [lists, setLists] = useState({
      origins: settings.origins.join("\n"),
      names: settings.privacy.names.join("\n"),
      patterns: settings.privacy.patterns.join("\n"),
      messages: settings.filters.messages.join("\n"),
      releases: settings.filters.releases.join("\n"),
      environments: settings.filters.environments.join("\n"),
    }),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const edition = useEdition();
  const set = (next: Partial<ProjectSettings>) => setF({ ...f, ...next });
  const privacy = (next: Partial<ProjectSettings["privacy"]>) =>
    set({ privacy: { ...f.privacy, ...next } });
  const filters = (next: Partial<ProjectSettings["filters"]>) =>
    set({ filters: { ...f.filters, ...next } });
  const alerts = (next: Partial<ProjectSettings["alerts"]>) =>
    set({ alerts: { ...f.alerts, ...next } });
  const rule = (i: number, next: Partial<Rule>) =>
    set({ rules: f.rules.map((r, n) => (n === i ? { ...r, ...next } : r)) });
  const number = (
    label: string,
    hint: string,
    value: number,
    min: number,
    max: number,
    onChange: (n: number) => void,
  ) => (
    <Field label={label} hint={hint}>
      <input
        type="number"
        required
        min={min}
        max={max}
        value={value}
        onChange={(e) => onChange(Number(e.target.value))}
      />
    </Field>
  );
  const lines = (key: keyof typeof lists, label: string, hint: string) => (
    <Field label={`${label} (Optional)`} hint={hint}>
      <textarea
        rows={2}
        value={lists[key]}
        onChange={(e) => setLists({ ...lists, [key]: e.target.value })}
      />
    </Field>
  );
  return (
    <Modal title={title} onClose={onClose}>
      <form
        onSubmit={async (e: FormEvent) => {
          e.preventDefault();
          setBusy(true);
          try {
            await onSave({
              ...f,
              origins: listOf(lists.origins),
              privacy: {
                ...f.privacy,
                names: listOf(lists.names),
                patterns: listOf(lists.patterns),
              },
              filters: {
                ...f.filters,
                messages: listOf(lists.messages),
                releases: listOf(lists.releases),
                environments: listOf(lists.environments),
              },
            });
          } catch (x) {
            setError(message(x));
            setBusy(false);
          }
        }}
      >
        <Field label="Name" hint="The application's name." required>
          <input
            required
            maxLength={80}
            value={f.name}
            onChange={(e) => set({ name: e.target.value })}
          />
        </Field>
        {lines(
          "origins",
          "Websites",
          "Whose pages may send errors, one a line, such as https://www.example.com or https://*.example.com. Servers and apps need none.",
        )}
        {number(
          "Keep Events For (Days)",
          "1 to 365. Issues not seen for as long are deleted too, unless they are ignored.",
          f.keepDays,
          1,
          365,
          (keepDays) => set({ keepDays }),
        )}
        <Check checked={f.enabled} onChange={(enabled) => set({ enabled })}>
          Take events
        </Check>
        <fieldset>
          <legend>Limits</legend>
          {number(
            "Events a Minute",
            "What is beyond is refused, and the application waits a minute.",
            f.perMinute,
            1,
            10000,
            (perMinute) => set({ perMinute }),
          )}
          {number(
            "Keep This Share of Events (Percent)",
            "100 keeps all. A smaller share suits an application with very many events.",
            f.sample,
            1,
            100,
            (sample) => set({ sample }),
          )}
          <Check checked={f.protect} onChange={(protect) => set({ protect })}>
            Refuse events for the rest of an hour with more than 10 times the
            usual number
          </Check>
        </fieldset>
        <fieldset>
          <legend>Privacy</legend>
          <p className="muted small">
            Passwords, tokens, keys, cookies and card numbers are always removed
            before anything is stored.
          </p>
          <Check
            checked={f.privacy.keepEmails}
            onChange={(keepEmails) => privacy({ keepEmails })}
          >
            Keep email addresses and user names
          </Check>
          <Check
            checked={f.privacy.keepAddresses}
            onChange={(keepAddresses) => privacy({ keepAddresses })}
          >
            Keep IP addresses
          </Check>
          <Check
            checked={f.privacy.keepBodies}
            onChange={(keepBodies) => privacy({ keepBodies })}
          >
            Keep what requests sent
          </Check>
          <Check
            checked={f.privacy.keepVariables}
            onChange={(keepVariables) => privacy({ keepVariables })}
          >
            Keep the variables of stack traces
          </Check>
          {lines(
            "names",
            "More Names to Remove",
            "One a line. The value of any field whose name contains one is removed.",
          )}
          {lines(
            "patterns",
            "More Texts to Remove",
            "Regular expressions, one a line.",
          )}
        </fieldset>
        <fieldset>
          <legend>Leave Out</legend>
          <Check
            checked={f.filters.local}
            onChange={(local) => filters({ local })}
          >
            Pages on a developer&apos;s own machine
          </Check>
          <Check
            checked={f.filters.crawlers}
            onChange={(crawlers) => filters({ crawlers })}
          >
            Crawlers
          </Check>
          <Check
            checked={f.filters.extensions}
            onChange={(extensions) => filters({ extensions })}
          >
            Browser extensions
          </Check>
          {lines(
            "messages",
            "Messages",
            "One a line, where * is anything, such as ResizeObserver*.",
          )}
          {lines("releases", "Releases", "One a line, such as shop@0.*.")}
          {lines("environments", "Environments", "One a line, such as dev*.")}
        </fieldset>
        <fieldset>
          <legend>Grouping Rules</legend>
          <p className="muted small">
            Events that match a rule become one issue, whatever their stack
            trace. In the group, {"{{ default }}"} is the usual grouping. Rules
            apply to new events.
          </p>
          {f.rules.map((r, i) => (
            <div className="er-rule" key={i}>
              <label>
                <span>When</span>
                <select
                  value={r.field}
                  onChange={(e) => rule(i, { field: e.target.value })}
                >
                  {ruleFields.map(([v, label]) => (
                    <option key={v} value={v}>
                      {label}
                    </option>
                  ))}
                </select>
              </label>
              <label>
                <span>Matches</span>
                <input
                  required
                  maxLength={300}
                  value={r.match}
                  onChange={(e) => rule(i, { match: e.target.value })}
                />
              </label>
              <label>
                <span>Group</span>
                <input
                  required
                  maxLength={200}
                  value={r.group}
                  onChange={(e) => rule(i, { group: e.target.value })}
                />
              </label>
              <button
                type="button"
                aria-label={`Remove Rule ${i + 1}`}
                onClick={() =>
                  set({ rules: f.rules.filter((_, n) => n !== i) })
                }
              >
                Remove
              </button>
            </div>
          ))}
          <button
            type="button"
            onClick={() =>
              set({
                rules: [...f.rules, { field: "type", match: "", group: "" }],
              })
            }
          >
            <Plus size={16} aria-hidden="true" />
            Add Rule
          </button>
        </fieldset>
        {!tenant && (
          <fieldset>
            <legend>Alerts</legend>
            <p className="muted small">
              Sent to the Alerters whose rules take the Application Error alert.
            </p>
            <Check
              checked={f.alerts.new}
              onChange={(on) => alerts({ new: on })}
            >
              A new issue
            </Check>
            <Check
              checked={f.alerts.regression}
              onChange={(regression) => alerts({ regression })}
            >
              A resolved or ignored issue is back
            </Check>
            <Check
              checked={f.alerts.spike}
              onChange={(spike) => alerts({ spike })}
            >
              Far more events than usual
            </Check>
            {number(
              "Events of One Issue in an Hour",
              "Alerts when an issue reaches this many. 0 never does.",
              f.alerts.hourly,
              0,
              1000000,
              (hourly) => alerts({ hourly }),
            )}
            <Field label="Alert Level">
              <select
                value={f.alerts.level}
                onChange={(e) => alerts({ level: e.target.value })}
              >
                <option value="info">Info</option>
                <option value="warning">Warning</option>
                <option value="critical">Critical</option>
              </select>
            </Field>
          </fieldset>
        )}
        {!tenant && serves(edition, "stacks") && (
          <DeployFields
            value={f.deploys}
            onChange={(deploys) => set({ deploys })}
          />
        )}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            Save Project
          </button>
        </div>
      </form>
    </Modal>
  );
}

type SavedStack = {
  id: string;
  name: string;
  services?: { name: string }[];
  configuration?: { git?: { repositoryId?: string } | null };
};

// DeployFields choose the Stack that runs the application, whose deploys
// record its releases.
function DeployFields({
  value,
  onChange,
}: {
  value: ProjectSettings["deploys"];
  onChange: (d: ProjectSettings["deploys"]) => void;
}) {
  const stacks = useList<SavedStack[]>("/stacks");
  const set = (next: Partial<typeof value>) => onChange({ ...value, ...next });
  const chosen = stacks.data?.find((s) => s.id === value.stack);
  const services = (chosen?.services ?? []).map((s) => s.name);
  if (value.service && !services.includes(value.service))
    services.push(value.service);
  return (
    <fieldset>
      <legend>Deployments</legend>
      <p className="muted small">
        Each deploy of the Stack records the release, and an issue shows what
        changed there before it began.
      </p>
      <Field
        label="Stack (Optional)"
        hint={
          stacks.error
            ? "Your Stacks could not be loaded."
            : "The Stack that runs this application."
        }
      >
        <select
          value={value.stack}
          onChange={(e) => set({ stack: e.target.value, service: "" })}
        >
          <option value="">None</option>
          {value.stack && !chosen && (
            <option value={value.stack}>The Stack chosen before</option>
          )}
          {stacks.data?.map((s) => (
            <option key={s.id} value={s.id}>
              {s.name}
            </option>
          ))}
        </select>
      </Field>
      {value.stack && (
        <>
          <Field
            label="Version From"
            hint="A service whose image has no tag, or only latest, records no release."
          >
            <select
              value={value.service}
              onChange={(e) => set({ service: e.target.value })}
            >
              <option value="">Git commit</option>
              {services.map((s) => (
                <option key={s} value={s}>
                  Image tag of {s}
                </option>
              ))}
            </select>
          </Field>
          <Field
            label="Text Before It (Optional)"
            hint="So it matches what the application sends, such as shop@."
          >
            <input
              maxLength={100}
              value={value.prefix}
              onChange={(e) => set({ prefix: e.target.value })}
            />
          </Field>
          <Field label="Environment (Optional)" hint="Such as production.">
            <input
              maxLength={64}
              value={value.environment}
              onChange={(e) => set({ environment: e.target.value })}
            />
          </Field>
        </>
      )}
    </fieldset>
  );
}

export function Setup({ project }: { project: Project }) {
  const base = `/errors/projects/${project.id}/keys`;
  const read = useList<Key[]>(base);
  const [guide, setGuide] = useState(guides[0].id),
    [name, setName] = useState<string | null>(null);
  const { error, run } = useRun();
  const g = guides.find((x) => x.id === guide) ?? guides[0];
  const first = read.data?.[0];
  const dsn = first
    ? address(location.origin, project.number, first.key)
    : "https://KEY@wmi.example.com/hooks/errors/" + project.number;
  const add = (
    <button type="button" onClick={() => setName("")}>
      <Plus size={16} aria-hidden="true" />
      Add Key
    </button>
  );
  return (
    <div className="er-stack">
      <ErrorBox error={error} />
      <Panel title={`Send Errors of ${project.name}`}>
        <p>
          Applications use the open source Sentry client libraries, which send
          only to the address you give them. Add the library, then start it with
          this project&apos;s address as early as the application can.
        </p>
        <Field label="Application">
          <select value={guide} onChange={(e) => setGuide(e.target.value)}>
            {guides.map((x) => (
              <option key={x.id} value={x.id}>
                {x.label}
              </option>
            ))}
          </select>
        </Field>
        <pre className="er-code">
          <code>{g.install}</code>
        </pre>
        <pre className="er-code">
          <code>{g.code(dsn)}</code>
        </pre>
        <p className="muted small">
          Give every version its own release, so issues can say where they began
          and ended. A website must also be listed under Websites in the
          project&apos;s settings, and needs {location.origin} in connect-src if
          it has a content security policy.
        </p>
      </Panel>
      <ListState
        read={read}
        loading="Loading keys…"
        empty={
          <Empty title="No Keys" action={add}>
            Without a key no application can send errors to this project.
          </Empty>
        }
      >
        <Panel title="Keys" action={add} flush>
          <TableWrap label="Keys">
            <table>
              <thead>
                <tr>
                  <th scope="col">Name</th>
                  <th scope="col">Address</th>
                  <th scope="col">Added</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {read.data?.map((k) => (
                  <tr key={k.id}>
                    <th scope="row">{k.name}</th>
                    <td>
                      <input
                        readOnly
                        aria-label={`Address with the key ${k.name}`}
                        value={address(location.origin, project.number, k.key)}
                        onFocus={(e) => e.target.select()}
                      />
                    </td>
                    <td>
                      <Ago at={k.createdAt} /> by {k.createdBy}
                    </td>
                    <td>
                      <RowMenu
                        label={`Actions for ${k.name}`}
                        actions={[
                          {
                            label: "Remove Key",
                            danger: true,
                            onSelect: async () => {
                              if (
                                await confirmAction({
                                  title: `Remove the key “${k.name}”?`,
                                  body: "Applications that use it can no longer send errors.",
                                  confirmLabel: "Remove Key",
                                  danger: true,
                                })
                              )
                                await run(async () => {
                                  await api(`${base}/${k.id}`, "DELETE");
                                  void read.reload();
                                });
                            },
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
      <p className="muted small">
        A key only lets an application send errors. It is not a secret: a
        website shows it to its visitors.
      </p>
      {name !== null && (
        <Modal title="Add Key" onClose={() => setName(null)}>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void run(async () => {
                await api(base, "POST", { name });
                setName(null);
                void read.reload();
              });
            }}
          >
            <Field label="Name" hint="What uses the key." required>
              <input
                required
                maxLength={80}
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
            <ErrorBox error={error} />
            <div className="form-actions">
              <button type="button" onClick={() => setName(null)}>
                Cancel
              </button>
              <button type="submit" className="primary">
                Add Key
              </button>
            </div>
          </form>
        </Modal>
      )}
    </div>
  );
}

export function Releases({
  list,
  onChanged,
  project,
  manage,
  go,
}: {
  list: ProjectList;
  onChanged: () => void;
  project: Project;
  manage: boolean;
  go: Go;
}) {
  const base = "/errors/projects/" + project.id;
  const read = useList<Release[]>(base + "/releases");
  const maps = useList<SourceMap[]>(base + "/sourcemaps");
  const [adding, setAdding] = useState(false),
    [uploading, setUploading] = useState(false);
  const { error, run } = useRun();
  const reload = () => {
    onChanged();
    void read.reload();
    void maps.reload();
  };
  const add = manage && (
    <button type="button" onClick={() => setAdding(true)}>
      <Plus size={16} aria-hidden="true" />
      Add Release
    </button>
  );
  const upload = manage && (
    <button type="button" onClick={() => setUploading(true)}>
      <Plus size={16} aria-hidden="true" />
      Upload Source Map
    </button>
  );
  return (
    <div className="er-stack">
      <ErrorBox error={error} />
      <ListState
        read={read}
        loading="Loading releases…"
        empty={
          <Empty title="No Releases Yet" action={add}>
            A release shows here with the first event that names it.
          </Empty>
        }
      >
        <Panel title={`Releases of ${project.name}`} action={add} flush>
          <TableWrap label="Releases">
            <table>
              <thead>
                <tr>
                  <th scope="col">Release</th>
                  <th scope="col">New Issues</th>
                  <th scope="col">Events</th>
                  <th scope="col">First Seen</th>
                  <th scope="col">Deployed</th>
                  <th scope="col">Last Event</th>
                </tr>
              </thead>
              <tbody>
                {read.data?.map((r) => (
                  <tr key={r.id}>
                    <th scope="row">
                      <button
                        type="button"
                        className="link"
                        onClick={() =>
                          go({
                            ...cleared,
                            tab: "issues",
                            project: project.id,
                            release: r.version,
                            status: "all",
                          })
                        }
                      >
                        {r.version}
                      </button>
                      {(r.commit || r.url) && (
                        <span className="small muted">
                          {" "}
                          {r.url ? (
                            <a href={r.url} rel="noreferrer noopener">
                              {r.commit ? r.commit.slice(0, 12) : "Changes"}
                            </a>
                          ) : (
                            r.commit.slice(0, 12)
                          )}
                        </span>
                      )}
                    </th>
                    <td>{count(r.newIssues)}</td>
                    <td>{count(r.events)}</td>
                    <td>{formatDateTime(r.createdAt)}</td>
                    <td>
                      {r.deployedAt ? formatDateTime(r.deployedAt) : "Not said"}
                    </td>
                    <td>{r.lastAt ? <Ago at={r.lastAt} /> : "Never"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </Panel>
      </ListState>
      <ListState
        read={maps}
        loading="Loading source maps…"
        empty={
          <Empty title="No Source Maps" action={upload}>
            With the source map of a built script, its errors show the code as
            you wrote it.
          </Empty>
        }
      >
        <Panel title="Source Maps" action={upload} flush>
          <p className="er-kept muted small">
            {bytes(list.mapsKept)} of {bytes(list.mapStorage)} used by the
            source maps of every project here.
          </p>
          <TableWrap label="Source maps">
            <table>
              <thead>
                <tr>
                  <th scope="col">File</th>
                  <th scope="col">Release</th>
                  <th scope="col">Size</th>
                  <th scope="col">Uploaded</th>
                  {manage && (
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {maps.data?.map((s) => (
                  <tr key={s.id}>
                    <th scope="row" className="er-issue">
                      {s.file}
                    </th>
                    <td>{s.release || "By debug ID"}</td>
                    <td>{bytes(s.size)}</td>
                    <td>
                      <Ago at={s.createdAt} />
                    </td>
                    {manage && (
                      <td>
                        <RowMenu
                          label={`Actions for ${s.file}`}
                          actions={[
                            {
                              label: "Remove Source Map",
                              danger: true,
                              onSelect: async () => {
                                if (
                                  await confirmAction({
                                    title: `Remove the source map of ${s.file}?`,
                                    body: "New errors in this file show the built code.",
                                    confirmLabel: "Remove Source Map",
                                    danger: true,
                                  })
                                )
                                  await run(async () => {
                                    await api(
                                      `${base}/sourcemaps/${s.id}`,
                                      "DELETE",
                                    );
                                    reload();
                                  });
                              },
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
        </Panel>
      </ListState>
      {adding && (
        <ReleaseForm
          onClose={() => setAdding(false)}
          onSave={async (body) => {
            await api(base + "/releases", "POST", body);
            setAdding(false);
            reload();
          }}
        />
      )}
      {uploading && (
        <MapForm
          releases={read.data ?? []}
          onClose={() => setUploading(false)}
          onSave={async (release, path, file) => {
            await api(
              `${base}/sourcemaps?${new URLSearchParams({ release, file: path })}`,
              "POST",
              file,
            );
            setUploading(false);
            reload();
          }}
        />
      )}
    </div>
  );
}

function ReleaseForm({
  onClose,
  onSave,
}: {
  onClose: () => void;
  onSave: (body: object) => Promise<void>;
}) {
  const [f, setF] = useState({
    version: "",
    commit: "",
    url: "",
    environment: "",
    deployed: true,
  });
  const { error, run } = useRun();
  const text = (
    key: "version" | "commit" | "url" | "environment",
    label: string,
    hint: string,
    max: number,
  ) => (
    <Field label={label} hint={hint} required={key === "version"}>
      <input
        required={key === "version"}
        type={key === "url" ? "url" : "text"}
        maxLength={max}
        value={f[key]}
        onChange={(e) => setF({ ...f, [key]: e.target.value })}
      />
    </Field>
  );
  return (
    <Modal title="Add Release" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void run(() => onSave(f));
        }}
      >
        {text(
          "version",
          "Release",
          "As the application names it, such as shop@1.4.0.",
          200,
        )}
        {text("commit", "Commit (Optional)", "What it was built from.", 64)}
        {text("url", "Link (Optional)", "Its changes or release notes.", 500)}
        {text(
          "environment",
          "Environment (Optional)",
          "Where it was deployed, such as production.",
          64,
        )}
        <Check
          checked={f.deployed}
          onChange={(deployed) => setF({ ...f, deployed })}
        >
          It was deployed now
        </Check>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Save Release
          </button>
        </div>
      </form>
    </Modal>
  );
}

function MapForm({
  releases,
  onClose,
  onSave,
}: {
  releases: Release[];
  onClose: () => void;
  onSave: (release: string, path: string, file: File) => Promise<void>;
}) {
  const [release, setRelease] = useState(releases[0]?.version ?? ""),
    [path, setPath] = useState(""),
    [file, setFile] = useState<File | null>(null);
  const { error, run } = useRun();
  return (
    <Modal title="Upload Source Map" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (file) void run(() => onSave(release, path, file));
        }}
      >
        <Field label="Source Map" hint="A .map file up to 16 MiB." required>
          <input
            type="file"
            required
            accept=".map,.json,application/json"
            onChange={(e) => {
              const x = e.target.files?.[0] ?? null;
              setFile(x);
              if (x && !path)
                setPath("/assets/" + x.name.replace(/\.map$/, ""));
            }}
          />
        </Field>
        <Field
          label="Built File"
          hint="Its path on the website, such as /assets/app.js."
          required
        >
          <input
            required
            maxLength={500}
            value={path}
            onChange={(e) => setPath(e.target.value)}
          />
        </Field>
        <Field
          label="Release"
          hint="The release the file belongs to. Leave it empty only for a map with a debug ID."
        >
          <input
            maxLength={200}
            value={release}
            onChange={(e) => setRelease(e.target.value)}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Upload
          </button>
        </div>
      </form>
    </Modal>
  );
}
