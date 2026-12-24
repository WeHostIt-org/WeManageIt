// The customer portal: desks and their request catalogue, request forms
// with suggested articles, My Requests, a request's public conversation,
// files and rating, and the knowledge base. Everything people and other
// systems wrote is shown as text, never as markup.
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ErrorBox, Field } from "../components/ui";
import { LoadingPlaceholder } from "../components/Skeleton";
import { failure, message } from "../lib/api";
import { formatDateTime } from "../lib/datetime";
import {
  AccessibilityButton,
  HelpButton,
} from "../components/AccessibilityPanel";
import { call, Failure } from "../files-portal/api";
import "../modules/fileshare/fileshare.css";
import "./support.css";

type Option = { id: string; value: string };
type ShowWhen = { fieldId: string; equals: string };
type FormField = {
  fieldId: string;
  label: string;
  help: string;
  type: string;
  required: boolean;
  options: Option[];
  default?: unknown;
  showWhen?: ShowWhen;
};
type RequestType = {
  id: string;
  name: string;
  description: string;
  group: string;
  icon: string;
  fields: FormField[];
  pluginForm?: PluginForm;
};
/** A plugin's questions a request type adds; answers are checked by the
 * plugin and kept as text in the request's description. */
type PluginForm = {
  label: string;
  fields: {
    id: string;
    label: string;
    type: string;
    required?: boolean;
    hint?: string;
    placeholder?: string;
    options?: { value: string; label: string }[];
  }[];
};
type Desk = {
  key: string;
  name: string;
  intro: string;
  accent?: "default" | "calm" | "warm" | "plain";
  footer?: string;
  logo?: boolean;
  knowledge: boolean;
  csat: boolean;
  requestTypes: RequestType[];
};
type Brief = {
  key: string;
  summary: string;
  status: string;
  statusCategory: string;
  desk: string;
  mine: boolean;
  createdAt: string;
  updatedAt: string;
};
type Org = { id: string; name: string };
type Home = {
  name: string;
  customer: boolean;
  desks: Desk[];
  orgs: Org[];
  recent: Brief[];
};
type Comment = {
  id: string;
  body: string;
  author: string;
  agent: boolean;
  createdAt: string;
};
type FileRow = {
  id: string;
  name: string;
  contentType: string;
  size: number;
  createdAt: string;
};
type Request = Brief & {
  deskKey: string;
  description: string;
  requestType: string;
  reporter: string;
  org: string;
  orgId: string;
  resolved: boolean;
  canRate: boolean;
  rating: number | null;
  comments: Comment[];
  files: FileRow[];
  participants: { id: string; name: string }[];
  me: string;
};
type Article = {
  id: string;
  title: string;
  excerpt: string;
  body?: string;
};

const api = <T,>(path: string, method = "GET", body?: unknown) =>
  call<T>(path, method, body, "/portal-api");

/** route reads the hash: #/desks/KEY, #/desks/KEY/new/TYPE,
 * #/desks/KEY/articles/ID, #/requests and #/requests/KEY. */
function route() {
  return location.hash.replace(/^#\/?/, "").split("/").map(decodeURIComponent);
}
const go = (...parts: string[]) => {
  location.hash = "#/" + parts.map(encodeURIComponent).join("/");
};

export default function Support() {
  const [home, setHome] = useState<Home | null>(null);
  const [signedOut, setSignedOut] = useState(false);
  const [error, setError] = useState("");
  const [where, setWhere] = useState(route);
  const load = useCallback(async () => {
    try {
      setHome(await api<Home>("/me"));
      setSignedOut(false);
    } catch (e) {
      if ((e as Failure).status === 401) setSignedOut(true);
      else setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
    const update = () => {
      setWhere(route());
      window.scrollTo(0, 0);
    };
    addEventListener("hashchange", update);
    return () => removeEventListener("hashchange", update);
  }, [load]);
  useEffect(() => {
    document.title = "Support";
  }, []);
  if (signedOut) return <SignIn onDone={load} />;
  if (!home)
    return (
      <div className="fs-portal">
        <main className="fs-portal-main">
          <ErrorBox error={error} />
          {!error && <LoadingPlaceholder label="Loading support" inset />}
        </main>
      </div>
    );
  const [section, key, sub, id] = where;
  let page: React.ReactNode;
  if (section === "desks" && key && sub === "new" && id)
    page = <NewRequest deskKey={key} typeId={id} orgs={home.orgs} />;
  else if (section === "desks" && key && sub === "articles" && id)
    page = <ArticlePage deskKey={key} id={id} />;
  else if (section === "desks" && key) page = <DeskPage deskKey={key} />;
  else if (section === "requests" && key)
    page = <RequestPage requestKey={key} orgs={home.orgs} />;
  else if (section === "requests") page = <MyRequests orgs={home.orgs} />;
  else page = <HomePage home={home} />;
  return (
    <div className="fs-portal">
      <header className="fs-portal-top">
        <span className="fs-logo">
          <i aria-hidden="true" />
          Support
        </span>
        <nav aria-label="Support">
          <a href="#/" aria-current={!section ? "page" : undefined}>
            Help Centre
          </a>
          <a
            href="#/requests"
            aria-current={section === "requests" ? "page" : undefined}
          >
            My Requests
          </a>
        </nav>
        <span className="fs-right">
          <span className="fs-tools">
            <HelpButton />
            <AccessibilityButton />
          </span>
          {home.name}
          {!home.customer && <a href="/">WeManageIt</a>}
        </span>
      </header>
      <main className="fs-portal-main sd-main">{page}</main>
    </div>
  );
}

function HomePage({ home }: { home: Home }) {
  return (
    <>
      <h1>How Can We Help?</h1>
      {home.desks.length === 0 ? (
        <p className="panel-note">
          No help desk is open to you yet. Ask your contact to add you.
        </p>
      ) : (
        <div className="fs-share-cards">
          {home.desks.map((d) => (
            <article key={d.key} className="fs-share-card">
              <h2>
                <a href={"#/desks/" + encodeURIComponent(d.key)}>{d.name}</a>
              </h2>
              {d.intro && <p className="muted sd-text">{d.intro}</p>}
            </article>
          ))}
        </div>
      )}
      {home.recent.length > 0 && (
        <section aria-labelledby="sd-recent">
          <h2 id="sd-recent">Recent Requests</h2>
          <RequestList list={home.recent} />
        </section>
      )}
    </>
  );
}

function useDesk(deskKey: string) {
  const [desk, setDesk] = useState<Desk | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    setDesk(null);
    api<Desk>("/desks/" + encodeURIComponent(deskKey))
      .then(setDesk)
      .catch((e) => setError(message(e)));
  }, [deskKey]);
  return { desk, error };
}

function DeskPage({ deskKey }: { deskKey: string }) {
  const { desk, error } = useDesk(deskKey);
  const [q, setQ] = useState("");
  if (!desk)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading the help desk" inset />
    );
  const groups = new Map<string, RequestType[]>();
  for (const t of desk.requestTypes) {
    const g = t.group || "Requests";
    groups.set(g, [...(groups.get(g) || []), t]);
  }
  return (
    <div className={"sd-brand sd-accent-" + (desk.accent || "default")}>
      {desk.logo && (
        <img
          className="sd-desk-logo"
          src={"/portal-api/desks/" + encodeURIComponent(desk.key) + "/logo"}
          alt=""
        />
      )}
      <h1>{desk.name}</h1>
      {desk.intro && <p className="muted sd-text">{desk.intro}</p>}
      {desk.knowledge && (
        <section aria-labelledby="sd-kb">
          <h2 id="sd-kb">Search Help Articles</h2>
          <Field label="Search">
            <input
              type="search"
              value={q}
              maxLength={200}
              onChange={(e) => setQ(e.target.value)}
            />
          </Field>
          <Articles deskKey={desk.key} q={q} />
        </section>
      )}
      {[...groups.entries()].map(([g, list]) => (
        <section key={g} aria-label={g}>
          <h2>{g}</h2>
          <div className="fs-choices">
            {list.map((t) => (
              <a
                key={t.id}
                className="fs-choice"
                href={
                  "#/desks/" +
                  encodeURIComponent(desk.key) +
                  "/new/" +
                  encodeURIComponent(t.id)
                }
              >
                <strong>{t.name}</strong>
                {t.description && (
                  <span className="muted">{t.description}</span>
                )}
              </a>
            ))}
          </div>
        </section>
      ))}
      {desk.requestTypes.length === 0 && (
        <p className="panel-note">This help desk takes no requests yet.</p>
      )}
      {desk.footer && <p className="muted sd-text sd-footer">{desk.footer}</p>}
    </div>
  );
}

/** Articles lists the knowledge base's articles for q, as the person
 * types (after a short pause). */
function Articles({
  deskKey,
  q,
  title,
}: {
  deskKey: string;
  q: string;
  title?: string;
}) {
  const [list, setList] = useState<Article[]>([]);
  useEffect(() => {
    const t = setTimeout(() => {
      api<Article[]>(
        "/desks/" +
          encodeURIComponent(deskKey) +
          "/articles?q=" +
          encodeURIComponent(q.trim()),
      )
        .then(setList)
        .catch(() => setList([]));
    }, 300);
    return () => clearTimeout(t);
  }, [deskKey, q]);
  if (list.length === 0) return null;
  return (
    <div className="sd-articles" aria-live="polite">
      {title && <h3>{title}</h3>}
      <ul>
        {list.map((a) => (
          <li key={a.id}>
            <a
              href={
                "#/desks/" +
                encodeURIComponent(deskKey) +
                "/articles/" +
                encodeURIComponent(a.id)
              }
            >
              {a.title}
            </a>
            {a.excerpt && <span className="muted"> {a.excerpt}</span>}
          </li>
        ))}
      </ul>
    </div>
  );
}

function ArticlePage({ deskKey, id }: { deskKey: string; id: string }) {
  const [a, setA] = useState<Article | null>(null);
  const [error, setError] = useState("");
  const [said, setSaid] = useState("");
  useEffect(() => {
    api<Article>(
      "/desks/" +
        encodeURIComponent(deskKey) +
        "/articles/" +
        encodeURIComponent(id),
    )
      .then(setA)
      .catch((e) => setError(message(e)));
  }, [deskKey, id]);
  async function rate(helpful: boolean) {
    try {
      await api(
        "/desks/" +
          encodeURIComponent(deskKey) +
          "/articles/" +
          encodeURIComponent(id) +
          "/feedback",
        "POST",
        { helpful },
      );
      setSaid("Thank you for your feedback.");
    } catch (e) {
      setError(message(e));
    }
  }
  if (!a)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading the article" inset />
    );
  return (
    <article className="sd-article">
      <a href={"#/desks/" + encodeURIComponent(deskKey)}>
        Back to the help desk
      </a>
      <h1>{a.title}</h1>
      <div className="sd-text">{a.body}</div>
      <div className="sd-feedback">
        <span>Was this helpful?</span>
        <button onClick={() => void rate(true)}>Yes</button>
        <button onClick={() => void rate(false)}>No</button>
      </div>
      {said && <p role="status">{said}</p>}
      <ErrorBox error={error} />
    </article>
  );
}

/** shown says whether a conditional field shows for the values so far. */
function shown(f: FormField, values: Record<string, unknown>) {
  if (!f.showWhen) return true;
  const v = values[f.showWhen.fieldId];
  const text = Array.isArray(v) ? v.join(",") : v == null ? "" : String(v);
  return text === f.showWhen.equals;
}

function NewRequest({
  deskKey,
  typeId,
  orgs,
}: {
  deskKey: string;
  typeId: string;
  orgs: Org[];
}) {
  const { desk, error: loadError } = useDesk(deskKey);
  const type = desk?.requestTypes.find((t) => t.id === typeId);
  const [summary, setSummary] = useState("");
  const [description, setDescription] = useState("");
  const [values, setValues] = useState<Record<string, unknown>>({});
  const [orgId, setOrgId] = useState("");
  const [answers, setAnswers] = useState<Record<string, unknown>>({});
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const seeded = useRef("");
  useEffect(() => {
    if (!type || seeded.current === type.id) return;
    seeded.current = type.id;
    const start: Record<string, unknown> = {};
    for (const f of type.fields)
      if (f.default !== undefined && f.default !== null)
        start[f.fieldId] = f.default;
    setValues(start);
  }, [type]);
  if (!desk)
    return loadError ? (
      <ErrorBox error={loadError} />
    ) : (
      <LoadingPlaceholder label="Loading the form" inset />
    );
  if (!type) return <ErrorBox error="This request type is not available." />;
  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    const fields: Record<string, unknown> = {};
    for (const f of type!.fields)
      if (
        shown(f, values) &&
        values[f.fieldId] !== undefined &&
        values[f.fieldId] !== ""
      )
        fields[f.fieldId] = values[f.fieldId];
    try {
      const r = await api<Request>(
        "/desks/" + encodeURIComponent(deskKey) + "/requests",
        "POST",
        {
          requestTypeId: type!.id,
          summary,
          description,
          fields,
          orgId,
          pluginValues: type!.pluginForm ? answers : undefined,
        },
      );
      go("requests", r.key);
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <form className="sd-form" onSubmit={submit}>
      <a href={"#/desks/" + encodeURIComponent(deskKey)}>Back to {desk.name}</a>
      <h1>{type.name}</h1>
      {type.description && <p className="muted sd-text">{type.description}</p>}
      <ErrorBox error={error} />
      <Field label="Summary">
        <input
          value={summary}
          required
          maxLength={255}
          onChange={(e) => setSummary(e.target.value)}
        />
      </Field>
      {desk.knowledge && summary.trim().length >= 3 && (
        <Articles
          deskKey={deskKey}
          q={summary}
          title="These Articles May Help"
        />
      )}
      <Field label="Description">
        <textarea
          rows={6}
          value={description}
          maxLength={32768}
          onChange={(e) => setDescription(e.target.value)}
        />
      </Field>
      {type.fields
        .filter((f) => shown(f, values))
        .map((f) => (
          <FormInput
            key={f.fieldId}
            field={f}
            value={values[f.fieldId]}
            onChange={(v) => setValues({ ...values, [f.fieldId]: v })}
          />
        ))}
      {type.pluginForm && (
        <fieldset className="sd-form">
          <legend>{type.pluginForm.label}</legend>
          {type.pluginForm.fields.map((f) => {
            const label = f.label + (f.required ? "" : " (Optional)");
            const v = answers[f.id];
            const put = (x: unknown) => setAnswers({ ...answers, [f.id]: x });
            if (f.type === "boolean")
              return (
                <label key={f.id} className="check">
                  <input
                    type="checkbox"
                    checked={v === true}
                    onChange={(e) => put(e.target.checked)}
                  />
                  {f.label}
                </label>
              );
            return (
              <Field key={f.id} label={label} hint={f.hint || undefined}>
                {f.type === "select" ? (
                  <select
                    value={typeof v === "string" ? v : ""}
                    required={f.required}
                    onChange={(e) => put(e.target.value)}
                  >
                    <option value="">Choose</option>
                    {(f.options ?? []).map((o) => (
                      <option key={o.value} value={o.value}>
                        {o.label}
                      </option>
                    ))}
                  </select>
                ) : f.type === "textarea" ? (
                  <textarea
                    rows={4}
                    value={typeof v === "string" ? v : ""}
                    required={f.required}
                    maxLength={2000}
                    placeholder={f.placeholder}
                    onChange={(e) => put(e.target.value)}
                  />
                ) : (
                  <input
                    type={
                      f.type === "number"
                        ? "number"
                        : f.type === "email"
                          ? "email"
                          : f.type === "url"
                            ? "url"
                            : "text"
                    }
                    value={
                      typeof v === "string" || typeof v === "number"
                        ? String(v)
                        : ""
                    }
                    required={f.required}
                    maxLength={2000}
                    placeholder={f.placeholder}
                    onChange={(e) =>
                      put(
                        f.type === "number" && e.target.value !== ""
                          ? Number(e.target.value)
                          : e.target.value,
                      )
                    }
                  />
                )}
              </Field>
            );
          })}
        </fieldset>
      )}
      {orgs.length > 0 && (
        <Field label="Share With">
          <select value={orgId} onChange={(e) => setOrgId(e.target.value)}>
            <option value="">Only Me</option>
            {orgs.map((o) => (
              <option key={o.id} value={o.id}>
                {o.name}
              </option>
            ))}
          </select>
        </Field>
      )}
      <button className="primary" disabled={busy || !summary.trim()}>
        Send Request
      </button>
    </form>
  );
}

function FormInput({
  field: f,
  value,
  onChange,
}: {
  field: FormField;
  value: unknown;
  onChange: (v: unknown) => void;
}) {
  const label = f.label + (f.required ? "" : " (Optional)");
  const hint = f.help || undefined;
  switch (f.type) {
    case "select":
      return (
        <Field label={label} hint={hint}>
          <select
            value={(value as string) || ""}
            required={f.required}
            onChange={(e) => onChange(e.target.value)}
          >
            <option value="">Choose</option>
            {f.options.map((o) => (
              <option key={o.id} value={o.id}>
                {o.value}
              </option>
            ))}
          </select>
        </Field>
      );
    case "multiselect":
    case "checkbox": {
      const list = Array.isArray(value) ? (value as string[]) : [];
      return (
        <fieldset className="sd-checks">
          <legend>{label}</legend>
          {hint && <p className="help-text">{hint}</p>}
          {f.options.map((o) => (
            <label key={o.id} className="check">
              <input
                type="checkbox"
                checked={list.includes(o.id)}
                onChange={(e) =>
                  onChange(
                    e.target.checked
                      ? [...list, o.id]
                      : list.filter((x) => x !== o.id),
                  )
                }
              />
              {o.value}
            </label>
          ))}
        </fieldset>
      );
    }
    case "longtext":
      return (
        <Field label={label} hint={hint}>
          <textarea
            rows={4}
            value={(value as string) || ""}
            required={f.required}
            onChange={(e) => onChange(e.target.value)}
          />
        </Field>
      );
    case "number":
      return (
        <Field label={label} hint={hint}>
          <input
            type="number"
            value={value === undefined ? "" : String(value)}
            required={f.required}
            onChange={(e) =>
              onChange(
                e.target.value === "" ? undefined : Number(e.target.value),
              )
            }
          />
        </Field>
      );
    case "date":
      return (
        <Field label={label} hint={hint}>
          <input
            type="date"
            value={(value as string) || ""}
            required={f.required}
            onChange={(e) => onChange(e.target.value)}
          />
        </Field>
      );
    default:
      return (
        <Field label={label} hint={hint}>
          <input
            type={f.type === "url" ? "url" : "text"}
            value={(value as string) || ""}
            required={f.required}
            onChange={(e) => onChange(e.target.value)}
          />
        </Field>
      );
  }
}

function RequestList({ list }: { list: Brief[] }) {
  return (
    <ul className="sd-requests">
      {list.map((r) => (
        <li key={r.key}>
          <a href={"#/requests/" + encodeURIComponent(r.key)}>
            <span className="sd-key">{r.key}</span> {r.summary}
          </a>
          <span className="sd-meta">
            <span className={"sd-status sd-" + r.statusCategory}>
              {r.status}
            </span>
            <span className="muted">
              {r.desk} · Updated {formatDateTime(r.updatedAt)}
            </span>
          </span>
        </li>
      ))}
    </ul>
  );
}

function MyRequests({ orgs }: { orgs: Org[] }) {
  const [scope, setScope] = useState("all");
  const [list, setList] = useState<Brief[] | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    setList(null);
    api<Brief[]>("/requests?scope=" + scope)
      .then(setList)
      .catch((e) => setError(message(e)));
  }, [scope]);
  return (
    <>
      <h1>My Requests</h1>
      <div className="sd-scope" role="group" aria-label="Show">
        {[
          ["all", "All"],
          ["mine", "Raised By Me"],
          ["participant", "I Take Part In"],
          ...(orgs.length > 0 ? [["org", "Shared With My Organisation"]] : []),
        ].map(([v, l]) => (
          <button
            key={v}
            aria-pressed={scope === v}
            onClick={() => setScope(v)}
          >
            {l}
          </button>
        ))}
      </div>
      <ErrorBox error={error} />
      {!list ? (
        !error && <LoadingPlaceholder label="Loading your requests" inset />
      ) : list.length === 0 ? (
        <p className="panel-note">No requests yet.</p>
      ) : (
        <RequestList list={list} />
      )}
    </>
  );
}

function RequestPage({
  requestKey,
  orgs,
}: {
  requestKey: string;
  orgs: Org[];
}) {
  const [r, setR] = useState<Request | null>(null);
  const [error, setError] = useState("");
  const [reply, setReply] = useState("");
  const [busy, setBusy] = useState(false);
  const [rating, setRating] = useState(0);
  const [note, setNote] = useState("");
  const [person, setPerson] = useState("");
  const fileRef = useRef<HTMLInputElement>(null);
  const base = "/requests/" + encodeURIComponent(requestKey);
  const load = useCallback(() => {
    api<Request>(base)
      .then(setR)
      .catch((e) => setError(message(e)));
  }, [base]);
  useEffect(load, [load]);
  const orgName = useMemo(
    () => orgs.find((o) => o.id === r?.orgId)?.name || r?.org || "",
    [orgs, r],
  );
  if (!r)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading the request" inset />
    );
  async function act(f: () => Promise<Request | void>) {
    setBusy(true);
    setError("");
    try {
      await f();
      load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function leave(id: string) {
    setBusy(true);
    setError("");
    try {
      await api<void>(
        base + "/participants/" + encodeURIComponent(id),
        "DELETE",
      );
      go("requests");
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  async function attach(file: File) {
    const res = await fetch(
      "/portal-api" +
        base +
        "/attachments?name=" +
        encodeURIComponent(file.name),
      {
        method: "POST",
        credentials: "same-origin",
        headers: {
          "Content-Type": "application/octet-stream",
          "X-WMI-Request": "1",
        },
        body: file,
      },
    );
    const data = await res.json().catch(() => ({}));
    if (!res.ok)
      throw failure(data.error || "The file was not sent", data, res.headers);
    load();
  }
  return (
    <>
      <a href="#/requests">Back to My Requests</a>
      <h1>
        <span className="sd-key">{r.key}</span> {r.summary}
      </h1>
      <p className="sd-meta">
        <span className={"sd-status sd-" + r.statusCategory}>{r.status}</span>
        <span className="muted">
          {r.desk} · {r.requestType} · Raised by {r.reporter} on{" "}
          {formatDateTime(r.createdAt)}
        </span>
      </p>
      <ErrorBox error={error} />
      {r.description && (
        <div className="sd-text sd-description">{r.description}</div>
      )}
      {r.mine && orgs.length > 0 && (
        <Field label="Share With">
          <select
            value={r.orgId}
            disabled={busy}
            onChange={(e) =>
              void act(() =>
                api<Request>(base + "/share", "PUT", { orgId: e.target.value }),
              )
            }
          >
            <option value="">Only Me</option>
            {orgs.map((o) => (
              <option key={o.id} value={o.id}>
                {o.name}
              </option>
            ))}
          </select>
        </Field>
      )}
      {!r.mine && orgName && <p className="muted">Shared with {orgName}.</p>}
      {(r.mine || r.participants.length > 0) && (
        <section aria-labelledby="sd-participants">
          <h2 id="sd-participants">Participants</h2>
          {r.participants.length > 0 && (
            <ul className="sd-files">
              {r.participants.map((p) => (
                <li key={p.id} className="sd-meta">
                  <span>{p.name}</span>
                  {(r.mine || p.id === r.me) && (
                    <button
                      disabled={busy}
                      aria-label={r.mine ? "Remove " + p.name : undefined}
                      onClick={() =>
                        r.mine
                          ? void act(() =>
                              api<void>(
                                base +
                                  "/participants/" +
                                  encodeURIComponent(p.id),
                                "DELETE",
                              ),
                            )
                          : void leave(p.id)
                      }
                    >
                      {r.mine ? "Remove" : "Leave"}
                    </button>
                  )}
                </li>
              ))}
            </ul>
          )}
          {r.mine && (
            <form
              className="sd-reply"
              onSubmit={(e) => {
                e.preventDefault();
                void act(async () => {
                  await api<Request>(base + "/participants", "POST", {
                    person,
                  });
                  setPerson("");
                });
              }}
            >
              <Field
                label="Add Someone"
                hint="Username or email address. They see the request and may reply."
              >
                <input
                  value={person}
                  maxLength={254}
                  autoComplete="off"
                  onChange={(e) => setPerson(e.target.value)}
                />
              </Field>
              <button disabled={busy || !person.trim()}>Add Participant</button>
            </form>
          )}
        </section>
      )}
      <section aria-labelledby="sd-conversation">
        <h2 id="sd-conversation">Conversation</h2>
        {r.comments.length === 0 && (
          <p className="panel-note">No replies yet. We will let you know.</p>
        )}
        <ol className="sd-thread">
          {r.comments.map((c) => (
            <li key={c.id} className={c.agent ? "sd-agent" : undefined}>
              <span className="sd-who">
                {c.author}
                {c.agent && <span className="fs-kind">Support</span>}
                <span className="muted">{formatDateTime(c.createdAt)}</span>
              </span>
              <div className="sd-text">{c.body}</div>
            </li>
          ))}
        </ol>
        <form
          className="sd-reply"
          onSubmit={(e) => {
            e.preventDefault();
            void act(async () => {
              const out = await api<Request>(base + "/comments", "POST", {
                body: reply,
              });
              setReply("");
              return out;
            });
          }}
        >
          <Field label="Reply">
            <textarea
              rows={4}
              value={reply}
              maxLength={65536}
              onChange={(e) => setReply(e.target.value)}
            />
          </Field>
          <button className="primary" disabled={busy || !reply.trim()}>
            Send Reply
          </button>
        </form>
      </section>
      <section aria-labelledby="sd-files">
        <h2 id="sd-files">Files</h2>
        {r.files.length > 0 && (
          <ul className="sd-files">
            {r.files.map((f) => (
              <li key={f.id}>
                <a
                  href={
                    "/portal-api" +
                    base +
                    "/attachments/" +
                    encodeURIComponent(f.id)
                  }
                  download={f.name}
                >
                  {f.name}
                </a>
              </li>
            ))}
          </ul>
        )}
        <input
          ref={fileRef}
          type="file"
          hidden
          onChange={(e) => {
            const file = e.target.files?.[0];
            e.target.value = "";
            if (file) void act(() => attach(file));
          }}
        />
        <button disabled={busy} onClick={() => fileRef.current?.click()}>
          Attach a File
        </button>
      </section>
      {r.canRate && (
        <section aria-labelledby="sd-rate" className="sd-rate">
          <h2 id="sd-rate">How Did We Do?</h2>
          <fieldset className="sd-stars">
            <legend>Rating</legend>
            {[1, 2, 3, 4, 5].map((n) => (
              <label key={n} className="check">
                <input
                  type="radio"
                  name="sd-rating"
                  checked={rating === n}
                  onChange={() => setRating(n)}
                />
                {n}
              </label>
            ))}
          </fieldset>
          <Field label="Comment (Optional)">
            <textarea
              rows={2}
              value={note}
              maxLength={2000}
              onChange={(e) => setNote(e.target.value)}
            />
          </Field>
          <button
            className="primary"
            disabled={busy || rating === 0}
            onClick={() =>
              void act(() =>
                api<Request>(base + "/rating", "POST", {
                  rating,
                  comment: note,
                }),
              )
            }
          >
            Send Rating
          </button>
        </section>
      )}
      {r.rating !== null && (
        <p className="muted">
          You rated this request {r.rating} of 5. Thank you.
        </p>
      )}
    </>
  );
}

function SignIn({ onDone }: { onDone: () => void }) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const r = await fetch("/api/auth/login", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
        body: JSON.stringify({ username, password }),
      });
      const data = await r.json().catch(() => ({}));
      if (r.status === 202) {
        // A second factor: finish signing in on the main sign-in page.
        location.assign("/");
        return;
      }
      if (!r.ok) throw failure(data.error || "Sign-in failed", data, r.headers);
      onDone();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <div className="fs-portal">
      <form className="fs-signin" onSubmit={submit} aria-labelledby="sd-signin">
        <span className="fs-logo">
          <i aria-hidden="true" />
          Support
        </span>
        <h1 id="sd-signin">Sign In</h1>
        <p className="muted">Ask for help and follow your requests.</p>
        <ErrorBox error={error} />
        <Field label="Username Or Email">
          <input
            value={username}
            autoFocus
            autoComplete="username"
            onChange={(e) => setUsername(e.target.value)}
          />
        </Field>
        <Field label="Password">
          <input
            type="password"
            value={password}
            autoComplete="current-password"
            onChange={(e) => setPassword(e.target.value)}
          />
        </Field>
        <button className="primary" disabled={busy || !username || !password}>
          Sign In
        </button>
        <a href="/">Sign in with single sign-on</a>
      </form>
    </div>
  );
}
