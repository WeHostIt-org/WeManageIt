import { lazy, Suspense, useState, type ReactNode } from "react";
import { AlarmClock, Flag, MessageSquare, ShieldCheck } from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ErrorBox } from "../../components/ui";
import { Ago, Tabs } from "../../components/workspace";
import { allIssuesHash, workHash } from "../../lib/workroute";
import { dayLabel, issueHash, type Mark } from "./model";
import { needsTitle, type Need } from "./needs";
import { ItemStar, ProjectBadge } from "./ProjectBadge";
import { useMarks, useWorkProjects } from "./store";
import { Today } from "./Today";
import { IssueRows } from "./ui";
import { useWorkNeeds } from "./useNeeds";
import "./work.css";

// The approval's own form, loaded when someone reviews one.
const Prompt = lazy(() =>
  import("../approvals/Approvals").then((m) => ({ default: m.Prompt })),
);

const markLabels = { board: "Board", filter: "Filter", dashboard: "Dashboard" };
const markHash = (m: Mark) =>
  m.kind === "board"
    ? workHash(m.projectKey, "board", { board: m.id })
    : `#Work ${m.kind}s?${m.kind}=${encodeURIComponent(m.id)}`;

/** Home is what the person needs to see first: what waits for them, their
 * day, their issues, then the projects, boards, filters and dashboards they
 * starred or opened lately. */
export default function Home({
  user,
  pages,
}: {
  /** user is the person's ID. */
  user: string;
  /** pages are the pages the person can open. */
  pages: readonly string[];
}) {
  const { needs, work, error, partial, reload } = useWorkNeeds(
    pages.includes("Approvals"),
  );
  const [tab, setTab] = useState("assigned");
  const projects = useWorkProjects();
  const recent = (projects ?? [])
    .filter((p) => p.viewedAt)
    .sort((a, b) => Date.parse(b.viewedAt!) - Date.parse(a.viewedAt!))
    .slice(0, 4);
  // Starred ones come first and all show; the rest fill up to six.
  const marks = useMarks();
  const saved = marks.filter(
    (m, i) =>
      m.starred || i < Math.max(6, marks.filter((x) => x.starred).length),
  );
  const lists = {
    assigned: [work?.assigned, "Nothing is assigned to you."],
    watching: [
      work?.watching,
      "You watch the issues you create, until they are done.",
    ],
    viewed: [work?.recent, "The issues you open show here."],
  } as const;
  const [rows, none] = lists[tab as "assigned"] ?? lists.assigned;
  return (
    <div className="work-page work-home">
      <div className="work-home-main">
        <header>
          <h1>{work || error ? needsTitle(needs.length) : "Home"}</h1>
          <p className="work-muted">
            {formatDate(new Date(), {
              weekday: "long",
              month: "long",
              day: "numeric",
            })}
          </p>
        </header>
        <ErrorBox error={error} />
        {partial && (
          <p className="work-muted" role="status">
            Your approvals or mentions could not be loaded.
          </p>
        )}
        {!work ? (
          !error && <LoadingPlaceholder label="Loading your work" />
        ) : (
          <>
            {needs.length > 0 && (
              <ul className="work-needs" aria-label="Needs You">
                {needs.slice(0, needsShown).map((n) => (
                  <NeedRow key={n.id} need={n} onDone={reload} />
                ))}
              </ul>
            )}
            {needs.length > needsShown && (
              <p className="work-muted">
                {needs.length - needsShown} more show here as you finish these.
              </p>
            )}
            <section aria-label="Your Issues">
              <div className="work-home-head">
                <h2>Your Issues</h2>
                <a className="button work-quiet" href={allIssuesHash()}>
                  All Issues
                </a>
              </div>
              <Tabs
                label="Your Issues"
                active={tab}
                onChange={setTab}
                tabs={[
                  {
                    id: "assigned",
                    label: "Assigned to Me",
                    badge: work.assigned.length,
                  },
                  {
                    id: "watching",
                    label: "Watching",
                    badge: work.watching.length,
                  },
                  { id: "viewed", label: "Viewed", badge: work.recent.length },
                ]}
              >
                {rows?.length ? (
                  <IssueRows rows={rows} />
                ) : (
                  <p className="help-text">{none}</p>
                )}
              </Tabs>
            </section>
          </>
        )}
      </div>
      <div className="work-home-side">
        <Today assigned={work?.assigned ?? []} user={user} pages={pages} />
        <section aria-label="Recent Projects">
          <div className="work-home-head">
            <h2>Recent Projects</h2>
            <a className="button work-quiet" href="#Work projects">
              View Projects
            </a>
          </div>
          {recent.length === 0 ? (
            projects && (
              <p className="help-text">The projects you open show here.</p>
            )
          ) : (
            <ul className="work-lines">
              {recent.map((p) => (
                <li key={p.id}>
                  <ProjectBadge projectKey={p.key} />
                  <span className="work-line-main">
                    <a href={workHash(p.key)}>{p.name}</a>
                    <small className="work-muted">
                      {p.open} open of {p.total}
                    </small>
                  </span>
                </li>
              ))}
            </ul>
          )}
        </section>
        {saved.length > 0 && (
          <section aria-label="Starred and Recent">
            <h2>Starred and Recent</h2>
            <ul className="work-lines">
              {saved.map((m) => (
                <li key={m.kind + m.id}>
                  <span className="work-line-main">
                    <a href={markHash(m)}>{m.name}</a>
                    <small className="work-muted">
                      {markLabels[m.kind]}
                      {m.projectKey && " · " + m.projectKey}
                    </small>
                  </span>
                  <ItemStar kind={m.kind} id={m.id} name={m.name} />
                </li>
              ))}
            </ul>
          </section>
        )}
      </div>
    </div>
  );
}

/** needsShown keeps a long list from hiding the person's issues. */
const needsShown = 8;

/** NeedRow is one thing that waits, with what settles it. */
function NeedRow({
  need: n,
  onDone,
}: {
  need: Need;
  onDone: () => Promise<void>;
}) {
  const [error, setError] = useState("");
  const [review, setReview] = useState(false);
  const act = async (run: () => Promise<unknown>) => {
    setError("");
    try {
      await run();
      await onDone();
    } catch (e) {
      setError(message(e));
    }
  };
  let Icon = ShieldCheck,
    tint = "green",
    title: string,
    detail: ReactNode,
    actions: ReactNode;
  if (n.kind === "approval") {
    const a = n.approval;
    // One with questions, or that wants a reason, opens in place.
    const plain = !a.soleAdmin && !Object.keys(a.form?.properties ?? {}).length;
    title = a.title || a.sourceName;
    detail = (
      <>
        {a.startedBy ? `${a.startedBy} asked` : "Asked"}{" "}
        <Ago at={a.createdAt} />
        {a.sourceName && a.sourceName !== a.title && `, for ${a.sourceName}`}
      </>
    );
    actions = plain ? (
      <>
        <Button
          className="primary"
          aria-label={`Approve ${title}`}
          onClick={() =>
            act(() =>
              api(`/approvals/${a.id}/approve`, "POST", { payload: {} }),
            )
          }
        >
          Approve
        </Button>
        <Button
          aria-label={`Decline ${title}`}
          onClick={() =>
            act(() => api(`/approvals/${a.id}/reject`, "POST", { message: "" }))
          }
        >
          Decline
        </Button>
      </>
    ) : (
      <button
        type="button"
        aria-expanded={review}
        aria-label={`Review ${title}`}
        onClick={() => setReview(!review)}
      >
        Review
      </button>
    );
  } else if (n.kind === "mention") {
    Icon = MessageSquare;
    tint = "blue";
    title = n.item.message || n.item.title;
    detail = (
      <>
        You were mentioned on {n.key} <Ago at={n.item.createdAt} />
      </>
    );
    const read = () => api(`/notifications/${n.item.id}/read`, "POST");
    actions = (
      <>
        <a
          className="button"
          href={n.item.link}
          aria-label={`Reply on ${n.key}`}
          onClick={() => void read().catch(() => {})}
        >
          Reply
        </a>
        <Button
          aria-label={`Mark the mention on ${n.key} as read`}
          onClick={() => act(read)}
        >
          Mark as Read
        </Button>
      </>
    );
  } else {
    const i = n.issue;
    Icon = n.kind === "late" ? AlarmClock : Flag;
    tint = n.kind === "late" ? "red" : "amber";
    title = i.summary;
    detail =
      n.kind === "late" ? (
        <>
          {i.key} was due{" "}
          {dayLabel(i.dueDate!, { month: "long", day: "numeric" })}.
        </>
      ) : (
        <>{i.key} is flagged as stuck.</>
      );
    actions = (
      <a
        className="button"
        href={issueHash(i.key)}
        aria-label={`Open ${i.key}`}
      >
        Open
      </a>
    );
  }
  return (
    <li>
      <span className={"work-need-icon tint-" + tint}>
        <Icon size={18} aria-hidden="true" />
      </span>
      <span className="work-line-main">
        <strong>{title}</strong>
        <span className="work-muted">{detail}</span>
      </span>
      <span className="work-actions">{actions}</span>
      {review && n.kind === "approval" && (
        <div className="work-need-more">
          <Suspense
            fallback={<LoadingPlaceholder label="Loading the approval" />}
          >
            <Prompt id={n.approval.id} onDone={() => void onDone()} />
          </Suspense>
        </div>
      )}
      {error && (
        <div className="work-need-more">
          <ErrorBox error={error} />
        </div>
      )}
    </li>
  );
}
