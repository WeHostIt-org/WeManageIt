import { useEffect, useRef, useState, type ReactNode } from "react";
import { ArrowDownUp, Eye, EyeOff, Maximize2, Pencil, X } from "lucide-react";
import { api, message } from "../../lib/api";
import { mayHoldText } from "../../lib/secret-check";
import ActionGroup from "../../components/ActionGroup";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Badge, Empty, ErrorBox, Field, Modal } from "../../components/ui";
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

import {
  boardApi,
  can,
  deskApi,
  duration,
  emojiNames,
  emojis,
  issueHash,
  openIssue,
  parseDuration,
  offered,
  priorities,
  priorityLabels,
  resolutionLabels,
  sizeLabels,
  workApi,
  type Attachment,
  type Change,
  type Comment,
  type CommentLimit,
  type Field as WorkField,
  type Issue,
  type IssueType,
  type Project,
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
import { joinable, parentTypes } from "./issueFields";
import { useKept, usePreferences } from "./store";
import { ChangeReviewPanel } from "./ChangeReview";
import { MajorIncidentPanel } from "./MajorIncident";
import { CustomInput, customText, IssueRows, usePeople } from "./ui";
import { Details } from "./Details";
import { EpicMark, PersonMark, TypeMark } from "./marks";
import { EditCell } from "./IssueGrid";
import { NextStep } from "./NextStep";
import { Related, useLinks } from "./Related";
import { blockersOf } from "./steps";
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

/** IssueHead is the issue's heading: its epic or parent, type and key, what
 * the person can do with it, and its summary, which a click edits. */
function IssueHead({
  issue,
  pane,
  editable,
  onSave,
  onClose,
  actions,
}: {
  issue: Issue;
  pane?: boolean;
  editable: boolean;
  onSave: (summary: string) => Promise<void>;
  onClose?: () => void;
  actions: ReactNode;
}) {
  const [text, setText] = useState<string | null>(null);
  const [error, setError] = useState("");
  const Heading = pane ? "h2" : "h1";
  async function save() {
    const next = (text ?? "").trim();
    if (!next || next === issue.summary) return setText(null);
    setError("");
    try {
      await onSave(next);
      setText(null);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <header className="work-issue-head">
      <div className="work-issue-top">
        {issue.parent && (
          <>
            <a className="work-epic-link" href={issueHash(issue.parent.key)}>
              {issue.parent.typeLevel > 0 ? (
                <EpicMark id={issue.parent.id} name={issue.parent.summary} />
              ) : (
                issue.parent.key
              )}
            </a>
            <span aria-hidden="true">/</span>
          </>
        )}
        <TypeMark icon={issue.typeIcon} name={issue.typeName} />
        <a className="work-key" href={issueHash(issue.key)} data-full>
          {issue.key}
        </a>
        <div className="work-issue-tools">
          {actions}
          {pane && (
            <a
              className="button icon-button"
              href={issueHash(issue.key)}
              data-full
              aria-label={`Open ${issue.key} on its own page`}
              title="Open Full Page"
            >
              <Maximize2 size={18} aria-hidden="true" />
            </a>
          )}
          {onClose && (
            <button
              type="button"
              className="icon-button"
              aria-label={`Close ${issue.key}`}
              title="Close"
              onClick={onClose}
            >
              <X size={18} aria-hidden="true" />
            </button>
          )}
        </div>
      </div>
      {text === null ? (
        <Heading
          className="work-issue-title"
          data-editable={editable || undefined}
          onClick={() => editable && setText(issue.summary)}
        >
          {issue.summary}
          {editable && (
            <button
              type="button"
              className="icon-button"
              aria-label="Edit Summary"
              title="Edit Summary"
            >
              <Pencil size={16} aria-hidden="true" />
            </button>
          )}
        </Heading>
      ) : (
        <form
          className="work-title-edit"
          onSubmit={(e) => {
            e.preventDefault();
            void save();
          }}
        >
          <textarea
            aria-label="Summary"
            autoFocus
            rows={2}
            maxLength={255}
            value={text}
            onChange={(e) => setText(e.target.value.replace(/\n/g, " "))}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                void save();
              }
              if (e.key === "Escape") {
                e.preventDefault();
                setText(null);
              }
            }}
          />
          <div className="work-actions">
            <button type="submit" className="primary">
              Save
            </button>
            <button type="button" onClick={() => setText(null)}>
              Cancel
            </button>
          </div>
          <ErrorBox error={error} />
        </form>
      )}
    </header>
  );
}

/** IssueView shows one issue: its fields, description, comments, history,
 * work log, links, files and the infrastructure it names. */
export default function IssueView({
  issueKey,
  pane,
  onChanged,
  onClose,
}: {
  issueKey: string;
  /** pane shows the issue beside a list, under the page's own title. */
  pane?: boolean;
  /** onChanged says the open issue has a new revision. */
  onChanged?: () => void;
  /** onClose closes the pane, where it can be closed. */
  onClose?: () => void;
}) {
  usePreferences(); // the working day durations are written in
  const [issue, setIssue] = useState<Issue | null>(null);
  const [error, setError] = useState("");
  const [notFound, setNotFound] = useState(false);
  const [fields, setFields] = useState<WorkField[]>([]);
  const [types, setTypes] = useState<IssueType[]>([]);
  const [project, setProject] = useState<Project | null>(null);
  const [editing, setEditing] = useState(false);
  const [child, setChild] = useState(false);
  const [dialog, setDialog] = useState<
    "" | "assign" | "clone" | "move" | "flag"
  >("");
  const [tab, setTab] = useState("comments");
  const [newest, setNewest] = useKept("wmi.work.newestFirst");
  const [shownPeople, setShownPeople] = useState<"" | "watchers" | "voters">(
    "",
  );
  const live = !!issue && !issue.archived && !issue.deletedAt;
  useShortcuts({
    a: live && can(issue, "assign") ? () => setDialog("assign") : undefined,
    e: live && can(issue, "edit_fields") ? () => setEditing(true) : undefined,
    i:
      live && can(issue, "assign")
        ? () =>
            void act(async () => {
              const me = await api<{ id: string }>("/me");
              await api(path, "PUT", {
                revision: issue.revision,
                assigneeId: me.id,
              });
            })
        : undefined,
    l:
      live && can(issue, "edit_fields")
        ? () =>
            document
              .querySelector<HTMLElement>(
                '.work-details [aria-label="Edit Labels"]',
              )
              ?.click()
        : undefined,
    w: live
      ? () =>
          void act(() =>
            api(path + "/watchers", issue.watching ? "DELETE" : "POST"),
          )
      : undefined,
    m:
      live && can(issue, "add_comments")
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
  // Automation rules the issue offers as buttons; they may depend on what
  // the issue is now.
  const [buttons, setButtons] = useState<{ id: string; name: string }[]>([]);
  const [ran, setRan] = useState("");
  const shown = useRef("");
  useEffect(() => {
    shown.current = issue?.key ?? "";
    setRan("");
    return () => {
      shown.current = "";
    };
  }, [issue?.key]);
  const mayPress = !!issue && can(issue, "edit") && !issue.deletedAt;
  useEffect(() => {
    if (!mayPress) return setButtons([]);
    let stale = false;
    api<{ id: string; name: string }[]>(
      `/work/issues/${encodeURIComponent(issue.key)}/buttons`,
    )
      .then((l) => !stale && setButtons(l))
      .catch(() => {});
    return () => {
      stale = true;
    };
  }, [issue?.key, issue?.revision, mayPress]);
  async function press(b: { id: string; name: string }) {
    if (!issue) return;
    setError("");
    setRan("");
    try {
      await api(
        `/work/issues/${encodeURIComponent(issue.key)}/buttons/${b.id}`,
        "POST",
      );
      setRan(`${b.name} has started. What it changes shows here shortly.`);
      // Its steps run in the background, one after another.
      for (const seconds of [2, 5, 10, 20])
        setTimeout(() => {
          if (shown.current === issue.key) void load();
        }, seconds * 1000);
    } catch (e) {
      setError(message(e));
    }
  }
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
  const links = useLinks(issue?.key ?? "");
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
  const level = types.find((t) => t.id === issue.typeId)?.level ?? 0;
  const save = async (change: Record<string, unknown>) => {
    const text = [change.summary, change.description].filter(Boolean);
    if (text.length && !(await mayHoldText(text.join("\n")))) return;
    setIssue(
      await api<Issue>(path, "PUT", { revision: issue.revision, ...change }),
    );
  };
  const editable = writable && can(issue, "edit_fields");
  const edit = { label: "Edit", onSelect: () => setEditing(true) };
  const children = issue.children ?? [];
  const childrenDone = children.filter(
    (c) => c.statusCategory === "done",
  ).length;
  return (
    <div className="work-page work-issue-page">
      {!pane && <Breadcrumbs items={crumbs} />}
      <IssueHead
        issue={issue}
        pane={pane}
        editable={editable}
        onSave={(summary) => save({ summary })}
        onClose={onClose}
        actions={
          <div className="work-issue-actions">
            <button
              type="button"
              className="icon-button"
              aria-pressed={issue.watching}
              aria-label={issue.watching ? "Stop Watching" : "Watch"}
              title={issue.watching ? "Stop Watching" : "Watch"}
              onClick={() =>
                act(() =>
                  api(path + "/watchers", issue.watching ? "DELETE" : "POST"),
                )
              }
            >
              {issue.watching ? (
                <Eye size={18} aria-hidden="true" />
              ) : (
                <EyeOff size={18} aria-hidden="true" />
              )}
            </button>
            <ActionGroup
              target={issue.key}
              variant={pane ? "row" : "header"}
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
                ...(!pane && editable ? [edit] : []),
              ]}
              more={[
                ...(pane && editable ? [edit] : []),
                {
                  label: "Show Watchers",
                  onSelect: () => setShownPeople("watchers"),
                },
                {
                  label: "Show Voters",
                  onSelect: () => setShownPeople("voters"),
                },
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
                ...buttons.map((b) => ({
                  label: "Run Rule: " + b.name,
                  onSelect: () => void press(b),
                })),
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
      {ran && (
        <p className="work-note" role="status">
          {ran}
        </p>
      )}
      <NextStep
        issue={issue}
        fields={fields}
        people={people}
        blockers={blockersOf(links.list ?? [])}
        onDone={() => void load()}
        onError={setError}
      />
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
          <Description
            issue={issue}
            editable={editable}
            onSave={(description) => save({ description })}
          />
          {(issue.children?.length ?? 0) > 0 ||
          (writable && can(issue, "create") && level >= 0) ? (
            <Panel
              title="Child Issues"
              meta={
                children.length > 0
                  ? `${childrenDone} of ${children.length} done`
                  : undefined
              }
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
              {children.length === 0 ? (
                <p className="work-muted">None</p>
              ) : (
                <>
                  <progress
                    className="work-done-bar"
                    aria-label="Child issues done"
                    max={children.length}
                    value={childrenDone}
                  />
                  <IssueRows
                    rows={children}
                    edit={
                      editable
                        ? (row, column, shown) => (
                            <EditCell
                              row={row}
                              column={column}
                              onError={setError}
                              onChanged={() => void load()}
                            >
                              {shown}
                            </EditCell>
                          )
                        : undefined
                    }
                  />
                </>
              )}
            </Panel>
          ) : null}
          <Related issue={issue} writable={writable} links={links} />
          <Attachments issue={issue} writable={writable} />
          <Tabs
            label="Activity"
            active={tab}
            onChange={setTab}
            tabs={[
              { id: "all", label: "All" },
              { id: "comments", label: "Comments" },
              { id: "history", label: "History" },
              { id: "worklog", label: "Work Log" },
            ]}
          >
            <button
              type="button"
              className="work-quiet work-order"
              onClick={() => setNewest(!newest)}
            >
              <ArrowDownUp size={16} aria-hidden="true" />
              {newest ? "Newest First" : "Oldest First"}
            </button>
            {tab === "all" && (
              <AllActivity issue={issue} fields={fields} newest={newest} />
            )}
            {tab === "comments" && (
              <Comments
                issue={issue}
                newest={newest}
                writable={writable}
                draft={draft}
                onDraftUsed={() => setDraft(null)}
              />
            )}
            {tab === "history" && (
              <History issue={issue} fields={fields} newest={newest} />
            )}
            {tab === "worklog" && (
              <WorkLog
                issue={issue}
                writable={writable}
                newest={newest}
                onChange={load}
              />
            )}
          </Tabs>
        </div>
        <div className="work-issue-side">
          <Details
            issue={issue}
            project={project}
            people={people}
            parts={parts}
            types={types}
            fields={fields}
            onSaved={(i) => (i.hidden ? setNotFound(true) : setIssue(i))}
          />
          <RequestPanel issue={issue} />
          <ChangeReviewPanel issue={issue} writable={writable} />
          <MajorIncidentPanel issue={issue} writable={writable} />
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
      {shownPeople && (
        <IssuePeople
          issue={issue}
          who={shownPeople}
          onClose={() => setShownPeople("")}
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

/** Description is the issue's text, edited where it stands. */
function Description({
  issue,
  editable,
  onSave,
}: {
  issue: Issue;
  editable: boolean;
  onSave: (text: string) => Promise<void>;
}) {
  const [text, setText] = useState<string | null>(null);
  const [error, setError] = useState("");
  return (
    <Panel
      title="Description"
      action={
        editable &&
        text === null && (
          <button
            type="button"
            className="work-quiet"
            aria-label="Edit Description"
            onClick={() => setText(issue.description)}
          >
            Edit
          </button>
        )
      }
    >
      {text !== null ? (
        <>
          <RichText
            label="Description"
            value={text}
            onChange={setText}
            onImage={(f) => attachImage(issue, f)}
          />
          <ErrorBox error={error} />
          <div className="form-actions">
            <button type="button" onClick={() => setText(null)}>
              Cancel
            </button>
            <Button
              className="primary"
              onClick={async () => {
                setError("");
                try {
                  await onSave(text);
                  setText(null);
                } catch (e) {
                  setError(message(e));
                }
              }}
            >
              Save Description
            </Button>
          </div>
        </>
      ) : issue.description ? (
        <DocsMarkdown source={issue.description} view={issueView} />
      ) : (
        <p className="muted">No description.</p>
      )}
    </Panel>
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
      f.type !== "calculated" &&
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
        {can(issue, "change_reporter") && !issue.reporterCustomer && (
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
  newest,
  writable,
  draft,
  onDraftUsed,
}: {
  issue: Issue;
  newest: boolean;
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
    if (!can(issue, "add_comments")) return;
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
    // A rule or someone else may have commented since.
  }, [issue.key, issue.updatedAt]);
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
        inOrder(list, newest).map((c) => (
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
                    can(issue, "attach")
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
                    disabled={!writable || !can(issue, "add_comments")}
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
                <button type="button" onClick={() => setEditing(c)}>
                  Edit
                </button>
              )}
              {writable && c.canDelete && editing?.id !== c.id && (
                <Button
                  onClick={() =>
                    run(() => api("/work/comments/" + c.id, "DELETE"))
                  }
                >
                  Remove
                </Button>
              )}
            </div>
          </article>
        ))
      )}
      {writable && can(issue, "add_comments") && (
        <div className="work-form work-new-comment">
          <div className="work-wide">
            <RichText
              label="Add a Comment"
              hint="Mention someone with @username."
              value={body}
              onChange={setBody}
              onImage={
                can(issue, "attach")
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

/** inOrder is a list that Core gives oldest first, as the person reads it. */
const inOrder = <T,>(list: T[], newest: boolean) =>
  newest ? [...list].reverse() : list;

/** IssuePeople lists who hears of the issue's changes, or who voted for it. */
function IssuePeople({
  issue,
  who,
  onClose,
}: {
  issue: Issue;
  who: "watchers" | "voters";
  onClose: () => void;
}) {
  const [list, setList] = useState<{ userId: string; name: string }[] | null>(
    null,
  );
  const [error, setError] = useState("");
  useEffect(() => {
    api<{ userId: string; name: string }[]>(
      `/work/issues/${enc(issue.key)}/${who}`,
    )
      .then(setList)
      .catch((e) => setError(message(e)));
  }, [issue.key, who]);
  return (
    <Modal
      title={`${who === "watchers" ? "Watchers" : "Voters"} of ${issue.key}`}
      onClose={onClose}
    >
      <ErrorBox error={error} />
      {!list ? (
        !error && <LoadingPlaceholder label="Loading the list" />
      ) : list.length === 0 ? (
        <p className="muted">
          {who === "watchers"
            ? "Nobody watches this issue."
            : "Nobody voted for this issue."}
        </p>
      ) : (
        <ul className="work-lines">
          {list.map((w) => (
            <li key={w.userId}>
              <span className="work-who">
                <PersonMark id={w.userId} name={w.name} />
                <span aria-hidden="true">{w.name}</span>
              </span>
            </li>
          ))}
        </ul>
      )}
    </Modal>
  );
}

/** AllActivity reads the comments and the history as one list. Logged work
 * is in the history. */
function AllActivity({
  issue,
  fields,
  newest,
}: {
  issue: Issue;
  fields: WorkField[];
  newest: boolean;
}) {
  const [list, setList] = useState<
    { at: string; comment?: Comment; change?: Change }[] | null
  >(null);
  const [error, setError] = useState("");
  useEffect(() => {
    const path = `/work/issues/${enc(issue.key)}`;
    Promise.all([
      api<Comment[]>(path + "/comments"),
      api<Change[]>(path + "/history"),
    ])
      .then(([comments, changes]) =>
        setList(
          [
            ...changes.map((change) => ({ at: change.at, change })),
            ...comments.map((comment) => ({ at: comment.createdAt, comment })),
          ].sort((a, b) => Date.parse(a.at) - Date.parse(b.at)),
        ),
      )
      .catch((e) => setError(message(e)));
  }, [issue.key, issue.revision]);
  if (error) return <ErrorBox error={error} />;
  if (!list) return <LoadingPlaceholder label="Loading the activity" />;
  return (
    <ol className="work-history">
      {inOrder(list, newest).map((x, i) =>
        x.comment ? (
          <li key={x.comment.id} className="work-comment">
            <div className="work-comment-head">
              <strong>{x.comment.authorName}</strong> commented{" "}
              <Ago at={x.at} />
              {x.comment.visibility === "public" && <Badge>Public</Badge>}
              {x.comment.limit.kind && (
                <Badge>Only {x.comment.limit.name}</Badge>
              )}
            </div>
            <DocsMarkdown source={x.comment.body} view={issueView} />
          </li>
        ) : (
          <li key={i}>
            <ChangeLine change={x.change!} fields={fields} />
          </li>
        ),
      )}
    </ol>
  );
}

function History({
  issue,
  fields,
  newest,
}: {
  issue: Issue;
  fields: WorkField[];
  newest: boolean;
}) {
  const [list, setList] = useState<Change[] | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    api<Change[]>(`/work/issues/${enc(issue.key)}/history`)
      .then(setList)
      .catch((e) => setError(message(e)));
  }, [issue.key, issue.revision]);
  if (error) return <ErrorBox error={error} />;
  if (!list) return <LoadingPlaceholder label="Loading the history" />;
  return (
    <ol className="work-history">
      {inOrder(list, newest).map((c, i) => (
        <li key={i}>
          <ChangeLine change={c} fields={fields} />
        </li>
      ))}
    </ol>
  );
}

/** ChangeLine says one change of an issue in words. */
function ChangeLine({
  change: c,
  fields,
}: {
  change: Change;
  fields: WorkField[];
}) {
  const name = (f: string) =>
    f.startsWith("cf:")
      ? (fields.find((x) => x.id === f.split(":")[1])?.name ?? "A field")
      : (fieldNames[f] ?? f);
  return (
    <>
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
    </>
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
  newest,
  writable,
  onChange,
}: {
  issue: Issue;
  newest: boolean;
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
              {writable && w.canEdit && (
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
      {writable && can(issue, "log_work") && (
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
              {writable && a.canDelete && (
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
      {writable && can(issue, "attach") && (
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
