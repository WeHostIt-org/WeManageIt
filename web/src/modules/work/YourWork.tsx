import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Empty, ErrorBox, SectionTitle } from "../../components/ui";
import { Tabs } from "../../components/workspace";
import { workHash } from "../../lib/workroute";
import type { Mark, MyWork } from "./model";
import { ItemStar } from "./ProjectBadge";
import { ProjectCards } from "./Projects";
import { showShortcuts } from "./shortcuts";
import { useMarks, useWorkProjects } from "./store";
import { IssueTable, TabHead } from "./ui";
import "./work.css";

const markLabels = { board: "Board", filter: "Filter", dashboard: "Dashboard" };
const markHash = (m: Mark) =>
  m.kind === "board"
    ? workHash(m.projectKey, "board", { board: m.id })
    : `#Work ${m.kind}s?${m.kind}=${encodeURIComponent(m.id)}`;

/** YourWork is the person's recent projects, the boards, filters and
 * dashboards they starred or opened lately, then the open issues assigned
 * to them, the ones they watch and the ones they opened lately. */
export default function YourWork() {
  const [work, setWork] = useState<MyWork | null>(null);
  const [error, setError] = useState("");
  const [tab, setTab] = useState("assigned");
  const recent = (useWorkProjects() ?? [])
    .filter((p) => p.viewedAt)
    .sort((a, b) => Date.parse(b.viewedAt!) - Date.parse(a.viewedAt!))
    .slice(0, 4);
  // Starred ones come first and all show; the rest fill up to six.
  const marks = useMarks();
  const saved = marks.filter(
    (m, i) =>
      m.starred || i < Math.max(6, marks.filter((x) => x.starred).length),
  );
  useEffect(() => {
    api<MyWork>("/work/my-work")
      .then(setWork)
      .catch((e) => setError(message(e)));
  }, []);
  return (
    <div className="work-page">
      <SectionTitle
        helpDoc="work"
        eyebrow="WORK"
        title="Your Work"
        description="The projects and issues you work on."
        action={
          <button type="button" onClick={showShortcuts}>
            Keyboard Shortcuts
          </button>
        }
      />
      <ErrorBox error={error} />
      {!work ? (
        !error && <LoadingPlaceholder label="Loading your work" />
      ) : (
        <>
          <section className="work-page" aria-label="Recent Projects">
            <TabHead title="Recent Projects">
              <a className="button" href="#Work projects">
                View Projects
              </a>
            </TabHead>
            {recent.length === 0 ? (
              <p className="help-text">The projects you open show here.</p>
            ) : (
              <ProjectCards projects={recent} />
            )}
          </section>
          {saved.length > 0 && (
            <section className="work-page" aria-label="Starred and Recent">
              <TabHead title="Starred and Recent" />
              <ul className="work-rows">
                {saved.map((m) => (
                  <li key={m.kind + m.id}>
                    <ItemStar kind={m.kind} id={m.id} name={m.name} />
                    <a className="work-rows-main" href={markHash(m)}>
                      {m.name}
                    </a>
                    <span className="work-muted">
                      {markLabels[m.kind]}
                      {m.projectKey && " · " + m.projectKey}
                    </span>
                  </li>
                ))}
              </ul>
            </section>
          )}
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
            {tab === "assigned" && (
              <IssueTable
                rows={work.assigned}
                label="Issues assigned to you"
                empty={
                  <Empty title="Nothing Assigned to You">
                    Issues assigned to you that are not done show here.
                  </Empty>
                }
              />
            )}
            {tab === "watching" && (
              <IssueTable
                rows={work.watching}
                label="Issues you watch"
                empty={
                  <p className="help-text">
                    Issues you watch and that are not done show here. You watch
                    the issues you create.
                  </p>
                }
              />
            )}
            {tab === "viewed" && (
              <IssueTable
                rows={work.recent}
                label="Issues you opened lately"
                empty={
                  <p className="help-text">The issues you open show here.</p>
                }
              />
            )}
          </Tabs>
        </>
      )}
    </div>
  );
}
