import { Fragment, useEffect, useState, type ReactNode } from "react";
import { ArrowRight, CircleAlert } from "lucide-react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { Badge, Field, Modal } from "../../components/ui";
import {
  boardApi,
  issueHash,
  resolutionLabels,
  resolutions,
  systemFieldLabels,
  type AvailableTransition,
  type Field as WorkField,
  type Issue,
  type Link,
  type Principal,
  type Transitions,
} from "./model";
import { nextOf, stepsOf, type Step } from "./steps";
import { CustomInput, StatusBadge } from "./ui";

const enc = encodeURIComponent;

/** NextStep is where the issue stands among its board's columns, with a
 * button for the next one and a list of every change the person may make. It
 * asks for what they need (a resolution, missing fields, a note for an
 * approval), and shows a status change waiting for an approval. */
export function NextStep({
  issue,
  fields,
  people,
  blockers,
  onDone,
  onError,
}: {
  issue: Issue;
  fields: WorkField[];
  people: Principal[];
  /** blockers are the open issues that block this one. */
  blockers: Link[];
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
  const [columns, setColumns] = useState<Step[]>([]);
  useEffect(() => {
    let current = true;
    boardApi
      .list(issue.projectKey)
      .then((boards) => {
        const board = boards.find((b) => !b.archived);
        if (current) setColumns(board?.config.columns ?? []);
      })
      .catch(() => {});
    return () => {
      current = false;
    };
  }, [issue.projectKey]);
  const { steps, at } = stepsOf(columns, issue.statusId);
  const track = at >= 0 && steps.length > 1 && (
    <ol className="work-track" aria-label="Progress">
      {steps.map((c, i) => (
        <li
          key={i}
          data-step={i < at ? "past" : i === at ? "here" : undefined}
          aria-current={i === at ? "step" : undefined}
        >
          <span>{c.name}</span>
        </li>
      ))}
    </ol>
  );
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
  const strip = (content: ReactNode) => (
    <section
      className="work-next"
      aria-label="Status"
      data-category={issue.statusCategory}
    >
      {track}
      {content}
      {blockers.length > 0 && (
        <p className="work-blocked">
          <CircleAlert size={16} aria-hidden="true" />
          <span>
            {blockers.map((l, i) => (
              <Fragment key={l.id}>
                {i > 0 && ", "}
                <a href={issueHash(l.issue.key)}>{l.issue.key}</a>
              </Fragment>
            ))}{" "}
            still {blockers.length === 1 ? "blocks" : "block"} this issue.
          </span>
        </p>
      )}
    </section>
  );
  const status = <StatusBadge row={issue} />;
  if (!data) return strip(status);
  const pending = data.pending[0];
  if (pending)
    return strip(
      <div className="work-pending" role="status">
        <Badge tone="warn">Waiting for Approval</Badge>
        <span>
          {pending.transitionName}, asked by {pending.requestedName}
        </span>
        <a className="button" href="#Approvals">
          Open Approvals
        </a>
        <Button onClick={() => withdraw(pending.id)}>Withdraw</Button>
      </div>,
    );
  if (data.transitions.length === 0) return strip(status);
  const next = nextOf(data.transitions, columns, issue.statusId);
  const choose = (t: AvailableTransition) => {
    if (t.toCategory === "done" || t.approval || t.missing.length > 0)
      setChosen(t);
    else return move(t);
  };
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
  return strip(
    <>
      <div className="work-next-actions">
        {!track && status}
        {next && (
          <Button className="primary" onClick={() => choose(next)}>
            <ArrowRight size={18} aria-hidden="true" />
            Move to {next.toName}
          </Button>
        )}
        <select
          className="work-status-select"
          aria-label="Change Status"
          value=""
          onChange={(e) => {
            const t = data.transitions.find((x) => x.id === e.target.value);
            if (t) void choose(t);
          }}
        >
          <option value="">Change Status</option>
          {data.transitions.map((t) => (
            <option key={t.id} value={t.id}>
              {t.name === t.toName ? t.name : `${t.name} (${t.toName})`}
            </option>
          ))}
        </select>
      </div>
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
    </>,
  );
}
