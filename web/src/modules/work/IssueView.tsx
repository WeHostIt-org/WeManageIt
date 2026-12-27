import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { api, message } from "../../lib/api";
import { mayHoldText } from "../../lib/secret-check";
import { formatDateTime } from "../../lib/datetime";
import ActionGroup from "../../components/ActionGroup";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import {
  Ago,
  Breadcrumbs,
  bytes,
  Facts,
  Panel,
  Tabs,
} from "../../components/workspace";
import { DocsMarkdown } from "../docs/render";
import { IssuePanels } from "../marketplace/Contributions";
import { AIHelpers, draftText } from "./AIHelpers";

// The Start Run dialog of Runbooks, loaded when someone starts a run.
const StartRun = lazy(() =>
  import("../runbooks/Panels").then((m) => ({ default: m.StartRun })),
);
import {
  boardApi,
  can,
  deskApi,
  duration,
  emojiNames,
  emojis,
  issueHash,
  branchName,
  openIssue,
  parseDuration,
  offered,
  priorities,
  priorityLabels,
  resolutionLabels,
  resolutions,
  sizeLabels,
  systemFieldLabels,
  workApi,
  type AvailableTransition,
  type Principal,
  type Transitions,
  type Attachment,
  type Change,
  type Comment,
  type CommentLimit,
  type Field as WorkField,
  type Infrastructure,
  type Issue,
  type IssueType,
  type Link,
  type LinkType,
  type Project,
  type Ref,
  type Status,
  type Worklog,
} from "./model";
import { allIssuesHash, workHash } from "../../lib/workroute";
import { CreateIssue } from "./Issues";
import { CannedPicker, RequestPanel } from "./ServiceDesk";
import { AssignIssue, CloneIssue, FlagIssue, MoveIssue } from "./Lifecycle";
import { useShortcuts } from "./shortcuts";
import { RichText } from "./RichText";
import { attachedImage, issueView } from "./markdownEdit";
import { SecurityField } from "./Security";
import {
  LabelPicker,
  ParentPicker,
  PickMany,
  SprintPicker,
  useParts,
  type ProjectParts,
} from "./FieldPickers";
import { joinable, named, parentTypes } from "./issueFields";
import { usePreferences } from "./store";
import { ChangeReviewPanel } from "./ChangeReview";
import { MajorIncidentPanel } from "./MajorIncident";
import {
  CustomInput,
  customText,
  IssueKey,
  StatusBadge,
  usePeople,
} from "./ui";
import "./work.css";

const enc = encodeURIComponent;

/** attachImage attaches an image to an issue, for its text to show. One for
 * a comment is seen by nobody else until the comment is saved, and then by
 * the people who may read the comment. */
async function attachImage(issue: Issue, file: File, comment = false) {
  const a = await api<Attachment>(
    `/work/issues/${enc(issue.key)}/attachments?name=${enc(file.name || "image.png")}${comment ? "&draft=true" : ""}`,
    "POST",
    file,
  );
  return attachedImage(a.id, a.name);
}

/** PaneTitle is an issue's heading beside a list. */
function PaneTitle({
  eyebrow,
  title,
  description,
  action,
}: Parameters<typeof SectionTitle>[0]) {
  const key = eyebrow.split(" · ").pop() ?? "";
  return (
    <div className="work-pane-title">
      <p className="work-muted">
        <a className="work-key" href={issueHash(key)}>
          {key}
        </a>{" "}
        {description}
      </p>
      <h3>{title}</h3>
      {action}
    </div>
  );
}

/** IssueView shows one issue: its fields, description, comments, history,
 * work log, links, files and the infrastructure it names. */
export default function IssueView({
  issueKey,
  pane,
  onChanged,
}: {
  issueKey: string;
  /** pane shows the issue beside a list, under the page's own title. */
  pane?: boolean;
  /** onChanged says the open issue has a new revision. */
  onChanged?: () => void;
}) {
  usePreferences(); // the working day durations are written in
  const [issue, setIssue] = useState<Issue | null>(null);
  const [error, setError] = useState("");
  const [notFound, setNotFound] = useState(false);
  const [statuses, setStatuses] = useState<Status[]>([]);
  const [fields, setFields] = useState<WorkField[]>([]);
  const [types, setTypes] = useState<IssueType[]>([]);
  const [project, setProject] = useState<Project | null>(null);
  const [editing, setEditing] = useState(false);
  const [child, setChild] = useState(false);
  const [dialog, setDialog] = useState<
    "" | "assign" | "clone" | "move" | "flag"
  >("");
  const [tab, setTab] = useState("comments");
  const live = !!issue && !issue.archived && !issue.deletedAt;
  useShortcuts({
    a: live && can(issue, "assign") ? () => setDialog("assign") : undefined,
    e: live && can(issue, "edit") ? () => setEditing(true) : undefined,
    m:
      live && can(issue, "comment")
        ? () => {
            setTab("comments");
            // The box is there once the tab is.
            setTimeout(() =>
              document
                .querySelector<HTMLElement>(".work-new-comment textarea")
                ?.focus(),
            );
          }
        : undefined,
    ".": () =>
      document
        .querySelector<HTMLElement>(
          '.work-issue-actions [aria-haspopup="menu"]',
        )
        ?.click(),
  });
  // draft is an AI reply draft for the comment box, with a counter so the
  // same text can be placed twice.
  const [draft, setDraft] = useState<{ text: string; n: number } | null>(null);
  const path = "/work/issues/" + enc(issueKey);
  const load = () =>
    api<Issue>(path)
      .then((i) => {
        setIssue(i);
        setNotFound(false);
        // A key the issue had in another project opens it under its new one.
        if (i.key !== issueKey.toUpperCase())
          location.replace(issueHash(i.key));
      })
      .catch((e) => {
        if ((e as { status?: number })?.status === 404) setNotFound(true);
        else setError(message(e));
      });
  useEffect(() => {
    setIssue(null);
    void load();
  }, [issueKey]);
  useEffect(() => {
    workApi
      .statuses()
      .then(setStatuses)
      .catch(() => {});
    workApi
      .fields()
      .then(setFields)
      .catch(() => {});
    workApi
      .types()
      .then(setTypes)
      .catch(() => {});
  }, []);
  useEffect(() => {
    if (!issue) return;
    api<Project>("/work/projects/" + enc(issue.projectKey))
      .then(setProject)
      .catch(() => {});
  }, [issue?.projectKey]);
  const people = usePeople(issue?.projectKey ?? "");
  const parts = useParts(issue?.projectKey ?? "");
  const seen = useRef({ id: "", revision: 0 });
  useEffect(() => {
    if (!issue) return;
    if (seen.current.id === issue.id && seen.current.revision < issue.revision)
      onChanged?.();
    seen.current = { id: issue.id, revision: issue.revision };
  }, [issue?.id, issue?.revision]);
  async function act(run: () => Promise<unknown>) {
    setError("");
    try {
      await run();
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  const crumbs = [
    { label: "Projects", href: "#Work projects" },
    ...(issue
      ? [
          {
            label: project?.name ?? issue.projectKey,
            href: workHash(issue.projectKey, "list"),
          },
        ]
      : []),
    { label: issueKey },
  ];
  if (notFound)
    return (
      <div className="work-page">
        {!pane && <Breadcrumbs items={crumbs} />}
        <Empty
          title="Issue Not Found"
          action={
            <a className="button" href={allIssuesHash()}>
              All Issues
            </a>
          }
        >
          There is no issue {issueKey} that you may see.
        </Empty>
      </div>
    );
  if (!issue)
    return (
      <div className="work-page">
        {!pane && <Breadcrumbs items={crumbs} />}
        <ErrorBox error={error} />
        {!error && <LoadingPlaceholder label="Loading the issue" />}
      </div>
    );
  const writable = !issue.archived && !issue.deletedAt;
  const visibleFields = fields.filter(
    (f) => issue.fields && issue.fields[f.id] !== undefined,
  );
  const level = types.find((t) => t.id === issue.typeId)?.level ?? 0;
  const Title = pane ? PaneTitle : SectionTitle;
  return (
    <div className="work-page">
      {!pane && <Breadcrumbs items={crumbs} />}
      <Title
        helpDoc="work"
        eyebrow={`${issue.typeName.toUpperCase()} · ${issue.key}`}
        title={issue.summary}
        keepDescription
        description={`Reported by ${issue.reporterName || "someone"}, updated ${formatDateTime(issue.updatedAt)}`}
        action={
          <div className="work-actions work-issue-actions">
            {writable && can(issue, "transition") && (
              <Transition
                issue={issue}
                fields={fields}
                people={people}
                onDone={() => void load()}
                onError={setError}
              />
            )}
            <ActionGroup
              target={issue.key}
              variant="header"
              main={[
                ...(issue.deletedAt && can(issue, "delete")
                  ? [
                      {
                        label: "Restore",
                        onSelect: () =>
                          act(() => api(path + "/restore", "POST")),
                      },
                    ]
                  : issue.archivedAt && can(issue, "delete")
                    ? [
                        {
                          label: "Bring Back",
                          onSelect: () =>
                            act(() => api(path + "/archive", "DELETE")),
                        },
                      ]
                    : []),
                ...(writable && can(issue, "edit")
                  ? [{ label: "Edit", onSelect: () => setEditing(true) }]
                  : []),
                {
                  label: issue.watching ? "Stop Watching" : "Watch",
                  onSelect: () =>
                    act(() =>
                      api(
                        path + "/watchers",
                        issue.watching ? "DELETE" : "POST",
                      ),
                    ),
                },
              ]}
              more={[
                ...(writable
                  ? [
                      {
                        label: `${issue.voted ? "Take Back Vote" : "Vote"} (${issue.votes})`,
                        onSelect: () =>
                          act(() =>
                            api(
                              path + "/vote",
                              issue.voted ? "DELETE" : "POST",
                            ),
                          ),
                      },
                    ]
                  : []),
                ...(writable && can(issue, "assign")
                  ? [{ label: "Assign", onSelect: () => setDialog("assign") }]
                  : []),
                ...(writable && can(issue, "edit")
                  ? [
                      issue.flagged
                        ? {
                            label: "Remove Flag",
                            onSelect: () =>
                              act(() =>
                                api(path + "/flag", "PUT", { flagged: false }),
                              ),
                          }
                        : {
                            label: "Add Flag",
                            onSelect: () => setDialog("flag"),
                          },
                    ]
                  : []),
                ...(writable && can(issue, "create")
                  ? [{ label: "Clone", onSelect: () => setDialog("clone") }]
                  : []),
                ...(writable && can(issue, "delete")
                  ? [
                      {
                        label: "Move to Project",
                        onSelect: () => setDialog("move"),
                      },
                      ...(issue.statusCategory === "done"
                        ? [
                            {
                              label: "Archive",
                              onSelect: () =>
                                act(() => api(path + "/archive", "POST")),
                            },
                          ]
                        : []),
                    ]
                  : []),
                ...(can(issue, "delete") && !issue.deletedAt
                  ? [
                      {
                        label: "Move to Trash",
                        danger: true,
                        onSelect: () => act(() => api(path, "DELETE")),
                      },
                    ]
                  : []),
              ]}
            />
          </div>
        }
      />
      <ErrorBox error={error} />
      {issue.deletedAt && (
        <p className="help-text">
          This issue is in the trash. Restore it to work on it again.
        </p>
      )}
      {issue.archived && (
        <p className="help-text">
          {issue.archivedAt
            ? "This issue is archived: it is read-only and left out of lists, boards and searches."
            : "Its project is archived, so the issue is read-only."}
        </p>
      )}
      {issue.flagged && (
        <p className="work-flagged">
          <Badge tone="warn">Flagged</Badge> {issue.flagNote}
        </p>
      )}
      <div className="work-issue">
        <div className="work-issue-main">
          <Panel title="Description">
            {issue.description ? (
              <DocsMarkdown source={issue.description} view={issueView} />
            ) : (
              <p className="muted">No description.</p>
            )}
          </Panel>
          {visibleFields.length > 0 && (
            <Panel title="Fields">
              <Facts
                items={visibleFields.map((f) => [
                  f.name,
                  customText(f, issue.fields?.[f.id], people),
                ])}
              />
            </Panel>
          )}
          {(issue.children?.length ?? 0) > 0 ||
          (writable && can(issue, "create") && level >= 0) ? (
            <Panel
              title="Child Issues"
              meta={String(issue.children?.length ?? 0)}
              action={
                writable &&
                can(issue, "create") &&
                project && (
                  <button type="button" onClick={() => setChild(true)}>
                    Add Child Issue
                  </button>
                )
              }
            >
              {(issue.children ?? []).length === 0 ? (
                <p className="work-muted">None</p>
              ) : (
                <ul className="work-list">
                  {(issue.children ?? []).map((c) => (
                    <li key={c.id}>
                      <IssueKey issueKey={c.key} />
                      <span className="work-summary">{c.summary}</span>
                      <StatusBadge row={c} />
                    </li>
                  ))}
                </ul>
              )}
            </Panel>
          ) : null}
          <Tabs
            label="Activity"
            active={tab}
            onChange={setTab}
            tabs={[
              { id: "comments", label: "Comments" },
              { id: "history", label: "History" },
              { id: "worklog", label: "Work Log" },
            ]}
          >
            {tab === "comments" && (
              <Comments
                issue={issue}
                writable={writable}
                draft={draft}
                onDraftUsed={() => setDraft(null)}
              />
            )}
            {tab === "history" && <History issue={issue} fields={fields} />}
            {tab === "worklog" && (
              <WorkLog issue={issue} writable={writable} onChange={load} />
            )}
          </Tabs>
        </div>
        <div className="work-issue-side">
          <Panel title="Details">
            <Facts
              items={[
                ["Status", <StatusBadge row={issue} />],
                [
                  "Resolution",
                  issue.resolution
                    ? (resolutionLabels[issue.resolution] ?? issue.resolution)
                    : "Unresolved",
                ],
                ["Priority", priorityLabels[issue.priority] ?? issue.priority],
                ["Assignee", issue.assigneeName || "Unassigned"],
                [
                  "Reporter",
                  <>
                    {issue.reporterName}
                    {issue.reporterCustomer && <Badge>Customer</Badge>}
                  </>,
                ],
                ["Labels", issue.labels.join(", ")],
                [
                  "Components",
                  named(issue.componentIds ?? [], parts.components),
                ],
                [
                  "Fix Versions",
                  named(issue.fixVersionIds ?? [], parts.versions),
                ],
                [
                  "Affected Versions",
                  named(issue.affectedVersionIds ?? [], parts.versions),
                ],
                ["Sprint", issue.sprintName ?? ""],
                ["Start", issue.startDate ?? ""],
                ["Due", issue.dueDate ?? ""],
                [
                  "Parent",
                  issue.parent ? (
                    <a href={issueHash(issue.parent.key)}>
                      {issue.parent.key} {issue.parent.summary}
                    </a>
                  ) : (
                    ""
                  ),
                ],
                ["Story Points", issue.storyPoints ?? ""],
                ["Size", sizeLabels[issue.size ?? ""] ?? ""],
                ["Estimate", duration(issue.originalEstimate)],
                ["Remaining", duration(issue.remainingEstimate)],
                ["Logged", duration(issue.timeSpent)],
                ["Security Level", issue.securityName ?? ""],
                ["Created", <Ago at={issue.createdAt} />],
              ]}
            />
          </Panel>
          <RequestPanel issue={issue} />
          <ChangeReviewPanel issue={issue} writable={writable} />
          <MajorIncidentPanel issue={issue} writable={writable} />
          <Links issue={issue} writable={writable} />
          <Attachments issue={issue} writable={writable} />
          <InfrastructurePanel issue={issue} writable={writable} />
          <AIHelpers
            issue={issue}
            childTypes={types.filter(
              (t) =>
                !t.archived &&
                (t.level === level - 1 || (level === 0 && t.level === -1)) &&
                !!project?.issueTypeIds.includes(t.id),
            )}
            writable={writable}
            onDraft={(text) => {
              setDraft((d) => ({ text, n: (d?.n ?? 0) + 1 }));
              setTab("comments");
            }}
            onSaved={() => load()}
          />
          <IssuePanels issueKey={issue.key} />
        </div>
      </div>
      {editing && (
        <EditIssue
          issue={issue}
          fields={fields}
          people={people}
          types={types}
          project={project}
          parts={parts}
          onClose={() => setEditing(false)}
          onSaved={(i) => {
            setEditing(false);
            if (i.hidden) setNotFound(true);
            else setIssue(i);
          }}
        />
      )}
      {dialog === "assign" && (
        <AssignIssue
          issue={issue}
          onClose={() => setDialog("")}
          onDone={() => {
            setDialog("");
            void load();
          }}
        />
      )}
      {dialog === "clone" && (
        <CloneIssue
          issue={issue}
          onClose={() => setDialog("")}
          onDone={(i) => {
            setDialog("");
            openIssue(i.key);
          }}
        />
      )}
      {dialog === "move" && (
        <MoveIssue
          issue={issue}
          onClose={() => setDialog("")}
          onDone={(i) => {
            setDialog("");
            if (i.hidden) setNotFound(true);
            else openIssue(i.key);
          }}
        />
      )}
      {dialog === "flag" && (
        <FlagIssue
          issue={issue}
          onClose={() => setDialog("")}
          onDone={() => {
            setDialog("");
            void load();
          }}
        />
      )}
      {child && project && (
        <CreateIssue
          projects={[project]}
          types={types}
          fields={fields}
          project={project.key}
          parent={{ key: issue.key, level }}
          onClose={() => setChild(false)}
          onCreated={(i) => {
            setChild(false);
            openIssue(i.key);
          }}
        />
      )}
    </div>
  );
}

/** Transition offers the workflow's transitions the person may use now,
 * asks for what they need (a resolution, missing fields, a note for an
 * approval), and shows a status change waiting for an approval. */
function Transition({
  issue,
  fields,
  people,
  onDone,
  onError,
}: {
  issue: Issue;
  fields: WorkField[];
  people: Principal[];
  onDone: () => void;
  onError: (e: string) => void;
}) {
  const [data, setData] = useState<Transitions | null>(null);
  const [chosen, setChosen] = useState<AvailableTransition | null>(null);
  const [resolution, setResolution] = useState("done");
  const [comment, setComment] = useState("");
  const [values, setValues] = useState<Record<string, unknown>>({});
  const base = `/work/issues/${enc(issue.key)}`;
  const refresh = () =>
    api<Transitions>(base + "/transitions")
      .then(setData)
      .catch((e) => onError(message(e)));
  // A transition waiting for an approval changes no revision, so refresh
  // after each change made here too.
  useEffect(() => {
    void refresh();
  }, [issue.key, issue.revision]);
  async function move(t: AvailableTransition) {
    onError("");
    try {
      await api(base + "/transition", "POST", {
        transition: t.id,
        resolution: t.toCategory === "done" ? resolution : "",
        revision: issue.revision,
        comment,
        fields: values,
      });
      setChosen(null);
      setComment("");
      setValues({});
      await refresh();
      onDone();
    } catch (e) {
      onError(message(e));
    }
  }
  async function withdraw(id: string) {
    onError("");
    try {
      await api(`/work/pending/${enc(id)}/cancel`, "POST");
      await refresh();
      onDone();
    } catch (e) {
      onError(message(e));
    }
  }
  if (!data) return null;
  const pending = data.pending[0];
  if (pending)
    return (
      <div className="work-pending" role="status">
        <Badge tone="warn">Waiting for Approval</Badge>
        <span>
          {pending.transitionName}, asked by {pending.requestedName}
        </span>
        <a className="button" href="#Approvals">
          Open Approvals
        </a>
        <Button onClick={() => withdraw(pending.id)}>Withdraw</Button>
      </div>
    );
  if (data.transitions.length === 0) return null;
  const customMissing = (t: AvailableTransition) =>
    t.missing
      .filter((m) => m.startsWith("cf:"))
      .map((m) => fields.find((f) => "cf:" + f.id === m))
      .filter((f): f is WorkField => !!f);
  // A field the person may not see comes as "unavailable", never named.
  const hiddenMissing = (t: AvailableTransition) =>
    t.missing.includes("unavailable");
  const systemMissing = (t: AvailableTransition) =>
    t.missing
      .filter((m) => !m.startsWith("cf:") && m !== "unavailable")
      .map((m) => systemFieldLabels[m] ?? m);
  return (
    <>
      <select
        className="work-status-select"
        aria-label="Change Status"
        value=""
        onChange={(e) => {
          const t = data.transitions.find((x) => x.id === e.target.value);
          if (!t) return;
          if (t.toCategory === "done" || t.approval || t.missing.length > 0)
            setChosen(t);
          else void move(t);
        }}
      >
        <option value="">{issue.statusName}: Change Status</option>
        {data.transitions.map((t) => (
          <option key={t.id} value={t.id}>
            {t.name === t.toName ? t.name : `${t.name} (${t.toName})`}
          </option>
        ))}
      </select>
      {chosen && (
        <Modal title={chosen.name} onClose={() => setChosen(null)}>
          {hiddenMissing(chosen) ? (
            <p className="help-text">
              This change needs a field that is not available to you. Ask a
              project administrator.
            </p>
          ) : systemMissing(chosen).length > 0 ? (
            <p>
              Fill in {systemMissing(chosen).join(", ")} first: choose Edit,
              then try again.
            </p>
          ) : (
            <>
              {chosen.approval && (
                <p>
                  This change waits for an approval. It happens when someone
                  approves it in Approvals.
                </p>
              )}
              {chosen.toCategory === "done" && (
                <Field label="Resolution">
                  <select
                    value={resolution}
                    onChange={(e) => setResolution(e.target.value)}
                  >
                    {resolutions.map((id) => (
                      <option key={id} value={id}>
                        {resolutionLabels[id]}
                      </option>
                    ))}
                  </select>
                </Field>
              )}
              {customMissing(chosen).map((f) => (
                <Field key={f.id} label={f.name}>
                  <CustomInput
                    field={f}
                    value={values[f.id]}
                    people={people}
                    onChange={(v) => setValues({ ...values, [f.id]: v })}
                  />
                </Field>
              ))}
              <Field label="Comment">
                <textarea
                  rows={3}
                  value={comment}
                  onChange={(e) => setComment(e.target.value)}
                />
              </Field>
            </>
          )}
          <div className="form-actions">
            <button type="button" onClick={() => setChosen(null)}>
              Cancel
            </button>
            {systemMissing(chosen).length === 0 && !hiddenMissing(chosen) && (
              <Button className="primary" onClick={() => move(chosen)}>
                {chosen.approval ? "Ask for Approval" : chosen.name}
              </Button>
            )}
          </div>
        </Modal>
      )}
    </>
  );
}
function EditIssue({
  issue: opened,
  fields,
  people,
  types,
  project,
  parts,
  onClose,
  onSaved,
}: {
  issue: Issue;
  fields: WorkField[];
  people: { id: string; name: string }[];
  types: IssueType[];
  project: Project | null;
  parts: ProjectParts;
  onClose: () => void;
  onSaved: (i: Issue) => void;
}) {
  // issue is what Core holds: saving may take two steps, and what the first
  // one saved is not sent again when the second is refused.
  const [issue, setIssue] = useState(opened);
  const [form, setForm] = useState({
    typeId: issue.typeId,
    reporterId: issue.reporterId,
    componentIds: issue.componentIds ?? [],
    fixVersionIds: issue.fixVersionIds ?? [],
    affectedVersionIds: issue.affectedVersionIds ?? [],
    sprintId: issue.sprintId ?? "",
    summary: issue.summary,
    description: issue.description,
    priority: issue.priority as string,
    assigneeId: issue.assigneeId,
    labels: issue.labels,
    dueDate: issue.dueDate ?? "",
    startDate: issue.startDate ?? "",
    estimate: duration(issue.originalEstimate),
    remaining: duration(issue.remainingEstimate),
    parentId: issue.parent?.key ?? "",
    points: issue.storyPoints == null ? "" : String(issue.storyPoints),
    size: issue.size ?? "",
    securityId: issue.securityId ?? "",
  });
  const [values, setValues] = useState<Record<string, unknown>>({
    ...(issue.fields ?? {}),
  });
  const [error, setError] = useState("");
  const editable = fields.filter(
    (f) =>
      !f.archived &&
      (!f.projectIds?.length || f.projectIds.includes(issue.projectId)) &&
      (!f.typeIds?.length || f.typeIds.includes(form.typeId)) &&
      (f.editAccess === "edit" || can(issue, "administer")),
  );
  const level = types.find((t) => t.id === issue.typeId)?.level;
  // An issue changes only to a type at its own level.
  const sameLevel = types.filter(
    (t) =>
      t.id === issue.typeId ||
      (t.level === level &&
        !t.archived &&
        !!project?.issueTypeIds.includes(t.id)),
  );
  const parents = parentTypes(types, level ?? 0, project?.issueTypeIds ?? []);
  const sprints = joinable(parts.sprints, can(issue, "sprints"));
  // An issue leaves a started sprint only by people who manage sprints.
  const sprintFixed =
    !can(issue, "sprints") &&
    parts.sprints.some((s) => s.id === issue.sprintId && s.state === "active");
  const pick = (
    label: string,
    key: "componentIds" | "fixVersionIds" | "affectedVersionIds",
    options: { id: string; name: string; archived: boolean }[],
  ) =>
    (options.some((o) => !o.archived) || form[key].length > 0) && (
      <Field label={label}>
        <PickMany
          options={options}
          value={form[key]}
          onChange={(ids) => setForm({ ...form, [key]: ids })}
        />
      </Field>
    );
  async function save() {
    setError("");
    const body: Record<string, unknown> = { revision: issue.revision };
    if (form.summary !== issue.summary) body.summary = form.summary;
    if (form.description !== issue.description)
      body.description = form.description;
    if (form.priority !== issue.priority) body.priority = form.priority;
    if (form.assigneeId !== issue.assigneeId) body.assigneeId = form.assigneeId;
    if (form.typeId !== issue.typeId) body.typeId = form.typeId;
    if (form.reporterId !== issue.reporterId) body.reporterId = form.reporterId;
    if (form.labels.join(" ") !== issue.labels.join(" "))
      body.labels = form.labels;
    for (const k of [
      "componentIds",
      "fixVersionIds",
      "affectedVersionIds",
    ] as const)
      if (form[k].join() !== (issue[k] ?? []).join()) body[k] = form[k];
    if (form.startDate !== (issue.startDate ?? ""))
      body.startDate = form.startDate;
    if (form.dueDate !== (issue.dueDate ?? "")) body.dueDate = form.dueDate;
    if (form.parentId !== (issue.parent?.key ?? ""))
      body.parentId = form.parentId;
    for (const [k, text, was] of [
      ["originalEstimate", form.estimate, issue.originalEstimate],
      ["remainingEstimate", form.remaining, issue.remainingEstimate],
    ] as const) {
      if (text === duration(was)) continue;
      const n = text.trim() === "" ? -1 : parseDuration(text);
      if (Number.isNaN(n)) {
        setError("Write estimates as 1d 2h 30m, 90m or 1.5h.");
        return;
      }
      body[k] = n;
    }
    if (
      form.points !==
      (issue.storyPoints == null ? "" : String(issue.storyPoints))
    ) {
      const n = form.points.trim() === "" ? -1 : Number(form.points);
      if (!Number.isFinite(n) || (n < 0 && n !== -1) || n > 10000) {
        setError("Story points are a number from 0 to 10,000.");
        return;
      }
      body.storyPoints = n;
    }
    if (form.size !== (issue.size ?? "")) body.size = form.size;
    if (form.securityId !== (issue.securityId ?? ""))
      body.securityId = form.securityId;
    const changed: Record<string, unknown> = {};
    for (const f of editable)
      if (
        JSON.stringify(values[f.id] ?? null) !==
        JSON.stringify(issue.fields?.[f.id] ?? null)
      )
        changed[f.id] = values[f.id] ?? null;
    if (Object.keys(changed).length) body.fields = changed;
    const text = [body.summary, body.description].filter(Boolean).join("\n");
    if (!(await mayHoldText(text))) return;
    try {
      const path = `/work/issues/${enc(issue.key)}`;
      const was = issue.sprintId ?? "";
      let saved = issue;
      if (Object.keys(body).length > 1 || form.sprintId === was) {
        saved = await api<Issue>(path, "PUT", body);
        if (!saved.hidden) setIssue(saved);
      }
      if (form.sprintId !== was && !saved.hidden) {
        if (form.sprintId)
          await boardApi.sprintIssues(form.sprintId, { add: [issue.key] });
        else await boardApi.sprintIssues(was, { remove: [issue.key] });
        saved = await api<Issue>(path);
      }
      onSaved(saved);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title={`Edit ${issue.key}`} onClose={onClose} wide>
      <div className="work-form">
        <Field label="Summary" required>
          <input
            value={form.summary}
            maxLength={255}
            onChange={(e) => setForm({ ...form, summary: e.target.value })}
          />
        </Field>
        {sameLevel.length > 1 && (
          <Field label="Type">
            <select
              value={form.typeId}
              onChange={(e) => setForm({ ...form, typeId: e.target.value })}
            >
              {sameLevel.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Field label="Priority">
          <select
            value={form.priority}
            onChange={(e) => setForm({ ...form, priority: e.target.value })}
          >
            {offered(priorities, issue.priority).map((x) => (
              <option key={x} value={x}>
                {priorityLabels[x]}
              </option>
            ))}
          </select>
        </Field>
        {can(issue, "assign") && (
          <Field label="Assignee">
            <select
              value={form.assigneeId}
              onChange={(e) => setForm({ ...form, assigneeId: e.target.value })}
            >
              <option value="">Unassigned</option>
              {!people.some((p) => p.id === issue.assigneeId) &&
                issue.assigneeId && (
                  <option value={issue.assigneeId}>{issue.assigneeName}</option>
                )}
              {people.map((x) => (
                <option key={x.id} value={x.id}>
                  {x.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        {can(issue, "administer") && !issue.reporterCustomer && (
          <Field label="Reporter">
            <select
              value={form.reporterId}
              onChange={(e) => setForm({ ...form, reporterId: e.target.value })}
            >
              {!people.some((p) => p.id === issue.reporterId) && (
                <option value={issue.reporterId}>{issue.reporterName}</option>
              )}
              {people.map((x) => (
                <option key={x.id} value={x.id}>
                  {x.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Field label="Labels" hint="Separate labels with spaces.">
          <LabelPicker
            value={form.labels}
            onChange={(labels) => setForm((f) => ({ ...f, labels }))}
          />
        </Field>
        {pick("Components", "componentIds", parts.components)}
        {pick("Fix Versions", "fixVersionIds", parts.versions)}
        {pick("Affected Versions", "affectedVersionIds", parts.versions)}
        {level === 0 && (sprints.length > 0 || issue.sprintId) && (
          <Field
            label="Sprint"
            hint={sprintFixed ? "Changing it needs Manage Sprints." : undefined}
          >
            <SprintPicker
              sprints={sprints}
              value={form.sprintId}
              disabled={sprintFixed}
              current={{
                id: issue.sprintId ?? "",
                name: issue.sprintName ?? "",
              }}
              onChange={(sprintId) => setForm({ ...form, sprintId })}
            />
          </Field>
        )}
        <Field
          label="Start Date"
          hint="When work is planned to start, for the timeline."
        >
          <input
            type="date"
            value={form.startDate}
            max={form.dueDate || undefined}
            onChange={(e) => setForm({ ...form, startDate: e.target.value })}
          />
        </Field>
        <Field label="Due Date">
          <input
            type="date"
            value={form.dueDate}
            min={form.startDate || undefined}
            onChange={(e) => setForm({ ...form, dueDate: e.target.value })}
          />
        </Field>
        {(parents.length > 0 || issue.parent) && (
          <Field
            label="Parent"
            hint={
              parents.length
                ? "One of type " + parents.map((t) => t.name).join(" or ") + "."
                : undefined
            }
          >
            <ParentPicker
              project={issue.projectKey}
              types={parents}
              value={form.parentId}
              onChange={(parentId) => setForm((f) => ({ ...f, parentId }))}
            />
          </Field>
        )}
        <Field label="Story Points">
          <input
            inputMode="decimal"
            value={form.points}
            maxLength={8}
            onChange={(e) => setForm({ ...form, points: e.target.value })}
          />
        </Field>
        <Field label="Size">
          <select
            value={form.size}
            onChange={(e) => setForm({ ...form, size: e.target.value })}
          >
            <option value="">None</option>
            {Object.entries(sizeLabels).map(([id, l]) => (
              <option key={id} value={id}>
                {l}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Estimate" hint="Such as 2h 30m or 1d.">
          <input
            value={form.estimate}
            maxLength={20}
            onChange={(e) => setForm({ ...form, estimate: e.target.value })}
          />
        </Field>
        <Field label="Remaining">
          <input
            value={form.remaining}
            maxLength={20}
            onChange={(e) => setForm({ ...form, remaining: e.target.value })}
          />
        </Field>
        <SecurityField
          project={issue.projectKey}
          value={form.securityId}
          current={{
            id: issue.securityId ?? "",
            name: issue.securityName ?? "",
          }}
          onChange={(securityId) => setForm({ ...form, securityId })}
        />
        {editable.map((f) => (
          <Field
            key={f.id}
            label={f.name}
            required={f.required}
            hint={f.description || undefined}
          >
            <CustomInput
              field={f}
              value={values[f.id] ?? null}
              people={people}
              onChange={(v) => setValues({ ...values, [f.id]: v })}
            />
          </Field>
        ))}
      </div>
      <RichText
        label="Description"
        value={form.description}
        onChange={(description) => setForm((f) => ({ ...f, description }))}
        onImage={(f) => attachImage(issue, f)}
      />
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button className="primary" onClick={save}>
          Save Issue
        </Button>
      </div>
    </Modal>
  );
}

function Comments({
  issue,
  writable,
  draft,
  onDraftUsed,
}: {
  issue: Issue;
  writable: boolean;
  draft?: { text: string; n: number } | null;
  onDraftUsed?: () => void;
}) {
  const [list, setList] = useState<Comment[] | null>(null);
  const [body, setBody] = useState("");
  // An AI reply draft lands in the box as internal, for the person to
  // read and change before adding it.
  useEffect(() => {
    const text = draftText(draft);
    if (text !== null) {
      setBody(text);
      setVisibility("internal");
      // Used once: the draft is cleared so it never comes back over what
      // the person writes.
      onDraftUsed?.();
    }
  }, [draft]);
  // visibility is internal, public or a limit ("kind:id") on an internal one.
  const [visibility, setVisibility] = useState("internal");
  const [limits, setLimits] = useState<CommentLimit[]>([]);
  useEffect(() => {
    if (!can(issue, "comment")) return;
    api<CommentLimit[]>(
      `/work/projects/${enc(issue.projectKey)}/comment-limits`,
    )
      .then(setLimits)
      .catch(() => setLimits([]));
  }, [issue.projectKey]);
  const [kind, limitId = ""] = visibility.split(":");
  const posted = visibility.includes(":")
    ? { body, visibility: "internal", limit: { kind, id: limitId } }
    : { body, visibility };
  const [editing, setEditing] = useState<Comment | null>(null);
  // confirming asks before a public comment reaches a request's customer.
  const [confirming, setConfirming] = useState(false);
  const request = !!issue.requestTypeId;
  const [error, setError] = useState("");
  const path = `/work/issues/${enc(issue.key)}/comments`;
  const load = () =>
    api<Comment[]>(path)
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [issue.key]);
  async function run(f: () => Promise<unknown>) {
    setError("");
    try {
      await f();
      await load();
      return true;
    } catch (e) {
      setError(message(e));
      return false;
    }
  }
  return (
    <div>
      {!list ? (
        <LoadingPlaceholder label="Loading comments" />
      ) : list.length === 0 ? (
        <p className="muted">No comments yet.</p>
      ) : (
        list.map((c) => (
          <article key={c.id} className="work-comment">
            <div className="work-comment-head">
              <strong>{c.authorName}</strong>
              {c.customer && <Badge>Customer</Badge>}
              <Ago at={c.createdAt} />
              {c.editedAt && <span className="work-muted">(edited)</span>}
              {c.visibility === "public" && <Badge>Public</Badge>}
              {c.limit.kind && <Badge>Only {c.limit.name}</Badge>}
            </div>
            {editing?.id === c.id ? (
              <>
                <RichText
                  label="Comment"
                  value={editing.body}
                  onChange={(body) => setEditing((x) => x && { ...x, body })}
                  onImage={
                    can(issue, "edit")
                      ? (f) => attachImage(issue, f, true)
                      : undefined
                  }
                />
                <div className="work-actions">
                  <button type="button" onClick={() => setEditing(null)}>
                    Cancel
                  </button>
                  <Button
                    className="primary"
                    onClick={async () => {
                      if (
                        (await mayHoldText(editing.body)) &&
                        (await run(() =>
                          api("/work/comments/" + c.id, "PUT", {
                            body: editing.body,
                            visibility: c.visibility,
                          }),
                        ))
                      )
                        setEditing(null);
                    }}
                  >
                    Save Comment
                  </Button>
                </div>
              </>
            ) : (
              <DocsMarkdown source={c.body} view={issueView} />
            )}
            <div className="work-reactions">
              {Object.keys(emojis).map((e) => {
                const r = c.reactions.find((x) => x.emoji === e);
                if (!r && !writable) return null;
                return (
                  <button
                    key={e}
                    type="button"
                    className="work-reaction"
                    aria-pressed={!!r?.mine}
                    aria-label={`${emojiNames[e]}: ${r?.count ?? 0}`}
                    disabled={!writable || !can(issue, "comment")}
                    onClick={() =>
                      run(() =>
                        api(`/work/comments/${c.id}/reactions`, "POST", {
                          emoji: e,
                        }),
                      )
                    }
                  >
                    <span aria-hidden="true">{emojis[e]}</span>
                    {r ? " " + r.count : ""}
                  </button>
                );
              })}
              {writable && c.canEdit && editing?.id !== c.id && (
                <>
                  <button type="button" onClick={() => setEditing(c)}>
                    Edit
                  </button>
                  <Button
                    onClick={() =>
                      run(() => api("/work/comments/" + c.id, "DELETE"))
                    }
                  >
                    Remove
                  </Button>
                </>
              )}
            </div>
          </article>
        ))
      )}
      {writable && can(issue, "comment") && (
        <div className="work-form work-new-comment">
          <div className="work-wide">
            <RichText
              label="Add a Comment"
              hint="Mention someone with @username."
              value={body}
              onChange={setBody}
              onImage={
                can(issue, "edit")
                  ? (f) => attachImage(issue, f, true)
                  : undefined
              }
            />
          </div>
          {request && (
            <CannedPicker
              project={issue.projectKey}
              onPick={(b) => setBody(body.trim() ? body + "\n\n" + b : b)}
            />
          )}
          <Field
            label="Visible To"
            hint={
              request
                ? "Public comments are sent to the customer on the support portal."
                : "Public comments will also show to customers once a service desk is set up."
            }
          >
            <select
              value={visibility}
              onChange={(e) => setVisibility(e.target.value)}
            >
              <option value="internal">Your Team (Internal)</option>
              {limits.length > 0 && (
                <optgroup label="Only Some of Your Team">
                  {limits.map((l) => (
                    <option key={l.kind + l.id} value={l.kind + ":" + l.id}>
                      {l.name}
                    </option>
                  ))}
                </optgroup>
              )}
              <option value="public">
                {request
                  ? "The Customer Too (Public)"
                  : "Everyone on the Issue (Public)"}
              </option>
            </select>
          </Field>
          {request && visibility === "public" && (
            <p className="work-note">Customers will see this comment.</p>
          )}
          <div>
            <Button
              className="primary"
              disabled={!body.trim()}
              onClick={async () => {
                if (!(await mayHoldText(body))) return;
                if (request && visibility === "public") {
                  setConfirming(true);
                  return;
                }
                if (await run(() => api(path, "POST", posted))) setBody("");
              }}
            >
              {request && visibility === "public"
                ? "Reply to Customer"
                : "Add Comment"}
            </Button>
          </div>
        </div>
      )}
      {confirming && (
        <Modal
          title="Reply to the Customer?"
          onClose={() => setConfirming(false)}
        >
          <p>
            Customers will see this comment on the support portal, and the
            person who raised the request is told by email.
          </p>
          <div className="work-actions">
            <button type="button" onClick={() => setConfirming(false)}>
              Cancel
            </button>
            <Button
              className="primary"
              onClick={async () => {
                setConfirming(false);
                if (await run(() => api(path, "POST", posted))) setBody("");
              }}
            >
              Send Reply
            </Button>
          </div>
        </Modal>
      )}
      <ErrorBox error={error} />
    </div>
  );
}

const fieldNames: Record<string, string> = {
  summary: "Summary",
  description: "Description",
  type: "Type",
  status: "Status",
  resolution: "Resolution",
  priority: "Priority",
  assignee: "Assignee",
  reporter: "Reporter",
  labels: "Labels",
  components: "Components",
  fixVersions: "Fix Versions",
  affectedVersions: "Affected Versions",
  dueDate: "Due date",
  startDate: "Start date",
  originalEstimate: "Estimate",
  remainingEstimate: "Remaining",
  storyPoints: "Story Points",
  size: "Size",
  sprint: "Sprint",
  parent: "Parent",
  security: "Security level",
  customerApproval: "Customer approval",
  created: "Created",
  worklog: "Work logged",
  attachment: "File",
  link: "Link",
  trash: "Trash",
  flag: "Flag",
  project: "Project",
  moveLost: "Values left behind by the move",
  asset: "Asset",
  alert: "Alert",
  runbook: "Runbook",
};

function History({ issue, fields }: { issue: Issue; fields: WorkField[] }) {
  const [list, setList] = useState<Change[] | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    api<Change[]>(`/work/issues/${enc(issue.key)}/history`)
      .then(setList)
      .catch((e) => setError(message(e)));
  }, [issue.key, issue.revision]);
  const name = (f: string) =>
    f.startsWith("cf:")
      ? (fields.find((x) => x.id === f.split(":")[1])?.name ?? "A field")
      : (fieldNames[f] ?? f);
  if (error) return <ErrorBox error={error} />;
  if (!list) return <LoadingPlaceholder label="Loading the history" />;
  return (
    <ol className="work-history">
      {list.map((c, i) => (
        <li key={i}>
          <strong>{c.actorName || "Someone"}</strong>{" "}
          {c.field === "trash" ? (
            "moved the issue to the trash"
          ) : c.field === "restored" ? (
            "restored the issue"
          ) : c.field === "archived" ? (
            "archived the issue"
          ) : c.field === "unarchived" ? (
            "brought the issue back from the archive"
          ) : c.field === "clone" ? (
            <>cloned it from {c.to}</>
          ) : c.field === "flag" ? (
            c.to ? (
              <>flagged the issue{c.to.replace(/^Flagged/, "")}</>
            ) : (
              "took the flag off"
            )
          ) : c.field === "created" ? (
            "created the issue"
          ) : c.field === "worklog" ? (
            c.from ? (
              <>
                changed logged work from {duration(Number(c.from))} to{" "}
                {duration(Number(c.to))}
              </>
            ) : (
              <>logged {duration(Number(c.to))}</>
            )
          ) : (
            <>
              changed {name(c.field)}
              {c.from && (
                <>
                  {" "}
                  from <q>{clip(show(c.field, c.from))}</q>
                </>
              )}
              {c.to && (
                <>
                  {" "}
                  to <q>{clip(show(c.field, c.to))}</q>
                </>
              )}
            </>
          )}{" "}
          <span className="work-muted">
            <Ago at={c.at} />
          </span>
        </li>
      ))}
    </ol>
  );
}

/** BranchName offers a branch named after the issue: a pushed branch with
 * the key in its name links itself through the project's Git webhook. */
function BranchName({ issue }: { issue: Issue }) {
  const [open, setOpen] = useState(false);
  const name = branchName(issue.key, issue.summary);
  if (!open)
    return (
      <button type="button" onClick={() => setOpen(true)}>
        Create Branch
      </button>
    );
  return (
    <Field
      label="Create Branch"
      hint="Run this where the code is checked out. The branch shows here once it is pushed."
    >
      <input
        readOnly
        autoFocus
        className="work-mono"
        value={"git switch -c " + name}
        onFocus={(e) => e.target.select()}
      />
    </Field>
  );
}

const show = (field: string, v: string) =>
  field === "resolution"
    ? (resolutionLabels[v] ?? v)
    : field === "priority"
      ? (priorityLabels[v as keyof typeof priorityLabels] ?? v)
      : field === "originalEstimate" || field === "remainingEstimate"
        ? duration(Number(v))
        : v;

const clip = (s: string) => (s.length > 200 ? s.slice(0, 200) + "…" : s);

function WorkLog({
  issue,
  writable,
  onChange,
}: {
  issue: Issue;
  writable: boolean;
  onChange: () => void;
}) {
  const [list, setList] = useState<Worklog[] | null>(null);
  const [spent, setSpent] = useState("");
  const [note, setNote] = useState("");
  const [date, setDate] = useState("");
  // editing is the log the form changes; without one it adds.
  const [editing, setEditing] = useState<Worklog | null>(null);
  const [error, setError] = useState("");
  const path = `/work/issues/${enc(issue.key)}/worklogs`;
  const load = () =>
    api<Worklog[]>(path)
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [issue.key]);
  async function log() {
    setError("");
    const minutes = parseDuration(spent);
    if (Number.isNaN(minutes) || minutes < 1) {
      setError("Write the time as 1d 2h 30m, 90m or 1.5h.");
      return;
    }
    try {
      // A day without a time counts from its noon.
      const startedAt =
        date && date !== editing?.startedAt.slice(0, 10)
          ? date + "T12:00:00Z"
          : editing?.startedAt;
      if (editing)
        await api("/work/worklogs/" + editing.id, "PUT", {
          minutes,
          note,
          startedAt,
        });
      else await api(path, "POST", { minutes, note, startedAt });
      edit(null);
      await load();
      onChange();
    } catch (e) {
      setError(message(e));
    }
  }
  function edit(w: Worklog | null) {
    setEditing(w);
    setSpent(w ? duration(w.minutes) : "");
    setNote(w?.note ?? "");
    setDate(w?.startedAt.slice(0, 10) ?? "");
  }
  async function remove(w: Worklog) {
    setError("");
    try {
      await api("/work/worklogs/" + w.id, "DELETE");
      await load();
      onChange();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <div>
      {!list ? (
        <LoadingPlaceholder label="Loading the work log" />
      ) : list.length === 0 ? (
        <p className="muted">No work logged yet.</p>
      ) : (
        <ul className="work-list">
          {list.map((w) => (
            <li key={w.id}>
              <strong>{duration(w.minutes)}</strong>
              <span>{w.userName}</span>
              <span className="work-muted">
                <Ago at={w.startedAt} />
              </span>
              {w.note && <span className="work-summary">{w.note}</span>}
              {writable && (can(issue, "administer") || can(issue, "edit")) && (
                <>
                  <button
                    type="button"
                    aria-label={`Edit ${duration(w.minutes)} by ${w.userName}`}
                    onClick={() => edit(w)}
                  >
                    Edit
                  </button>
                  <Button onClick={() => remove(w)}>Remove</Button>
                </>
              )}
            </li>
          ))}
        </ul>
      )}
      {writable && can(issue, "edit") && (
        <div className="work-filters">
          <Field label="Time Spent" hint="Such as 2h 30m.">
            <input
              value={spent}
              maxLength={20}
              onChange={(e) => setSpent(e.target.value)}
            />
          </Field>
          <Field label="Date">
            <input
              type="date"
              value={date}
              onChange={(e) => setDate(e.target.value)}
            />
          </Field>
          <Field label="Note">
            <input
              value={note}
              maxLength={2000}
              onChange={(e) => setNote(e.target.value)}
            />
          </Field>
          <div className="work-actions">
            <Button disabled={!spent.trim()} onClick={log}>
              {editing ? "Save Work Log" : "Log Work"}
            </Button>
            {editing && (
              <button type="button" onClick={() => edit(null)}>
                Cancel
              </button>
            )}
          </div>
        </div>
      )}
      <ErrorBox error={error} />
    </div>
  );
}

function Links({ issue, writable }: { issue: Issue; writable: boolean }) {
  const [list, setList] = useState<Link[] | null>(null);
  const [types, setTypes] = useState<LinkType[]>([]);
  const [form, setForm] = useState({ choice: "", issueId: "" });
  const [error, setError] = useState("");
  const path = `/work/issues/${enc(issue.key)}/links`;
  const load = () =>
    api<Link[]>(path)
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
    workApi
      .linkTypes()
      .then(setTypes)
      .catch(() => {});
  }, [issue.key]);
  const choices = types
    .filter((t) => !t.archived)
    .flatMap((t) => [
      { id: t.id + ":outward", label: t.outward },
      ...(t.inward !== t.outward
        ? [{ id: t.id + ":inward", label: t.inward }]
        : []),
    ]);
  async function add() {
    setError("");
    const [typeId, direction] = (form.choice || choices[0]?.id || "").split(
      ":",
    );
    try {
      await api(path, "POST", {
        typeId,
        direction,
        issueId: form.issueId.trim().toUpperCase(),
      });
      setForm({ ...form, issueId: "" });
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function remove(l: Link) {
    setError("");
    try {
      await api("/work/links/" + l.id, "DELETE");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="Linked Issues" meta={list ? String(list.length) : undefined}>
      {list && list.length > 0 ? (
        <ul className="work-list">
          {list.map((l) => (
            <li key={l.id}>
              <span className="work-muted">{l.label}</span>
              <IssueKey issueKey={l.issue.key} />
              <span className="work-summary">{l.issue.summary}</span>
              {writable && can(issue, "edit") && (
                <Button
                  aria-label={`Remove link to ${l.issue.key}`}
                  onClick={() => remove(l)}
                >
                  Remove
                </Button>
              )}
            </li>
          ))}
        </ul>
      ) : (
        <p className="muted">No linked issues you may see.</p>
      )}
      {writable && can(issue, "edit") && (
        <div className="work-filters">
          <Field label="This Issue">
            <select
              value={form.choice}
              onChange={(e) => setForm({ ...form, choice: e.target.value })}
            >
              {choices.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.label}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Issue Key">
            <input
              value={form.issueId}
              maxLength={20}
              spellCheck={false}
              onChange={(e) => setForm({ ...form, issueId: e.target.value })}
            />
          </Field>
          <div>
            <Button disabled={!form.issueId.trim()} onClick={add}>
              Link
            </Button>
          </div>
        </div>
      )}
      <ErrorBox error={error} />
    </Panel>
  );
}

function Attachments({ issue, writable }: { issue: Issue; writable: boolean }) {
  const [list, setList] = useState<Attachment[] | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const [viewing, setViewing] = useState<Attachment | null>(null);
  const inline = (a: Attachment) => `/api/work/attachments/${a.id}?inline=true`;
  const pictures = (list ?? []).filter((a) =>
    a.contentType.startsWith("image/"),
  );
  const path = `/work/issues/${enc(issue.key)}/attachments`;
  const load = () =>
    api<Attachment[]>(path)
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [issue.key]);
  async function upload(files: FileList | null) {
    if (!files?.length) return;
    setError("");
    setBusy(true);
    try {
      for (const f of Array.from(files)) {
        await api(`${path}?name=${enc(f.name || "file")}`, "POST", f);
      }
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
      if (input.current) input.current.value = "";
    }
  }
  async function remove(a: Attachment) {
    setError("");
    try {
      await api("/work/attachments/" + a.id, "DELETE");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="Files" meta={list ? String(list.length) : undefined}>
      {pictures.length > 0 && (
        <ul className="work-thumbs">
          {pictures.map((a) => (
            <li key={a.id}>
              <button
                type="button"
                aria-label={"Show " + a.name}
                title={a.name}
                onClick={() => setViewing(a)}
              >
                <img src={inline(a)} alt="" loading="lazy" />
              </button>
            </li>
          ))}
        </ul>
      )}
      {viewing && (
        <Modal title={viewing.name} onClose={() => setViewing(null)} wide>
          <img
            className="work-picture"
            src={inline(viewing)}
            alt={viewing.name}
          />
          <div className="form-actions">
            <a
              className="button"
              href={`/api/work/attachments/${viewing.id}`}
              download={viewing.name}
            >
              Download
            </a>
            <button type="button" onClick={() => setViewing(null)}>
              Close
            </button>
          </div>
        </Modal>
      )}
      {list && list.length > 0 ? (
        <ul className="work-list">
          {list.map((a) => (
            <li key={a.id}>
              <a href={`/api/work/attachments/${a.id}`} download={a.name}>
                {a.name}
              </a>
              <span className="work-muted">
                {bytes(a.size)} · {a.createdByName}
              </span>
              {issue.requestTypeId && writable && can(issue, "edit") && (
                <label className="check">
                  <input
                    type="checkbox"
                    checked={!!a.portal}
                    onChange={async (e) => {
                      setError("");
                      try {
                        await deskApi.portalFile(a.id, e.target.checked);
                        await load();
                      } catch (err) {
                        setError(message(err));
                      }
                    }}
                  />
                  Show On Portal
                </label>
              )}
              {issue.requestTypeId && !writable && a.portal && (
                <Badge>On Portal</Badge>
              )}
              {writable && can(issue, "edit") && (
                <Button
                  aria-label={`Remove ${a.name}`}
                  onClick={() => remove(a)}
                >
                  Remove
                </Button>
              )}
            </li>
          ))}
        </ul>
      ) : (
        <p className="muted">No files.</p>
      )}
      {writable && can(issue, "edit") && (
        <div>
          <input
            ref={input}
            type="file"
            multiple
            hidden
            aria-label="Files to attach"
            onChange={(e) => void upload(e.target.files)}
          />
          <Button busy={busy} onClick={() => input.current?.click()}>
            Attach Files
          </Button>
        </div>
      )}
      <ErrorBox error={error} />
    </Panel>
  );
}

const refKinds: Record<string, string> = {
  asset: "Inventory Asset",
  alert: "Alert",
  runbook: "Runbook",
  branch: "Branch",
  commit: "Commit",
  merge_request: "Merge Request",
  pipeline: "Pipeline",
  deployment: "Deployment",
};

function InfrastructurePanel({
  issue,
  writable,
}: {
  issue: Issue;
  writable: boolean;
}) {
  const [infra, setInfra] = useState<Infrastructure | null>(null);
  const [form, setForm] = useState({
    kind: "asset",
    ref: "",
    title: "",
    url: "",
  });
  const [error, setError] = useState("");
  const [starting, setStarting] = useState<{ id: string; name: string } | null>(
    null,
  );
  const base = `/work/issues/${enc(issue.key)}`;
  const load = () =>
    api<Infrastructure>(base + "/infrastructure")
      .then(setInfra)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [issue.key]);
  const dev = !["asset", "alert", "runbook"].includes(form.kind);
  async function add() {
    setError("");
    try {
      await api(base + "/refs", "POST", form);
      setForm({ ...form, ref: "", title: "", url: "" });
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function remove(kind: string, ref: string) {
    setError("");
    try {
      await api(`${base}/refs?kind=${enc(kind)}&ref=${enc(ref)}`, "DELETE");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  const editable = writable && can(issue, "edit");
  const refItem = (r: Ref) => (
    <li key={r.kind + r.ref}>
      <span className="work-muted">{refKinds[r.kind] ?? r.kind}</span>
      {r.url ? (
        <a href={r.url} target="_blank" rel="noreferrer noopener">
          {r.title || r.ref}
        </a>
      ) : (
        <span className="work-summary">
          {r.title || r.ref}
          {!r.available && (
            <span className="work-muted"> (not available to you)</span>
          )}
        </span>
      )}
      {r.kind === "runbook" && r.available && (
        <Button
          onClick={() => setStarting({ id: r.ref, name: r.title || r.ref })}
        >
          Start Run
        </Button>
      )}
      {editable && (
        <Button onClick={() => remove(r.kind, r.ref)}>Remove</Button>
      )}
    </li>
  );
  const empty =
    infra &&
    infra.assets.length +
      infra.alerts.length +
      infra.runbooks.length +
      infra.deployments.length +
      infra.development.length ===
      0;
  return (
    <Panel title="Infrastructure">
      {starting && (
        <Suspense fallback={null}>
          <StartRun runbook={starting} onClose={() => setStarting(null)} />
        </Suspense>
      )}
      {!infra ? (
        !error && <LoadingPlaceholder label="Loading" />
      ) : empty ? (
        <p className="help-text">
          Link the assets, alerts and Runbooks this issue is about to see their
          state here.
        </p>
      ) : (
        <ul className="work-list">
          {infra.assets.map((a) => (
            <li key={"a" + a.id}>
              <span className="work-muted">Asset</span>
              {a.available ? (
                <>
                  <a href={"#inventory/asset/" + enc(a.id)}>{a.name}</a>
                  <Badge
                    tone={
                      a.health === "healthy" || a.health === "good"
                        ? "good"
                        : a.health === "critical" || a.health === "bad"
                          ? "bad"
                          : "neutral"
                    }
                  >
                    {a.health || a.state || "Unknown"}
                  </Badge>
                </>
              ) : (
                <span className="work-muted">Not available to you</span>
              )}
              {editable && (
                <Button onClick={() => remove("asset", a.id)}>Remove</Button>
              )}
            </li>
          ))}
          {infra.alerts.map((a) => (
            <li key={"al" + a.id}>
              <span className="work-muted">Alert</span>
              <span className="work-summary">{a.title}</span>
              <Badge tone={a.resolvedAt ? "good" : "bad"}>
                {a.resolvedAt ? "Resolved" : "Open"}
              </Badge>
            </li>
          ))}
          {infra.runbooks.map(refItem)}
          {infra.deployments.map(refItem)}
          {infra.development.map(refItem)}
        </ul>
      )}
      {editable && <BranchName issue={issue} />}
      {editable && (
        <div className="work-filters">
          <Field label="Kind">
            <select
              value={form.kind}
              onChange={(e) => setForm({ ...form, kind: e.target.value })}
            >
              {Object.entries(refKinds).map(([id, l]) => (
                <option key={id} value={id}>
                  {l}
                </option>
              ))}
            </select>
          </Field>
          <Field label="ID">
            <input
              value={form.ref}
              maxLength={300}
              spellCheck={false}
              onChange={(e) => setForm({ ...form, ref: e.target.value })}
            />
          </Field>
          {dev && (
            <>
              <Field label="Title">
                <input
                  value={form.title}
                  maxLength={300}
                  onChange={(e) => setForm({ ...form, title: e.target.value })}
                />
              </Field>
              <Field label="Address">
                <input
                  type="url"
                  value={form.url}
                  maxLength={2000}
                  onChange={(e) => setForm({ ...form, url: e.target.value })}
                />
              </Field>
            </>
          )}
          <div>
            <Button disabled={!form.ref.trim()} onClick={add}>
              Add
            </Button>
          </div>
        </div>
      )}
      <ErrorBox error={error} />
    </Panel>
  );
}
