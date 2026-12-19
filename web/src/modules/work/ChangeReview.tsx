// The post-implementation review of a change request (WK6, WMI-1878),
// beside the issue: what the change achieved, recorded before it closes.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { Button } from "../../components/Button";
import { Badge, ErrorBox, Field } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { can, type Issue } from "./model";

export type ChangeReview = {
  outcome: "successful" | "issues" | "failed" | "backed_out";
  notes: string;
  reviewedBy: string;
  reviewedAt: string;
};

export type ChangeReviewView = { change: boolean; review: ChangeReview | null };

export const reviewOutcomes: [ChangeReview["outcome"], string][] = [
  ["successful", "Successful"],
  ["issues", "Successful With Issues"],
  ["failed", "Failed"],
  ["backed_out", "Backed Out"],
];

export const reviewLabel = (o: string) =>
  reviewOutcomes.find(([k]) => k === o)?.[1] ?? o;

const reviewPath = (key: string) =>
  `/api/work/issues/${encodeURIComponent(key)}/review`;

/** ChangeReviewPanel shows a change request's post-implementation review
 * and lets people who may edit the issue record it. Other issues show
 * nothing. */
export function ChangeReviewPanel({
  issue,
  writable,
}: {
  issue: Issue;
  writable: boolean;
}) {
  const [view, setView] = useState<ChangeReviewView | null>(null);
  const [editing, setEditing] = useState(false);
  const [outcome, setOutcome] = useState<ChangeReview["outcome"]>("successful");
  const [notes, setNotes] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    api<ChangeReviewView>(reviewPath(issue.key))
      .then(setView)
      .catch(() => setView(null));
  }, [issue.key, issue.statusId]);
  if (!view?.change) return null;
  const mayEdit = writable && can(issue, "edit");
  async function save() {
    setBusy(true);
    setError("");
    try {
      const next = await api<ChangeReviewView>(reviewPath(issue.key), "PUT", {
        outcome,
        notes,
      });
      setView(next);
      setEditing(false);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const r = view.review;
  return (
    <Panel title="Post-Implementation Review">
      {r && !editing && (
        <div>
          <Badge tone={r.outcome === "successful" ? "good" : "warn"}>
            {reviewLabel(r.outcome)}
          </Badge>
          {r.notes && <p className="work-pre">{r.notes}</p>}
          <p className="work-muted">
            Reviewed by {r.reviewedBy}, {formatDateTime(r.reviewedAt)}
          </p>
        </div>
      )}
      {!r && !editing && (
        <p className="help-text">
          Record how the change went before it is closed.
        </p>
      )}
      {editing && (
        <div>
          <Field label="Outcome" required>
            <select
              value={outcome}
              onChange={(e) =>
                setOutcome(e.target.value as ChangeReview["outcome"])
              }
            >
              {reviewOutcomes.map(([k, label]) => (
                <option key={k} value={k}>
                  {label}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Notes" hint="What happened, and what to do next time.">
            <textarea
              rows={4}
              maxLength={4000}
              value={notes}
              onChange={(e) => setNotes(e.target.value)}
            />
          </Field>
          <ErrorBox error={error} />
          <Button className="primary" onClick={save} busy={busy}>
            Save Review
          </Button>{" "}
          <Button onClick={() => setEditing(false)}>Cancel</Button>
        </div>
      )}
      {mayEdit && !editing && (
        <Button
          onClick={() => {
            setOutcome(r?.outcome ?? "successful");
            setNotes(r?.notes ?? "");
            setEditing(true);
          }}
        >
          {r ? "Change Review" : "Record Review"}
        </Button>
      )}
    </Panel>
  );
}
