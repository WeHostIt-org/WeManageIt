import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { ErrorBox, Field } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { BreakDown } from "./Customers";
import {
  aiApi,
  can,
  issueHash,
  type AIHelper,
  type AIHelperResult,
  type Duplicate,
  type Issue,
} from "./model";

const helperLabels: Record<AIHelper, string> = {
  summary: "Summarise",
  suggest: "Suggest Assignee and Component",
  reply: "Draft Reply",
  explain: "Explain Alert",
  breakdown: "Break Down",
};

const enc = encodeURIComponent;

/** draftText is the text of an AI reply draft waiting to be placed in
 * the comment box, or null when there is none. */
export function draftText(
  draft: { text: string; n: number } | null | undefined,
): string | null {
  return draft && draft.text.trim() ? draft.text : null;
}

/** AIHelpers offers the AI helpers the person may use on an issue, and
 * possible duplicates, which need no AI. Answers are shown as plain text
 * and change nothing until the person applies them. */
export function AIHelpers({
  issue,
  childTypes,
  writable,
  onDraft,
  onSaved,
}: {
  issue: Issue;
  /** The issue types a child of this issue may have. */
  childTypes: { id: string; name: string }[];
  writable: boolean;
  onDraft: (text: string) => void;
  onSaved: (i: Issue) => void;
}) {
  const [helpers, setHelpers] = useState<AIHelper[]>([]);
  const [answer, setAnswer] = useState<AIHelperResult | null>(null);
  const [dups, setDups] = useState<Duplicate[] | null>(null);
  const [parts, setParts] = useState<
    { summary: string; description: string }[] | null
  >(null);
  const [said, setSaid] = useState("");
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    setAnswer(null);
    setDups(null);
    setParts(null);
    aiApi
      .helpers(issue.key)
      .then((r) => live && setHelpers(r.helpers ?? []))
      .catch(() => live && setHelpers([]));
    return () => {
      live = false;
    };
  }, [issue.key]);
  const shown = helpers.filter(
    (h) =>
      (writable || h === "summary" || h === "explain") &&
      (h !== "breakdown" || childTypes.length > 0),
  );
  async function run(h: AIHelper) {
    setError("");
    setBusy(h);
    setAnswer(null);
    setParts(null);
    setSaid("");
    try {
      if (h === "breakdown") {
        const b = await api<{
          items: { summary: string; description: string }[];
        }>(`/work/issues/${enc(issue.key)}/ai/breakdown`, "POST");
        setParts(b.items ?? []);
        return;
      }
      const a = await aiApi.run(issue.key, h);
      if (h === "reply") onDraft(a.text);
      setAnswer(a);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  async function apply() {
    if (!answer) return;
    setError("");
    const body: Record<string, unknown> = { revision: issue.revision };
    if (answer.assigneeId && answer.assigneeId !== issue.assigneeId)
      body.assigneeId = answer.assigneeId;
    const comps = issue.componentIds ?? [];
    if (answer.componentId && !comps.includes(answer.componentId))
      body.componentIds = [...comps, answer.componentId];
    try {
      onSaved(await api<Issue>(`/work/issues/${enc(issue.key)}`, "PUT", body));
      setAnswer(null);
    } catch (e) {
      setError(message(e));
    }
  }
  async function duplicates() {
    setError("");
    setBusy("duplicates");
    try {
      setDups(await aiApi.duplicates(issue.key));
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  const canApply =
    answer?.helper === "suggest" &&
    can(issue, "edit_fields") &&
    (!!answer.assigneeId || !!answer.componentId);
  return (
    <Panel title="Helpers">
      <div className="work-actions">
        {shown.map((h) => (
          <Button key={h} disabled={!!busy} onClick={() => run(h)}>
            {busy === h ? "Asking…" : helperLabels[h]}
          </Button>
        ))}
        <Button disabled={!!busy} onClick={duplicates}>
          Possible Duplicates
        </Button>
      </div>
      {shown.length === 0 && (
        <p className="help-text">
          AI helpers show here when an administrator allows AI for Work issues.
        </p>
      )}
      <ErrorBox error={error} />
      <p className="work-note" role="status">
        {said}
      </p>
      {parts && (
        <BreakDown
          issue={issue}
          items={parts}
          types={childTypes}
          onDone={(n) => {
            setParts(null);
            setSaid(
              n === 1 ? "Created 1 child issue." : `Created ${n} child issues.`,
            );
            onSaved(issue);
          }}
        />
      )}
      {answer && (
        <div className="work-ai-answer" role="status">
          <p className="work-ai-text">{answer.text}</p>
          {answer.helper === "suggest" && (
            <p className="work-note">
              Assignee: {answer.assigneeName || "no suggestion"}. Component:{" "}
              {answer.componentName || "no suggestion"}.
            </p>
          )}
          {answer.helper === "reply" && (
            <p className="work-note">
              The draft is in the comment box under Comments. It never draws on
              internal comments. Check it before you add it.
            </p>
          )}
          <p className="work-muted">
            {answer.model} ({answer.locality === "local" ? "Local" : "Cloud"})
            {answer.redacted ? ", secrets masked" : ""}
            {answer.internalLeftOut ? ", internal comments left out" : ""}. AI
            answers can be wrong.
          </p>
          {canApply && (
            <div className="work-actions">
              <Button className="primary" onClick={apply}>
                Apply Suggestion
              </Button>
            </div>
          )}
        </div>
      )}
      {dups &&
        (dups.length === 0 ? (
          <p className="work-note">No open issues look like this one.</p>
        ) : (
          <ul className="work-list" aria-label="Possible duplicates">
            {dups.map((d) => (
              <li key={d.key}>
                <a href={issueHash(d.key)}>{d.key}</a>{" "}
                <span className="work-summary">{d.summary}</span>{" "}
                <span className="work-muted">{d.statusName}</span>
              </li>
            ))}
          </ul>
        ))}
    </Panel>
  );
}

/** AskSearch turns a sentence into a WQL query, when AI may be used here.
 * The query goes to the editor; the person checks and runs it. */
export function AskSearch({ onQuery }: { onQuery: (wql: string) => void }) {
  const [allowed, setAllowed] = useState(false);
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [said, setSaid] = useState("");
  useEffect(() => {
    let live = true;
    aiApi
      .askAllowed()
      .then((r) => live && setAllowed((r.helpers ?? []).includes("ask")))
      .catch(() => undefined);
    return () => {
      live = false;
    };
  }, []);
  if (!allowed) return null;
  return (
    <form
      className="work-ask"
      onSubmit={async (e) => {
        e.preventDefault();
        if (!text.trim() || busy) return;
        setError("");
        setSaid("");
        setBusy(true);
        try {
          const a = await aiApi.ask(text);
          onQuery(a.wql);
          setSaid(
            a.problem
              ? `The query below needs a correction: ${a.problem}`
              : "The query is below. Check it, then choose Search; AI answers can be wrong.",
          );
        } catch (x) {
          setError(message(x));
        } finally {
          setBusy(false);
        }
      }}
    >
      <div className="work-toolbar">
        <Field
          label="Search in Your Own Words"
          hint="Your sentence and the names of your projects and statuses go to the AI provider your administrator set up. No issue does."
        >
          <input
            value={text}
            maxLength={500}
            onChange={(e) => setText(e.target.value)}
          />
        </Field>
        <Button type="submit" disabled={!text.trim() || busy}>
          {busy ? "Asking…" : "Ask"}
        </Button>
      </div>
      <ErrorBox error={error} />
      <p className="work-note" role="status">
        {said}
      </p>
    </form>
  );
}

/** ThreadDraft turns a pasted conversation (an email thread or chat) into
 * a summary and description for a new issue, when AI may propose here.
 * Nothing is created until the person creates the issue. */
export function ThreadDraft({
  project,
  onDraft,
}: {
  project: string;
  onDraft: (summary: string, description: string) => void;
}) {
  const [allowed, setAllowed] = useState(false);
  const [open, setOpen] = useState(false);
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [said, setSaid] = useState("");
  useEffect(() => {
    let live = true;
    setAllowed(false);
    if (!project) return;
    aiApi
      .threadAllowed(project)
      .then((r) => live && setAllowed((r.helpers ?? []).includes("thread")))
      .catch(() => live && setAllowed(false));
    return () => {
      live = false;
    };
  }, [project]);
  if (!allowed) return null;
  if (!open)
    return (
      <div className="work-actions">
        <Button onClick={() => setOpen(true)}>
          Turn a Thread Into an Issue
        </Button>
      </div>
    );
  return (
    <fieldset className="work-fieldset">
      <legend>Turn a Thread Into an Issue</legend>
      <Field
        label="Conversation"
        hint="Paste an email thread or chat, at most 20,000 characters. It is sent to the AI provider your administrator set up."
      >
        <textarea
          className="work-wide"
          value={text}
          maxLength={20000}
          onChange={(e) => setText(e.target.value)}
        />
      </Field>
      <ErrorBox error={error} />
      {said && (
        <p className="work-note" role="status">
          {said}
        </p>
      )}
      <div className="work-actions">
        <button type="button" onClick={() => setOpen(false)}>
          Close
        </button>
        <Button
          disabled={!text.trim() || busy}
          onClick={async () => {
            setError("");
            setSaid("");
            setBusy(true);
            try {
              const d = await aiApi.thread(project, text);
              onDraft(d.summary, d.description);
              setSaid(
                "The summary and description are filled in. Check them before you create the issue; AI answers can be wrong.",
              );
            } catch (e) {
              setError(message(e));
            } finally {
              setBusy(false);
            }
          }}
        >
          {busy ? "Drafting…" : "Draft Issue"}
        </Button>
      </div>
    </fieldset>
  );
}
