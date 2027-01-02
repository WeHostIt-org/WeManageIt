// Imports from other trackers, and project and workflow configuration as
// YAML (docs/WORK.md, Imports). An import is read first, then checked
// with a mapping (a dry run that creates nothing), then run in the
// background; its report says what was made and what was left.
import { useEffect, useState } from "react";
import { message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { confirmAction } from "../../components/ConfirmDialog";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { SettingScope } from "../../components/SettingsSection";
import { ReviewDialog } from "../../components/ReviewStep";
import { importReview } from "./importReview";
import {
  boardApi,
  importApi,
  importSourceLabels,
  workApi,
  type Board,
  type ConfigImport,
  type Field as WorkField,
  type ImportCount,
  type ImportJob,
  type ImportMapping,
  type ImportSource,
  type IssueType,
  type Principal,
  type Project,
  type Status,
} from "./model";
import "./work.css";

const stateLabels: Record<ImportJob["state"], string> = {
  fetching: "Reading the Source",
  ready: "Ready",
  running: "Running",
  done: "Done",
  failed: "Stopped",
  cancelled: "Cancelled",
};

const textTypes = ["text", "longtext", "url", "number", "date", "label"];

/** ImportsPanel lists imports and opens one; administrators only. */
export function ImportsPanel({ admin }: { admin: boolean }) {
  const [jobs, setJobs] = useState<ImportJob[] | null>(null);
  const [open, setOpen] = useState("");
  const [adding, setAdding] = useState(false);
  const [error, setError] = useState("");
  const load = () =>
    importApi
      .list()
      .then(setJobs)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    if (admin) void load();
  }, [admin]);
  if (!admin)
    return (
      <Panel title="Imports">
        <p className="work-note">
          Only administrators import from other trackers.
        </p>
      </Panel>
    );
  if (open)
    return (
      <ImportDetail
        id={open}
        onBack={() => {
          setOpen("");
          void load();
        }}
      />
    );
  return (
    <>
      <Panel
        title="Imports"
        action={
          <Button className="primary" onClick={() => setAdding(true)}>
            New Import
          </Button>
        }
      >
        <SettingScope
          scope="workspace"
          detail="in the project each import names"
        />
        <p className="help-text">
          Bring issues from GitLab, Jira, Trello, Linear or GitHub into a
          project. Each import is checked first: the check shows what would be
          made and changes nothing.
        </p>
        <ErrorBox error={error} />
        {!jobs ? (
          !error && <LoadingPlaceholder label="Loading imports" />
        ) : jobs.length === 0 ? (
          <p className="work-note">No imports yet.</p>
        ) : (
          <TableWrap label="Imports">
            <table>
              <thead>
                <tr>
                  <th>Import</th>
                  <th>Project</th>
                  <th>Source</th>
                  <th>State</th>
                  <th>Issues</th>
                  <th>Started</th>
                </tr>
              </thead>
              <tbody>
                {jobs.map((j) => (
                  <tr key={j.id}>
                    <td>
                      <button
                        type="button"
                        className="work-link-button"
                        onClick={() => setOpen(j.id)}
                      >
                        {j.name || importSourceLabels[j.source]}
                      </button>
                    </td>
                    <td>{j.projectKey}</td>
                    <td>{importSourceLabels[j.source]}</td>
                    <td>{stateLabels[j.state]}</td>
                    <td>
                      {j.state === "done"
                        ? j.report.created
                        : `${j.done} of ${j.total}`}
                    </td>
                    <td>{formatDateTime(j.createdAt)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </Panel>
      <ConfigPanel />
      {adding && (
        <NewImport
          onClose={() => setAdding(false)}
          onMade={(j) => {
            setAdding(false);
            setOpen(j.id);
          }}
        />
      )}
    </>
  );
}

function NewImport({
  onClose,
  onMade,
}: {
  onClose: () => void;
  onMade: (j: ImportJob) => void;
}) {
  const [source, setSource] = useState<ImportSource>("gitlab");
  const [projects, setProjects] = useState<Project[]>([]);
  const [project, setProject] = useState("");
  const [file, setFile] = useState<File | null>(null);
  const [base, setBase] = useState("");
  const [path, setPath] = useState("");
  const [token, setToken] = useState("");
  const [email, setEmail] = useState("");
  const site = source === "gitlab" || source === "jira";
  const [allowPrivate, setAllowPrivate] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    workApi
      .projects()
      .then((list) => {
        setProjects(list);
        if (list[0]) setProject(list[0].key);
      })
      .catch((e) => setError(message(e)));
  }, []);
  const ready =
    project && (site ? base.trim() && path.trim() && token.trim() : file);
  return (
    <Modal title="New Import" onClose={onClose}>
      <div className="work-form">
        <Field label="From">
          <select
            value={source}
            onChange={(e) => {
              setSource(e.target.value as ImportSource);
              setBase("");
              setPath("");
              setToken("");
            }}
          >
            {(Object.keys(importSourceLabels) as ImportSource[]).map((s) => (
              <option key={s} value={s}>
                {importSourceLabels[s]}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Into Project" hint="Issues are added to this project.">
          <select value={project} onChange={(e) => setProject(e.target.value)}>
            {projects.map((p) => (
              <option key={p.key} value={p.key}>
                {p.name} ({p.key})
              </option>
            ))}
          </select>
        </Field>
      </div>
      {site ? (
        <div className="work-form">
          <Field
            label={source === "jira" ? "Jira Address" : "GitLab Address"}
            hint={`Such as https://${source}.example.com`}
          >
            <input
              value={base}
              maxLength={500}
              spellCheck={false}
              onChange={(e) => setBase(e.target.value)}
            />
          </Field>
          <Field
            label={source === "jira" ? "Project Key" : "Project Path"}
            hint={source === "jira" ? "Such as OPS" : "Such as group/project"}
          >
            <input
              value={path}
              maxLength={300}
              spellCheck={false}
              onChange={(e) => setPath(e.target.value)}
            />
          </Field>
          {source === "jira" && (
            <Field
              label="Email"
              hint="The address the API token belongs to, on Jira Cloud. Leave it empty for a personal access token on your own server."
            >
              <input
                type="email"
                autoComplete="off"
                value={email}
                maxLength={254}
                onChange={(e) => setEmail(e.target.value)}
              />
            </Field>
          )}
          <Field
            label="Access Token"
            hint={
              source === "jira"
                ? "It is kept sealed until the import is done, then dropped."
                : "A token with read_api. It is kept sealed until the import is done, then dropped."
            }
          >
            <input
              type="password"
              autoComplete="off"
              value={token}
              maxLength={500}
              onChange={(e) => setToken(e.target.value)}
            />
          </Field>
          <label className="check">
            <input
              type="checkbox"
              checked={allowPrivate}
              onChange={(e) => setAllowPrivate(e.target.checked)}
            />
            Allow a Private Address
          </label>
          <p className="help-text">
            Tick this only for a server on your own network (such as 10.x or
            192.168.x). Core&apos;s own and loopback addresses are always
            refused. The choice is recorded in the audit log.
          </p>
        </div>
      ) : (
        <Field label="Export File" hint="At most 64 MB.">
          <input
            type="file"
            accept=".csv,.json,.xml"
            onChange={(e) => setFile(e.target.files?.[0] ?? null)}
          />
        </Field>
      )}
      <ErrorBox error={error} />
      <div className="work-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button
          className="primary"
          disabled={!ready}
          onClick={async () => {
            setError("");
            try {
              onMade(
                source === "gitlab"
                  ? await importApi.gitlab(
                      project,
                      base,
                      path,
                      token,
                      allowPrivate,
                    )
                  : source === "jira"
                    ? await importApi.jira({
                        projectId: project,
                        baseUrl: base,
                        key: path,
                        email,
                        token,
                        allowPrivate,
                      })
                    : await importApi.upload(source, project, file as File),
              );
            } catch (e) {
              setError(message(e));
            }
          }}
        >
          Read the Source
        </Button>
      </div>
    </Modal>
  );
}

/** ImportDetail maps an import's people, statuses, types and fields,
 * checks it, runs it and shows its report. */
function ImportDetail({ id, onBack }: { id: string; onBack: () => void }) {
  const [job, setJob] = useState<ImportJob | null>(null);
  const [mapping, setMapping] = useState<ImportMapping | null>(null);
  const [people, setPeople] = useState<Principal[]>([]);
  const [statuses, setStatuses] = useState<Status[]>([]);
  const [types, setTypes] = useState<IssueType[]>([]);
  const [fields, setFields] = useState<WorkField[]>([]);
  const [boards, setBoards] = useState<Board[]>([]);
  const [error, setError] = useState("");
  const [said, setSaid] = useState("");
  const [reviewing, setReviewing] = useState(false);
  const take = (j: ImportJob) => {
    setJob(j);
    setMapping((m) => m ?? j.mapping);
  };
  useEffect(() => {
    importApi
      .get(id)
      .then(take)
      .catch((e) => setError(message(e)));
    Promise.all([
      workApi.principals(),
      workApi.statuses(),
      workApi.types(),
      workApi.fields(),
    ])
      .then(([p, s, t, f]) => {
        setPeople(p.people);
        setStatuses(s.filter((x) => !x.archived));
        setTypes(t);
        setFields(f.filter((x) => textTypes.includes(x.type)));
      })
      .catch((e) => setError(message(e)));
  }, [id]);
  useEffect(() => {
    if (job?.projectKey)
      boardApi
        .list(job.projectKey)
        .then((b) => setBoards(b.filter((x) => x.kind === "scrum")))
        .catch(() => {});
  }, [job?.projectKey]);
  // While the source is read or the import runs, look again every few
  // seconds.
  useEffect(() => {
    if (job?.state !== "fetching" && job?.state !== "running") return;
    const t = setTimeout(
      () =>
        importApi
          .get(id)
          .then((j) => {
            setJob(j);
            if (job.state === "fetching") setMapping(j.mapping);
          })
          .catch((e) => setError(message(e))),
      2500,
    );
    return () => clearTimeout(t);
  }, [job]);
  if (!job || !mapping)
    return (
      <Panel title="Import">
        <ErrorBox error={error} />
        {!error && <LoadingPlaceholder label="Loading the import" />}
      </Panel>
    );
  const r = job.report;
  const editable = job.state === "ready" || job.state === "failed";
  const set = (
    kind: "users" | "statuses" | "types" | "fields",
    ref: string,
    to: string,
  ) =>
    setMapping({ ...mapping, [kind]: { ...(mapping[kind] ?? {}), [ref]: to } });
  const value = (
    kind: "users" | "statuses" | "types" | "fields",
    c: ImportCount,
  ) => mapping[kind]?.[c.ref] ?? c.mappedTo;
  async function check() {
    setError("");
    setSaid("");
    try {
      const j = await importApi.check(id, mapping as ImportMapping);
      setJob(j);
      setMapping(j.mapping);
      setSaid("Checked. Nothing was created; review the report below.");
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel
      title={job.name || importSourceLabels[job.source]}
      meta={`${importSourceLabels[job.source]} into ${job.projectKey}: ${stateLabels[job.state]}`}
      action={
        <div className="work-actions">
          <button type="button" onClick={onBack}>
            All Imports
          </button>
          {job.state !== "cancelled" && (
            <Button
              onClick={async () => {
                if (
                  !(await confirmAction({
                    title: "Close This Import?",
                    body:
                      job.state === "done"
                        ? "Its stored copy of the source is dropped. The issues it made stay."
                        : job.state === "running"
                          ? "The import stops after the issue it is making. Issues already made stay; the stored copy of the source is dropped."
                          : "It is cancelled and its stored copy of the source is dropped. Nothing is imported.",
                    confirmLabel:
                      job.state === "running" ? "Stop Import" : "Close Import",
                  }))
                )
                  return;
                try {
                  take(await importApi.close(id));
                } catch (e) {
                  setError(message(e));
                }
              }}
            >
              {job.state === "running" ? "Stop Import" : "Close Import"}
            </Button>
          )}
        </div>
      }
    >
      {reviewing && (
        <ReviewDialog
          title={`Import into ${job.projectKey}`}
          confirmLabel="Run Import"
          // The last check worked this out on Core, with this mapping.
          load={() => Promise.resolve(importReview(job, mapping))}
          onConfirm={async () => {
            take(await importApi.run(id));
            setReviewing(false);
          }}
          onClose={() => setReviewing(false)}
        />
      )}
      <ErrorBox error={error} />
      {said && <p role="status">{said}</p>}
      {job.message && <p className="warn">{job.message}</p>}
      {job.state === "fetching" && (
        <LoadingPlaceholder
          label={`Reading the source: ${job.total} items so far`}
        />
      )}
      {job.state === "running" && (
        <p role="status">
          Importing: {job.done} of {job.total} issues.
        </p>
      )}
      {r.issues > 0 && (
        <dl className="work-stats">
          {(
            [
              ["Items", r.issues],
              ["Comments", r.comments],
              ["Attachments", r.attachments],
              ["Milestones", r.milestones],
              ...(job.state === "done"
                ? [
                    ["Created", r.created],
                    ["Already Imported", r.skipped],
                    ["Files Copied", r.copied],
                  ]
                : []),
            ] as [string, number][]
          ).map(([label, n]) => (
            <div key={label}>
              <dt>{label}</dt>
              <dd>{n}</dd>
            </div>
          ))}
        </dl>
      )}
      {editable && (
        <>
          <p className="help-text">
            Choose what the source&apos;s people, statuses, types and fields
            become, then check. People left unmatched keep their name in the
            issue&apos;s text. Imported comments are internal and carry your
            name with the source author&apos;s.
          </p>
          {!!r.existing && (
            <div className="work-import-again">
              <p className="warn">
                <strong>
                  {r.existing === 1
                    ? "1 of these issues is already in Work."
                    : `${r.existing} of these issues are already in Work.`}
                </strong>{" "}
                An earlier import made {r.existing === 1 ? "it" : "them"} in{" "}
                {(r.existingIn ?? []).join(", ")}.
              </p>
              <fieldset className="work-dup-options">
                <legend>Issues Already in Work</legend>
                <label className="work-dup-option">
                  <input
                    type="radio"
                    name="import-again"
                    checked={!mapping.again}
                    onChange={() => setMapping({ ...mapping, again: false })}
                  />
                  <span>
                    <strong>Skip Them</strong>
                    {r.issues > r.existing
                      ? `Only the other ${r.issues - r.existing} are made.`
                      : "Nothing new is made."}{" "}
                    What is in Work stays as it is.
                  </span>
                </label>
                <label className="work-dup-option">
                  <input
                    type="radio"
                    name="import-again"
                    checked={!!mapping.again}
                    onChange={() => setMapping({ ...mapping, again: true })}
                  />
                  <span>
                    <strong>Import Them Again</strong>
                    Makes a second copy of each.
                  </span>
                </label>
              </fieldset>
            </div>
          )}
          <fieldset className="work-fieldset work-form">
            <legend>Options</legend>
            <Field label="Milestones Become">
              <select
                value={mapping.milestones || "version"}
                onChange={(e) =>
                  setMapping({
                    ...mapping,
                    milestones: e.target.value as ImportMapping["milestones"],
                  })
                }
              >
                <option value="version">Versions</option>
                <option value="sprint">Sprints</option>
                <option value="label">Labels</option>
                <option value="ignore">Nothing</option>
              </select>
            </Field>
            {mapping.milestones === "sprint" && (
              <Field label="Scrum Board">
                <select
                  value={mapping.boardId}
                  onChange={(e) =>
                    setMapping({ ...mapping, boardId: e.target.value })
                  }
                >
                  <option value="">Choose a board</option>
                  {boards.map((b) => (
                    <option key={b.id} value={b.id}>
                      {b.name}
                    </option>
                  ))}
                </select>
              </Field>
            )}
            <label className="check">
              <input
                type="checkbox"
                checked={mapping.keepNumbers}
                onChange={(e) =>
                  setMapping({ ...mapping, keepNumbers: e.target.checked })
                }
              />
              Keep the Source&apos;s Numbers
            </label>
            {(job.source === "gitlab" || job.source === "jira") && (
              <label className="check">
                <input
                  type="checkbox"
                  checked={mapping.attachments}
                  onChange={(e) =>
                    setMapping({ ...mapping, attachments: e.target.checked })
                  }
                />
                Copy Attachments
              </label>
            )}
          </fieldset>
          {(r.users ?? []).some(
            (c) => c.suggested && !mapping.users?.[c.ref],
          ) && (
            <div className="work-actions">
              <Button
                onClick={() => {
                  const users = { ...(mapping.users ?? {}) };
                  for (const c of r.users ?? [])
                    if (c.suggested && !users[c.ref])
                      users[c.ref] = c.suggested;
                  setMapping({ ...mapping, users });
                }}
              >
                Use Suggestions
              </Button>
              <span className="work-note">
                People here with the same email as in the source. Check each
                before you run the import.
              </span>
            </div>
          )}
          <MapTable
            title="People"
            rows={r.users}
            empty="Check the import to list the source's people."
            value={(c) => value("users", c)}
            onChange={(c, to) => set("users", c.ref, to)}
            options={[
              { value: "", label: "Nobody (keep the name in text)" },
              ...people.map((p) => ({ value: p.id, label: p.name })),
            ]}
          />
          <MapTable
            title="Statuses"
            rows={r.statuses}
            value={(c) => value("statuses", c)}
            onChange={(c, to) => set("statuses", c.ref, to)}
            options={[
              { value: "", label: "The workflow's first status" },
              ...statuses.map((s) => ({ value: s.id, label: s.name })),
            ]}
          />
          <MapTable
            title="Issue Types"
            rows={r.types}
            value={(c) => value("types", c)}
            onChange={(c, to) => set("types", c.ref, to)}
            options={types.map((t) => ({ value: t.id, label: t.name }))}
          />
          <MapTable
            title="Fields"
            rows={r.fields}
            value={(c) => value("fields", c)}
            onChange={(c, to) => set("fields", c.ref, to)}
            options={[
              { value: "description", label: "Add to the Description" },
              { value: "", label: "Leave Out" },
              ...fields.map((f) => ({ value: f.id, label: f.name })),
            ]}
          />
          <div className="work-actions">
            <Button onClick={check}>Check Import</Button>
            <button
              type="button"
              className="primary"
              disabled={!job.checked}
              onClick={() => setReviewing(true)}
            >
              Review Import
            </button>
          </div>
          {!job.checked && (
            <p className="work-note">Check the import before you run it.</p>
          )}
        </>
      )}
      {(r.sample ?? []).length > 0 && (
        <>
          <h3>Sample</h3>
          <TableWrap label="Sample of the imported issues">
            <table>
              <thead>
                <tr>
                  <th>Source</th>
                  <th>Becomes</th>
                  <th>Type</th>
                  <th>Status</th>
                  <th>Summary</th>
                </tr>
              </thead>
              <tbody>
                {(r.sample ?? []).map((x) => (
                  <tr key={x.ref}>
                    <td>{x.ref}</td>
                    <td>{x.key}</td>
                    <td>{x.type}</td>
                    <td>{x.status}</td>
                    <td>{x.summary}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </>
      )}
      {(r.problems ?? []).length > 0 && (
        <>
          <h3>Problems</h3>
          <ul className="work-list">
            {(r.problems ?? []).map((p, i) => (
              <li key={i} className="warn">
                {p}
              </li>
            ))}
          </ul>
        </>
      )}
      {job.state === "done" && (
        <p className="work-note">
          Old issue addresses and keys lead to the new issues through{" "}
          <code>/api/work/imports/resolve?go=1&amp;from=</code> followed by the
          old address.
        </p>
      )}
    </Panel>
  );
}

function MapTable({
  title,
  rows,
  value,
  onChange,
  options,
  empty,
}: {
  title: string;
  rows: ImportCount[] | null;
  value: (c: ImportCount) => string;
  onChange: (c: ImportCount, to: string) => void;
  options: { value: string; label: string }[];
  empty?: string;
}) {
  if (!rows || rows.length === 0)
    return empty ? <p className="work-note">{empty}</p> : null;
  return (
    <>
      <h3>{title}</h3>
      <TableWrap label={title}>
        <table>
          <thead>
            <tr>
              <th>In the Source</th>
              <th>Items</th>
              <th>Becomes</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((c) => (
              <tr key={c.ref}>
                <td>
                  {c.name || c.ref}
                  {c.email && <span className="work-muted"> {c.email}</span>}
                  {c.suggestedName && value(c) !== c.suggested && (
                    <span className="work-muted">
                      {" "}
                      Suggested: {c.suggestedName}
                    </span>
                  )}
                </td>
                <td>{c.count}</td>
                <td>
                  <select
                    aria-label={`${title}: ${c.name || c.ref}`}
                    value={value(c)}
                    onChange={(e) => onChange(c, e.target.value)}
                  >
                    {options.map((o) => (
                      <option key={o.value} value={o.value}>
                        {o.label}
                      </option>
                    ))}
                  </select>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </>
  );
}

/** ConfigPanel makes projects and workflows from YAML files exported
 * here or shared as templates. */
function ConfigPanel() {
  const [kind, setKind] = useState<"project" | "workflow">("project");
  const [file, setFile] = useState<File | null>(null);
  const [key, setKey] = useState("");
  const [name, setName] = useState("");
  const [result, setResult] = useState<ConfigImport | null>(null);
  const [error, setError] = useState("");
  async function go(check: boolean) {
    if (!file) return;
    setError("");
    setResult(null);
    try {
      setResult(
        kind === "project"
          ? await importApi.importProject(
              file,
              key.trim().toUpperCase(),
              name.trim(),
              check,
            )
          : await importApi.importWorkflow(file, check),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="Projects and Workflows From YAML">
      <SettingScope scope="workspace" detail="in the projects the file names" />
      <p className="help-text">
        A project&apos;s configuration (a project&apos;s Settings, Export
        Configuration) or a workflow (Workflows, Download YAML) can be shared as
        a template and made again here or on another instance. Statuses, issue
        types and link types are matched by name.
      </p>
      <div className="work-form">
        <Field label="Make">
          <select
            value={kind}
            onChange={(e) => setKind(e.target.value as "project" | "workflow")}
          >
            <option value="project">A Project</option>
            <option value="workflow">A Workflow</option>
          </select>
        </Field>
        <Field label="YAML File" hint="At most 1 MB.">
          <input
            type="file"
            accept=".yaml,.yml,.json"
            onChange={(e) => setFile(e.target.files?.[0] ?? null)}
          />
        </Field>
        {kind === "project" && (
          <>
            <Field label="Project Key" hint="Empty uses the file's key.">
              <input
                value={key}
                maxLength={10}
                onChange={(e) => setKey(e.target.value)}
              />
            </Field>
            <Field label="Project Name" hint="Empty uses the file's name.">
              <input
                value={name}
                maxLength={80}
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
          </>
        )}
      </div>
      <ErrorBox error={error} />
      <div className="work-actions">
        <Button disabled={!file} onClick={() => go(true)}>
          Check File
        </Button>
        <Button className="primary" disabled={!file} onClick={() => go(false)}>
          {kind === "project" ? "Make Project" : "Make Workflow"}
        </Button>
      </div>
      {result && (
        <div role="status">
          <p>
            {result.check ? "The file can be used. " : "Done. "}
            {result.project &&
              (result.check
                ? `It would make project ${result.project}. `
                : `Project ${result.project} was made. `)}
            {result.workflows.length > 0 &&
              `${result.check ? "New" : "Made"} workflows: ${result.workflows.join(", ")}. `}
            {result.reused.length > 0 &&
              `Existing workflows used: ${result.reused.join(", ")}.`}
          </p>
          {result.notes.length > 0 && (
            <ul className="work-list">
              {result.notes.map((n, i) => (
                <li key={i} className="warn">
                  {n}
                </li>
              ))}
            </ul>
          )}
          {kind === "workflow" && !result.check && (
            <p className="work-note">
              The workflow is a draft: review and publish it under Workflows.
            </p>
          )}
        </div>
      )}
    </Panel>
  );
}
