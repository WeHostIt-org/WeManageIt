import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Empty, ErrorBox, SectionTitle } from "../../components/ui";
import { Panel } from "../../components/workspace";
import type { MyWork } from "./model";
import { IssueTable } from "./ui";
import "./work.css";

/** YourWork lists the open issues assigned to the person, the ones they
 * watch and the ones they opened lately, in projects they may browse. */
export default function YourWork() {
  const [work, setWork] = useState<MyWork | null>(null);
  const [error, setError] = useState("");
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
        description="Open issues assigned to you, issues you watch and issues you opened lately."
      />
      <ErrorBox error={error} />
      {!work ? (
        !error && <LoadingPlaceholder label="Loading your work" />
      ) : (
        <>
          <Panel
            title="Assigned to You"
            meta={String(work.assigned.length)}
            flush
          >
            <IssueTable
              rows={work.assigned}
              label="Issues assigned to you"
              empty={
                <Empty title="Nothing Assigned to You">
                  Issues assigned to you that are not done show here.
                </Empty>
              }
            />
          </Panel>
          <Panel title="Watching" meta={String(work.watching.length)} flush>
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
          </Panel>
          <Panel title="Recent" meta={String(work.recent.length)} flush>
            <IssueTable
              rows={work.recent}
              label="Issues you opened lately"
              empty={
                <p className="help-text">The issues you open show here.</p>
              }
            />
          </Panel>
        </>
      )}
    </div>
  );
}
