// What a service desk does for its customers beyond replies: raising a
// request for one, approvals they answer, and the wording of notices.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Badge, ErrorBox, Field, Modal } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { edited, ProjectScope } from "./ProjectScope";
import { call } from "../../files-portal/api";
import {
  defaultValues,
  filledFields,
  RequestFields,
  type RequestType,
} from "../../support/RequestForm";
import {
  can,
  issueHash,
  type Desk,
  type Issue,
  type Option,
  type Project,
  type Status,
} from "./model";

const enc = encodeURIComponent;

/** RaiseRequest raises a request for a customer with the portal's form. */
export function RaiseRequest({
  project,
  customers,
  orgId = "",
  onClose,
}: {
  project: Project;
  /** customers are the only ones to choose from: a company's, for example. */
  customers?: { value: string; label: string }[];
  /** orgId shares the request with an organisation. */
  orgId?: string;
  onClose: () => void;
}) {
  const [types, setTypes] = useState<RequestType[] | null>(null);
  const [type, setType] = useState<RequestType | null>(null);
  const [customer, setCustomer] = useState(customers?.[0]?.value ?? "");
  const [summary, setSummary] = useState("");
  const [description, setDescription] = useState("");
  const [values, setValues] = useState<Record<string, unknown>>({});
  const [answers, setAnswers] = useState<Record<string, unknown>>({});
  const [error, setError] = useState("");
  const pick = (t: RequestType | null) => {
    setType(t);
    setValues(t ? defaultValues(t) : {});
    setAnswers({});
  };
  useEffect(() => {
    call<{ requestTypes: RequestType[] }>(
      "/desks/" + enc(project.key),
      "GET",
      undefined,
      "/portal-api",
    )
      .then((d) => {
        setTypes(d.requestTypes);
        pick(d.requestTypes[0] ?? null);
      })
      .catch((e) => setError(message(e)));
  }, [project.key]);
  async function send() {
    if (!type) return;
    setError("");
    try {
      const r = await api<{ key: string }>(
        `/work/projects/${enc(project.key)}/requests`,
        "POST",
        {
          customer: customer.trim(),
          requestTypeId: type.id,
          summary,
          description,
          fields: filledFields(type, values),
          orgId,
          pluginValues: type.pluginForm ? answers : undefined,
        },
      );
      onClose();
      location.hash = issueHash(r.key);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title="Raise a Request" onClose={onClose} medium>
      {!types ? (
        error ? (
          <ErrorBox error={error} />
        ) : (
          <LoadingPlaceholder label="Loading the request types" />
        )
      ) : types.length === 0 ? (
        <p>This desk has no request types yet.</p>
      ) : (
        <div className="work-form">
          {customers ? (
            <Field label="Customer">
              <select
                value={customer}
                onChange={(e) => setCustomer(e.target.value)}
              >
                {customers.map((c) => (
                  <option key={c.value} value={c.value}>
                    {c.label}
                  </option>
                ))}
              </select>
            </Field>
          ) : (
            <Field
              label="Customer"
              required
              hint="The whole username or email address of someone who may use this desk."
            >
              <input
                value={customer}
                maxLength={254}
                autoComplete="off"
                onChange={(e) => setCustomer(e.target.value)}
              />
            </Field>
          )}
          <Field label="Request Type">
            <select
              value={type?.id ?? ""}
              onChange={(e) =>
                pick(types.find((t) => t.id === e.target.value) ?? null)
              }
            >
              {types.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Summary" required>
            <input
              value={summary}
              maxLength={255}
              onChange={(e) => setSummary(e.target.value)}
            />
          </Field>
          <Field label="Description">
            <textarea
              className="work-wide"
              rows={5}
              value={description}
              maxLength={32768}
              onChange={(e) => setDescription(e.target.value)}
            />
          </Field>
          {type && (
            <RequestFields
              type={type}
              values={values}
              onValues={setValues}
              answers={answers}
              onAnswers={setAnswers}
            />
          )}
          <ErrorBox error={error} />
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <Button
              className="primary"
              disabled={!type || !customer.trim() || !summary.trim()}
              onClick={send}
            >
              Raise Request
            </Button>
          </div>
        </div>
      )}
    </Modal>
  );
}

type CustomerApproval = {
  id: string;
  question: string;
  approverName: string;
  state: "waiting" | "approved" | "declined" | "withdrawn";
  note: string;
  askedByName: string;
  askedAt: string;
};
const approvalLabels: Record<CustomerApproval["state"], string> = {
  waiting: "Waiting",
  approved: "Approved",
  declined: "Declined",
  withdrawn: "Withdrawn",
};

/** CustomerApprovals asks the people who see a request on the portal to
 * approve something, and shows their answers. */
export function CustomerApprovals({ issue }: { issue: Issue }) {
  const [list, setList] = useState<CustomerApproval[]>([]);
  const [asking, setAsking] = useState(false);
  const [question, setQuestion] = useState("");
  const [person, setPerson] = useState("");
  const [error, setError] = useState("");
  const path = `/work/issues/${enc(issue.key)}/customer-approvals`;
  const editable = can(issue, "edit") && !issue.archived && !issue.deletedAt;
  useEffect(() => {
    api<CustomerApproval[]>(path)
      .then(setList)
      .catch((e) => setError(message(e)));
  }, [path]);
  if (!editable && list.length === 0) return null;
  return (
    <>
      <h3 className="work-small-title">Customer Approvals</h3>
      {list.length > 0 && (
        <ul className="work-list">
          {list.map((a) => (
            <li key={a.id}>
              <span className="work-summary">{a.question}</span>
              <Badge
                tone={
                  a.state === "approved"
                    ? "good"
                    : a.state === "declined"
                      ? "bad"
                      : "neutral"
                }
              >
                {approvalLabels[a.state]}
              </Badge>
              <span className="work-muted">
                {a.approverName}, asked {formatDateTime(a.askedAt)}
              </span>
              {a.note && <span>{a.note}</span>}
              {editable && a.state === "waiting" && (
                <Button
                  aria-label={`Withdraw the question to ${a.approverName}`}
                  onClick={async () => {
                    setError("");
                    try {
                      setList(await api(path + "/" + enc(a.id), "DELETE"));
                    } catch (e) {
                      setError(message(e));
                    }
                  }}
                >
                  Withdraw
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      <ErrorBox error={error} />
      {editable && !asking && (
        <div>
          <button type="button" onClick={() => setAsking(true)}>
            Ask for Approval
          </button>
        </div>
      )}
      {asking && (
        <Modal title="Ask for Approval" onClose={() => setAsking(false)}>
          <div className="work-form">
            <Field label="What They Approve" required>
              <textarea
                className="work-wide"
                rows={3}
                value={question}
                maxLength={1000}
                onChange={(e) => setQuestion(e.target.value)}
              />
            </Field>
            <Field
              label="Who"
              hint="A username or email address. Empty asks whoever raised the request."
            >
              <input
                value={person}
                maxLength={254}
                autoComplete="off"
                onChange={(e) => setPerson(e.target.value)}
              />
            </Field>
            <ErrorBox error={error} />
            <div className="form-actions">
              <button type="button" onClick={() => setAsking(false)}>
                Cancel
              </button>
              <Button
                className="primary"
                disabled={!question.trim()}
                onClick={async () => {
                  setError("");
                  try {
                    setList(await api(path, "POST", { question, person }));
                    setAsking(false);
                    setQuestion("");
                    setPerson("");
                  } catch (e) {
                    setError(message(e));
                  }
                }}
              >
                Ask
              </Button>
            </div>
          </div>
        </Modal>
      )}
    </>
  );
}

const noticeLabels: Record<string, string> = {
  created: "Issue Created",
  commented: "Comment Added",
  transitioned: "Status Changed",
  resolved: "Issue Resolved",
  updated: "Issue Changed",
  customer_reply: "Customer: New Reply",
  customer_status: "Customer: Status Changed",
  customer_resolved: "Customer: Resolved",
  customer_participant: "Customer: Added to a Request",
  customer_raised: "Customer: Request Raised for Them",
  customer_approval: "Customer: Approval Needed",
};
type NoticeText = { title: string; body: string };
type NoticeTexts = { texts: Record<string, NoticeText>; kinds: string[] };

/** NoticeWording gives a project's notices their own words. */
export function NoticeWording({ project }: { project: Project }) {
  const [data, setData] = useState<NoticeTexts | null>(null);
  const [saved, setSaved] = useState<NoticeTexts | null>(null);
  // take shows what Core has.
  const take = (d: NoticeTexts) => {
    setData(d);
    setSaved(d);
  };
  // An empty wording is the usual one.
  const worded = (d: NoticeTexts | null) =>
    Object.entries(d?.texts ?? {}).filter(([, t]) => t.title || t.body);
  const [kind, setKind] = useState("commented");
  const [error, setError] = useState("");
  const [said, setSaid] = useState("");
  const path = `/work/projects/${enc(project.key)}/notice-texts`;
  const admin = can(project, "administer") && !project.archivedAt;
  useEffect(() => {
    api<NoticeTexts>(path)
      .then(take)
      .catch((e) => setError(message(e)));
  }, [path]);
  if (!data) return <ErrorBox error={error} />;
  const text = data.texts[kind] ?? { title: "", body: "" };
  const set = (p: Partial<NoticeText>) =>
    setData({ ...data, texts: { ...data.texts, [kind]: { ...text, ...p } } });
  const fill = (s: string) =>
    s
      .replaceAll("{key}", project.key + "-1")
      .replaceAll("{summary}", "Printer on the second floor")
      .replaceAll("{actor}", "Alex Example")
      .replaceAll("{project}", project.name)
      .replaceAll("{status}", "In Progress");
  return (
    <Panel title="Wording">
      <ProjectScope
        project={project}
        changed={edited(worded(data), worded(saved))}
      />
      <p className="help-text">
        Empty fields keep the usual words. Use {"{key}"}, {"{summary}"},{" "}
        {"{actor}"}, {"{project}"} and {"{status}"} for the issue's own.
      </p>
      <div className="work-form">
        <Field label="Notice">
          <select value={kind} onChange={(e) => setKind(e.target.value)}>
            {data.kinds.map((k) => (
              <option key={k} value={k}>
                {noticeLabels[k] ?? k}
                {data.texts[k]?.title || data.texts[k]?.body
                  ? " (Changed)"
                  : ""}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Title">
          <input
            value={text.title}
            maxLength={200}
            disabled={!admin}
            onChange={(e) => set({ title: e.target.value })}
          />
        </Field>
        <Field label="Text">
          <textarea
            className="work-wide"
            rows={3}
            value={text.body}
            maxLength={1000}
            disabled={!admin}
            onChange={(e) => set({ body: e.target.value })}
          />
        </Field>
        {(text.title || text.body) && (
          <p className="work-note work-wide">
            Example: <strong>{fill(text.title) || "The usual title"}</strong>{" "}
            {fill(text.body)}
          </p>
        )}
        {admin && (
          <div>
            <Button
              className="primary"
              onClick={async () => {
                setError("");
                setSaid("");
                try {
                  take(
                    await api<NoticeTexts>(path, "PUT", {
                      texts: data.texts,
                      kinds: [],
                    }),
                  );
                  setSaid("Saved the wording.");
                } catch (e) {
                  setError(message(e));
                }
              }}
            >
              Save Wording
            </Button>
          </div>
        )}
        <p className="work-note" role="status">
          {said}
        </p>
        <ErrorBox error={error} />
      </div>
    </Panel>
  );
}

/** DeskExtras are the desk settings for announcements, answers and what
 * customers read for statuses. */
export function DeskExtras({
  desk: d,
  admin,
  statuses,
  onChange,
}: {
  desk: Desk;
  admin: boolean;
  statuses: Status[];
  onChange: (p: Partial<Desk>) => void;
}) {
  const names = d.statusNames ?? {};
  return (
    <>
      <fieldset className="work-fieldset" disabled={!admin}>
        <legend>Announcement</legend>
        <Field label="Text" hint="Shown over the desk's portal pages.">
          <input
            className="work-wide"
            value={d.announcement ?? ""}
            maxLength={500}
            onChange={(e) => onChange({ announcement: e.target.value })}
          />
        </Field>
        <div className="work-filters">
          <Field label="Shown As">
            <select
              value={d.announcementLevel ?? "info"}
              onChange={(e) =>
                onChange({
                  announcementLevel: e.target
                    .value as Desk["announcementLevel"],
                })
              }
            >
              <option value="info">Information</option>
              <option value="warning">Warning</option>
            </select>
          </Field>
          <Field label="Last Day" hint="Empty shows it until you remove it.">
            <input
              type="date"
              value={d.announcementUntil ?? ""}
              onChange={(e) => onChange({ announcementUntil: e.target.value })}
            />
          </Field>
        </div>
      </fieldset>
      <details className="work-fieldset">
        <summary>Customer Status Names</summary>
        <p className="help-text">
          What customers read in place of a status's own name. Empty keeps it.
        </p>
        <div className="work-filters">
          {statuses.map((s) => (
            <Field key={s.id} label={s.name}>
              <input
                value={names[s.id] ?? ""}
                maxLength={60}
                disabled={!admin}
                onChange={(e) =>
                  onChange({
                    statusNames: { ...names, [s.id]: e.target.value },
                  })
                }
              />
            </Field>
          ))}
        </div>
      </details>
    </>
  );
}

/** AssetOptions lists the assets a request form offers, under the names
 * customers know. */
export function AssetOptions({
  value,
  onChange,
}: {
  value: Option[];
  onChange: (list: Option[]) => void;
}) {
  const [q, setQ] = useState("");
  const [found, setFound] = useState<{ id: string; name: string }[]>([]);
  const [error, setError] = useState("");
  useEffect(() => {
    if (q.trim().length < 2) return setFound([]);
    const t = setTimeout(() => {
      api<{ items: { id: string; name: string }[] }>(
        "/inventory/assets?limit=20&q=" + enc(q.trim()),
      )
        .then((p) => {
          setFound(p.items ?? []);
          setError("");
        })
        .catch((e) => setError(message(e)));
    }, 300);
    return () => clearTimeout(t);
  }, [q]);
  return (
    <div className="work-wide">
      <p className="help-text">
        Customers choose only from these assets, by the names given here.
      </p>
      {value.map((o, i) => (
        <div key={o.id} className="work-lane-row">
          <Field label={`Asset ${i + 1} Name`}>
            <input
              value={o.value}
              maxLength={120}
              onChange={(e) =>
                onChange(
                  value.map((x) =>
                    x.id === o.id ? { ...x, value: e.target.value } : x,
                  ),
                )
              }
            />
          </Field>
          <button
            type="button"
            aria-label={`Remove ${o.value}`}
            onClick={() => onChange(value.filter((x) => x.id !== o.id))}
          >
            Remove
          </button>
        </div>
      ))}
      <Field label="Find an Asset">
        <input
          type="search"
          value={q}
          maxLength={200}
          onChange={(e) => setQ(e.target.value)}
        />
      </Field>
      <ErrorBox error={error} />
      <ul className="work-list" aria-label="Assets found">
        {found
          .filter((a) => !value.some((o) => o.id === a.id))
          .map((a) => (
            <li key={a.id}>
              <span className="work-summary">{a.name}</span>
              <button
                type="button"
                aria-label={`Offer ${a.name}`}
                onClick={() =>
                  onChange([...value, { id: a.id, value: a.name }])
                }
              >
                Offer
              </button>
            </li>
          ))}
      </ul>
    </div>
  );
}

type BreakdownItem = { summary: string; description: string };

/** BreakDown reviews the child issues AI suggests, and creates the ones the
 * person keeps. */
export function BreakDown({
  issue,
  items,
  types,
  onDone,
}: {
  issue: Issue;
  items: BreakdownItem[];
  types: { id: string; name: string }[];
  onDone: (created: number) => void;
}) {
  const [list, setList] = useState(() =>
    items.map((i) => ({ ...i, keep: true })),
  );
  const [typeId, setTypeId] = useState(types.length === 1 ? types[0].id : "");
  const [error, setError] = useState("");
  const kept = list.filter((i) => i.keep && i.summary.trim());
  if (items.length === 0)
    return <p className="work-note">The model suggested no child issues.</p>;
  return (
    <fieldset className="work-fieldset">
      <legend>Suggested Child Issues</legend>
      {list.map((x, i) => (
        <div key={i} className="work-form">
          <label className="check work-wide">
            <input
              type="checkbox"
              checked={x.keep}
              onChange={(e) =>
                setList(
                  list.map((y, j) =>
                    j === i ? { ...y, keep: e.target.checked } : y,
                  ),
                )
              }
            />
            Create Child {i + 1}
          </label>
          <Field label={`Child ${i + 1} Summary`}>
            <input
              className="work-wide"
              value={x.summary}
              maxLength={255}
              onChange={(e) =>
                setList(
                  list.map((y, j) =>
                    j === i ? { ...y, summary: e.target.value } : y,
                  ),
                )
              }
            />
          </Field>
          {x.description && (
            <p className="work-note work-wide">{x.description}</p>
          )}
        </div>
      ))}
      <Field label="Issue Type">
        <select value={typeId} onChange={(e) => setTypeId(e.target.value)}>
          {!typeId && <option value="">Choose a Type</option>}
          {types.map((t) => (
            <option key={t.id} value={t.id}>
              {t.name}
            </option>
          ))}
        </select>
      </Field>
      <ErrorBox error={error} />
      <div className="work-actions">
        <Button
          className="primary"
          disabled={kept.length === 0 || !typeId}
          onClick={async () => {
            setError("");
            const left = [...list];
            let done = 0;
            for (const x of kept) {
              try {
                await api("/work/issues", "POST", {
                  projectId: issue.projectId,
                  typeId,
                  parentId: issue.id,
                  summary: x.summary.trim(),
                  description: x.description,
                });
                done++;
                left[left.indexOf(x)] = { ...x, keep: false };
              } catch (e) {
                setError(message(e));
                setList(left);
                return;
              }
            }
            onDone(done);
          }}
        >
          {kept.length === 1
            ? "Create 1 Child Issue"
            : `Create ${kept.length} Child Issues`}
        </Button>
      </div>
    </fieldset>
  );
}
