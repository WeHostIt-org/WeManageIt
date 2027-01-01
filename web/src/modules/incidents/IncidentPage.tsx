import {
  useCallback,
  useContext,
  useEffect,
  useState,
  type FormEvent,
} from "react";
import { setPageExtra } from "../ai/assistant/store";
import { AIHelperButton } from "../ai/assistant/AIHelp";
import {
  BookOpen,
  Check,
  CheckCircle2,
  Eye,
  Pin,
  ShieldCheck,
  Wrench,
} from "lucide-react";
import { ErrorBox, Field, TableWrap } from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
} from "../../components/workspace";
import { api, message } from "../../lib/api";
import { InTenant } from "../../lib/in-tenant";
import { useLive } from "../../lib/live";
import WhatChanged from "../changes/WhatChanged";
import { incidentObjects } from "../changes/timeline";
import { RunbooksPanel } from "../runbooks/Panels";
import { runbookHash } from "../runbooks/model";
import { SeverityTag, StateText } from "./Incidents";
import {
  deliveryTone,
  deliveryWord,
  incidentHash,
  kindWord,
  states,
  stateWord,
  type Delivery,
  type Incident,
  type TimelineItem,
} from "./model";
import { formatDateTime } from "../../lib/datetime";

type Review = {
  state: string;
  owner?: string;
  dueAt: string | null;
  sections: Record<string, string>;
  statusPageIncidentId?: string;
  version: number;
};
type ActionItem = {
  id: string;
  title: string;
  owner?: string;
  dueOn?: string;
  state: string;
  externalUrl: string;
  priority: string;
  version: number;
};
type Page = {
  id: number;
  username?: string;
  alerter?: string;
  kind: string;
  event: string;
  step: number;
  state: string;
  delivery: Delivery;
  confirms: boolean;
  fellBack: boolean;
  due: string;
  deliveredAt: string | null;
  acknowledgedAt: string | null;
  attempts: number;
  error: string;
  sentAt: string | null;
};
type Proposal = {
  id: string;
  kind: string;
  rationale: string;
  state: string;
  proposedBy: string;
  decidedBy?: string;
  result?: string;
  createdAt: string;
};

const sections: [string, string][] = [
  ["summary", "Summary"],
  ["impact", "Impact"],
  ["trigger", "Trigger"],
  ["rootCause", "Root cause"],
  ["resolution", "Resolution"],
  ["wentWell", "What went well"],
  ["wentBadly", "What went badly"],
  ["lucky", "Where we were lucky"],
];

export default function IncidentPage({
  number,
  tab,
  list = "#Incidents",
}: {
  number: string;
  tab: string;
  /** The list it was opened from. */
  list?: string;
}) {
  const [i, setI] = useState<Incident | null>(null);
  const [error, setError] = useState("");
  const tenant = useContext(InTenant);
  const load = useCallback(() => {
    api<Incident>("/incidents/" + number)
      .then((x) => {
        setI(x);
        setError("");
      })
      .catch((e) => setError(message(e)));
  }, [number]);
  useEffect(() => {
    load();
  }, [load]);
  // Runbook runs started from it add to its timeline.
  useLive(["api:/incidents", "api:/runbook-runs"], load);
  // The assistant and its helpers see the incident that is open.
  useEffect(() => {
    setPageExtra("incidents/incidents", {
      item: { kind: "incident", id: number, name: "INC-" + number },
    });
    return () => setPageExtra("incidents/incidents", null);
  }, [number]);
  if (!i)
    return (
      <div className="workspace-page inc-page">
        <ResourceHeader title={"INC-" + number} meta="Loading…" />
        <ErrorBox error={error} />
      </div>
    );
  const can = (x: string) => i.can?.includes(x) ?? false;
  async function act(action: string) {
    try {
      setI(await api<Incident>(`/incidents/${i!.id}/${action}`, "POST", {}));
    } catch (e) {
      setError(message(e));
    }
  }
  const next =
    i.state === "triggered"
      ? ["acknowledge", "Acknowledge"]
      : i.state === "acknowledged"
        ? ["investigate", "Investigating"]
        : i.state === "investigating"
          ? ["mitigate", "Mitigated"]
          : i.state === "mitigated"
            ? ["resolve", "Resolve"]
            : ["reopen", "Reopen"];
  const tabs = [
    { id: "overview", label: "Overview" },
    { id: "timeline", label: "Timeline" },
    { id: "review", label: "Review" },
    {
      id: "pages",
      label: "Pages",
      badge: i.pages?.failed ? String(i.pages.failed) : undefined,
    },
    // The assistant's proposals and what they act on are the platform's.
    ...(tenant ? [] : [{ id: "proposals", label: "Proposals" }]),
  ];
  return (
    <div className="workspace-page inc-page">
      <ResourceHeader
        crumbs={[{ label: "Incidents", onClick: () => (location.hash = list) }]}
        title={`INC-${i.number}: ${i.title}`}
        kind={"SEV" + i.severity}
        meta={
          <>
            <SeverityTag severity={i.severity} /> <StateText incident={i} /> ·
            opened <Ago at={i.triggeredAt} /> from {i.source}
            {i.escalationPolicy && <> · policy {i.escalationPolicy}</>}
          </>
        }
        actions={
          <div className="inc-actions">
            {!tenant && (
              <>
                <AIHelperButton
                  helper={
                    i.state === "resolved"
                      ? "incident_review"
                      : "incident_summary"
                  }
                  node="incidents/incidents"
                  item={{ kind: "incident", id: number, name: "INC-" + number }}
                />
                <AIHelperButton
                  helper="docs_suggest"
                  node="incidents/incidents"
                  item={{ kind: "incident", id: number, name: "INC-" + number }}
                />
              </>
            )}
            {!tenant && i.state !== "resolved" && (
              <AIHelperButton
                helper="incident_status_update"
                node="incidents/incidents"
                item={{ kind: "incident", id: number, name: "INC-" + number }}
              />
            )}
            {can("acknowledge") && i.state !== "resolved" && (
              <button
                type="button"
                className="primary inc-sticky"
                onClick={() => act(next[0])}
              >
                {next[1]}
              </button>
            )}
            {can("resolve") &&
              i.state !== "resolved" &&
              next[0] !== "resolve" && (
                <button type="button" onClick={() => act("resolve")}>
                  <CheckCircle2 size={16} aria-hidden="true" /> Resolve
                </button>
              )}
            {can("resolve") && i.state === "resolved" && (
              <button type="button" onClick={() => act("reopen")}>
                Reopen
              </button>
            )}
          </div>
        }
      />
      <ol className="inc-stepper" aria-label="State">
        {states.map((s) => (
          <li
            key={s}
            aria-current={s === i.state ? "step" : undefined}
            className={
              states.indexOf(s) <= states.indexOf(i.state) ? "done" : ""
            }
          >
            {states.indexOf(s) <= states.indexOf(i.state) && (
              <Check size={14} aria-hidden="true" />
            )}
            {stateWord[s]}
          </li>
        ))}
      </ol>
      <ErrorBox error={error} />
      <Tabs
        label="Incident"
        tabs={tabs}
        active={tab}
        onChange={(t) => (location.hash = incidentHash(i.number, t))}
      >
        {tab === "overview" && <Overview i={i} />}
        {tab === "timeline" && <Timeline i={i} onChanged={load} />}
        {tab === "review" && <ReviewTab i={i} />}
        {tab === "pages" && <Pages i={i} />}
        {tab === "proposals" && <Proposals i={i} />}
      </Tabs>
    </div>
  );
}

function Overview({ i }: { i: Incident }) {
  const tenant = useContext(InTenant);
  return (
    <>
      <MetricStrip
        label="Incident"
        items={[
          {
            label: "Acknowledged",
            value: i.acknowledgedAt ? <Ago at={i.acknowledgedAt} /> : "Not yet",
            detail: i.acknowledgedBy,
          },
          {
            label: "Resolved",
            value: i.resolvedAt ? <Ago at={i.resolvedAt} /> : "Open",
            detail: i.resolveReason || undefined,
          },
          { label: "Signals", value: i.signalCount },
          {
            label: "Pages",
            value: i.pages ? `${i.pages.sent} sent` : "—",
            detail: i.pages?.failed ? `${i.pages.failed} failed` : undefined,
          },
        ]}
      />
      {i.summary && (
        <Panel title="Summary">
          <p className="inc-pre">{i.summary}</p>
        </Panel>
      )}
      {!tenant && (
        <>
          <Panel title="Affected" flush>
            <ul className="inc-list">
              {i.resources.length === 0 && <li>Nothing named yet</li>}
              {i.resources.map((r) => (
                <li key={r.kind + r.id}>
                  <span className="kind-tag">{r.kind}</span> {r.name || r.id}
                </li>
              ))}
            </ul>
          </Panel>
          <WhatChanged
            objects={incidentObjects(i.resources)}
            at={i.triggeredAt}
          />
        </>
      )}
      {i.notify && (
        <Panel title="From Notifications" flush>
          <ul className="inc-list">
            {i.notify.route && (
              <li>
                Opened by route <a href="#Routes">{i.notify.route}</a>
              </li>
            )}
            {i.notify.events.map((e) => (
              <li key={e.eventId + e.at}>
                <a href={`#Notification%20events?event=${e.eventId}`}>
                  {e.title || `Event #${e.eventId}`}
                </a>
                <small>
                  {" "}
                  {e.how === "rule" ? "opened it " : "joined "}
                  <Ago at={e.at} />
                  {e.resolvedAt && (
                    <>
                      {" "}
                      · resolved <Ago at={e.resolvedAt} />
                    </>
                  )}
                </small>
              </li>
            ))}
          </ul>
        </Panel>
      )}
      <Panel title="Responders" flush>
        <ul className="inc-list">
          {i.responders.length === 0 && <li>Nobody yet</li>}
          {i.responders.map((p) => (
            <li key={p.userId}>
              {p.username} <span className="kind-tag">{p.role}</span>
              {p.acknowledgedAt && (
                <small>
                  {" "}
                  acknowledged <Ago at={p.acknowledgedAt} />
                </small>
              )}
            </li>
          ))}
        </ul>
      </Panel>
      {!tenant && <RunbooksPanel query={"incident=" + i.id} incident={i.id} />}
      {i.runbooks && i.runbooks.length > 0 && (
        <Panel title="Runbook Links" flush>
          <ul className="inc-list">
            {i.runbooks.map((b) => (
              <li key={b.id}>
                <BookOpen size={14} aria-hidden="true" />{" "}
                {b.kind === "runbook" ? (
                  <a href={runbookHash(b.refId)}>{b.title}</a>
                ) : b.kind === "url" ? (
                  <a href={b.url} target="_blank" rel="noopener noreferrer">
                    {b.title}
                  </a>
                ) : (
                  <a
                    href={
                      "#" +
                      (b.kind === "flow"
                        ? "Flows"
                        : b.kind === "action"
                          ? "Actions"
                          : "Procedures")
                    }
                  >
                    {b.title} ({b.kind})
                  </a>
                )}
              </li>
            ))}
          </ul>
        </Panel>
      )}
    </>
  );
}

function Timeline({ i, onChanged }: { i: Incident; onChanged: () => void }) {
  const [items, setItems] = useState<TimelineItem[] | null>(null);
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  const load = useCallback(() => {
    api<{ items: TimelineItem[] }>(`/incidents/${i.id}/timeline`)
      .then((p) => setItems(p.items))
      .catch((e) => setError(message(e)));
  }, [i.id]);
  useEffect(load, [load]);
  async function add(e: FormEvent) {
    e.preventDefault();
    try {
      await api(`/incidents/${i.id}/notes`, "POST", { body: note });
      setNote("");
      load();
      onChanged();
    } catch (err) {
      setError(message(err));
    }
  }
  async function pin(id: number, pinned: boolean) {
    try {
      await api(`/incidents/${i.id}/events/${id}/pin`, "POST", { pinned });
      load();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <>
      <ErrorBox error={error} />
      {i.can?.includes("note") && (
        <form onSubmit={add} className="inc-form">
          <Field label="Add a note (Markdown)">
            <textarea
              rows={3}
              required
              value={note}
              onChange={(e) => setNote(e.target.value)}
            />
          </Field>
          <div className="form-actions">
            <button type="submit" className="primary">
              Add Note
            </button>
          </div>
        </form>
      )}
      <ol className="inc-timeline">
        {items?.map((t, n) => (
          <li key={n} className={"inc-tl-" + t.source}>
            <time dateTime={t.at}>{formatDateTime(t.at)}</time>
            <span className="kind-tag">{t.source}</span>
            <span>
              {t.title}
              {t.actor && <small> · {t.actor}</small>}
              {t.outcome && <small> · {t.outcome}</small>}
            </span>
            {t.event?.kind === "note" && (
              <p className="inc-pre">{t.event.body}</p>
            )}
            {t.event && i.can?.includes("note") && (
              <button
                type="button"
                className="ghost"
                aria-pressed={t.event.pinned}
                onClick={() => pin(t.event!.id, !t.event!.pinned)}
              >
                <Pin size={14} aria-hidden="true" />{" "}
                {t.event.pinned ? "Pinned" : "Pin"}
              </button>
            )}
          </li>
        ))}
      </ol>
    </>
  );
}

function ReviewTab({ i }: { i: Incident }) {
  const [review, setReview] = useState<Review | null>(null);
  const [missing, setMissing] = useState(false);
  const [items, setItems] = useState<ActionItem[]>([]);
  const [title, setTitle] = useState("");
  const [error, setError] = useState("");
  const load = useCallback(() => {
    api<Review>(`/incidents/${i.id}/review`)
      .then((r) => {
        setReview(r);
        setMissing(false);
      })
      .catch(() => setMissing(true));
    api<ActionItem[]>(`/incidents/${i.id}/action-items`)
      .then(setItems)
      .catch(() => {});
  }, [i.id]);
  useEffect(load, [load]);
  const editable = i.can?.includes("review") && review?.state !== "published";
  async function save() {
    try {
      setReview(
        await api<Review>(
          `/incidents/${i.id}/review`,
          "PUT",
          review ?? { sections: {}, version: 0 },
        ),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  async function publish(action: string) {
    try {
      setReview(
        await api<Review>(`/incidents/${i.id}/review/${action}`, "POST", {}),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  async function addItem(e: FormEvent) {
    e.preventDefault();
    try {
      await api(`/incidents/${i.id}/action-items`, "POST", { title });
      setTitle("");
      load();
    } catch (err) {
      setError(message(err));
    }
  }
  async function done(a: ActionItem) {
    try {
      await api(`/incidents/${i.id}/action-items/${a.id}`, "PATCH", {
        state: a.state === "done" ? "open" : "done",
        version: a.version,
      });
      load();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <>
      <ErrorBox error={error} />
      {missing && !review ? (
        <Panel title="Review">
          <p>
            Reviews open on their own when a SEV1 or SEV2 incident resolves.
          </p>
          {i.can?.includes("review") && (
            <button
              type="button"
              onClick={() => {
                setReview({
                  state: "draft",
                  dueAt: null,
                  sections: {},
                  version: 0,
                });
                setMissing(false);
              }}
            >
              Start a Review
            </button>
          )}
        </Panel>
      ) : (
        review && (
          <Panel
            title="Review"
            meta={
              <Status tone={review.state === "published" ? "good" : "neutral"}>
                {review.state.replace("_", " ")}
              </Status>
            }
          >
            {sections.map(([key, label]) => (
              <Field key={key} label={label}>
                <textarea
                  rows={3}
                  readOnly={!editable}
                  value={review.sections[key] ?? ""}
                  onChange={(e) =>
                    setReview({
                      ...review,
                      sections: { ...review.sections, [key]: e.target.value },
                    })
                  }
                />
              </Field>
            ))}
            <div className="form-actions">
              {editable && (
                <button type="button" onClick={save}>
                  Save Draft
                </button>
              )}
              {i.can?.includes("review") &&
                review.state !== "published" &&
                review.version > 0 && (
                  <button
                    type="button"
                    className="primary"
                    onClick={() => publish("publish")}
                  >
                    <ShieldCheck size={16} aria-hidden="true" /> Publish
                  </button>
                )}
              {i.can?.includes("review") && review.state === "published" && (
                <button type="button" onClick={() => publish("reopen")}>
                  Reopen Review
                </button>
              )}
            </div>
          </Panel>
        )
      )}
      <Panel title="Action Items" flush>
        <ul className="inc-list">
          {items.length === 0 && <li>No action items</li>}
          {items.map((a) => (
            <li key={a.id}>
              <label className="inc-check">
                <input
                  type="checkbox"
                  checked={a.state === "done"}
                  disabled={!i.can?.includes("review")}
                  onChange={() => done(a)}
                />{" "}
                {a.title}
              </label>
              {a.owner && <small> · {a.owner}</small>}
              {a.dueOn && <small> · due {a.dueOn}</small>}
              {a.externalUrl && (
                <>
                  {" "}
                  <a
                    href={a.externalUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                  >
                    ticket
                  </a>
                </>
              )}
            </li>
          ))}
        </ul>
        {i.can?.includes("review") && (
          <form onSubmit={addItem} className="inc-inline">
            <input
              aria-label="New action item"
              required
              maxLength={200}
              placeholder="New action item"
              value={title}
              onChange={(e) => setTitle(e.target.value)}
            />
            <button type="submit">
              <Wrench size={16} aria-hidden="true" /> Add
            </button>
          </form>
        )}
      </Panel>
    </>
  );
}

function Pages({ i }: { i: Incident }) {
  const [pages, setPages] = useState<Page[] | null>(null);
  useEffect(() => {
    api<Page[]>(`/incidents/${i.id}/pages`)
      .then(setPages)
      .catch(() => setPages([]));
  }, [i.id, i.version]);
  return (
    <Panel title="Pages" flush>
      <TableWrap>
        <table className="inc-table">
          <caption className="sr-only">Pages</caption>
          <thead>
            <tr>
              <th scope="col">To</th>
              <th scope="col">By</th>
              <th scope="col">Event</th>
              <th scope="col">State</th>
              <th scope="col">Last Error</th>
            </tr>
          </thead>
          <tbody>
            {pages?.map((p) => (
              <tr key={p.id}>
                <td>{p.username || p.alerter}</td>
                <td>{kindWord(p.kind)}</td>
                <td>
                  {p.event}
                  {p.step > 0 && ` (step ${p.step + 1})`}
                </td>
                <td>
                  <Status tone={deliveryTone[p.delivery]}>
                    {deliveryWord[p.delivery]}
                  </Status>
                  {p.delivery === "held" && (
                    <small> until {formatDateTime(p.due)}</small>
                  )}
                  {p.confirms && p.fellBack && (
                    <small> · no confirmation, next method used</small>
                  )}
                </td>
                <td>{p.error || "—"}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </Panel>
  );
}

function Proposals({ i }: { i: Incident }) {
  const [list, setList] = useState<Proposal[] | null>(null);
  useEffect(() => {
    api<Proposal[]>(`/incidents/${i.id}/proposals`)
      .then(setList)
      .catch(() => setList([]));
  }, [i.id, i.version]);
  return (
    <Panel title="Proposals" flush>
      <ul className="inc-list">
        {list?.length === 0 && (
          <li>
            No proposals. Automated responders propose actions here; a person
            answers each one in <a href="#Approvals">Approvals</a>.
          </li>
        )}
        {list?.map((p) => (
          <li key={p.id}>
            <Eye size={14} aria-hidden="true" /> <strong>{p.kind}</strong> by{" "}
            {p.proposedBy}: {p.rationale}{" "}
            <Status
              tone={
                p.state === "done"
                  ? "good"
                  : p.state === "waiting"
                    ? "warn"
                    : "neutral"
              }
            >
              {p.state}
            </Status>
            {p.decidedBy && <small> · {p.decidedBy}</small>}
          </li>
        ))}
      </ul>
    </Panel>
  );
}
