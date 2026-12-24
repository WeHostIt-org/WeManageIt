// Check One Person: whether a person may do an operation, and the rule that
// says so (GET /iam/users/{id}/trace). Nothing is run.
import { useEffect, useMemo, useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import "../../components/section-filter.css";

type Operation = { method: string; path: string; title: string };
type Trace = {
  username: string;
  role: string;
  allowed: boolean;
  rule: string;
  reason: string;
  sources: string[];
  ways: string[];
  notes: string[];
};
type Named = { id: string; name?: string; username?: string; title?: string };

export const ruleTitles: Record<string, string> = {
  status: "Account Status",
  role: "Role",
  right: "Right",
  permission: "Permission",
  workspace: "Workspace Role",
  list: "Filtered List",
  separation: "Separation of Duties",
  "resource-mode": "Resource Mode",
  refused: "Refused",
};

// pathParts are the {parts} of an operation's path, each with the list it
// can be picked from: the path before it, when that is an operation too.
export function pathParts(op: Operation, ops: Operation[]) {
  return [...op.path.matchAll(/\{([^}.]+)(\.\.\.)?\}/g)].map((m) => {
    const before = op.path.slice(0, m.index).replace(/\/$/, "");
    const listed =
      !before.includes("{") &&
      ops.some((o) => o.method === "GET" && o.path === before);
    return { part: m[0], name: m[1], list: listed ? before : "" };
  });
}
export const fillPath = (path: string, values: Record<string, string>) =>
  Object.entries(values).reduce(
    (p, [part, value]) => p.replace(part, value.trim()),
    path,
  );
const label = (name: string) =>
  name === "id" ? "Which One" : name.charAt(0).toUpperCase() + name.slice(1);

export function AccessTrace({
  op,
  ops,
  people,
}: {
  op: Operation;
  ops: Operation[];
  people: { id: string; username: string }[];
}) {
  const parts = useMemo(() => pathParts(op, ops), [op, ops]);
  const [person, setPerson] = useState("");
  const [values, setValues] = useState<Record<string, string>>({});
  const [lists, setLists] = useState<Record<string, Named[]>>({});
  const [result, setResult] = useState<Trace | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    setResult(null);
    setLists({});
    // Parts that are not IDs seldom change the answer, so they start filled.
    setValues(
      Object.fromEntries(
        parts.map((p) => [p.part, p.name === "id" || p.list ? "" : p.name]),
      ),
    );
    for (const p of parts)
      if (p.list)
        api<Named[] | { items?: Named[] }>(p.list.replace(/^\/api/, ""))
          .then((r) => {
            const items = Array.isArray(r) ? r : (r.items ?? []);
            if (live && items.length && items[0].id)
              setLists((l) => ({ ...l, [p.part]: items }));
          })
          .catch(() => {});
    return () => {
      live = false;
    };
  }, [op, parts]);
  const ready = person && parts.every((p) => values[p.part]?.trim());
  async function check(e: FormEvent) {
    e.preventDefault();
    setError("");
    try {
      setResult(
        await api<Trace>(
          `/iam/users/${person}/trace?method=${op.method}&path=${encodeURIComponent(fillPath(op.path, values))}`,
        ),
      );
    } catch (err) {
      setResult(null);
      setError(message(err));
    }
  }
  return (
    <Panel title="Check One Person">
      <form className="identity-form-grid" onSubmit={check}>
        <Field label="Person">
          <select
            value={person}
            onChange={(e) => {
              setPerson(e.target.value);
              setResult(null);
            }}
          >
            <option value="">Choose…</option>
            {people.map((p) => (
              <option key={p.id} value={p.id}>
                {p.username}
              </option>
            ))}
          </select>
        </Field>
        {parts.map((p) => {
          const set = (v: string) => {
            setValues({ ...values, [p.part]: v });
            setResult(null);
          };
          return (
            <Field key={p.part} label={label(p.name)}>
              {lists[p.part] ? (
                <select
                  value={values[p.part] ?? ""}
                  onChange={(e) => set(e.target.value)}
                >
                  <option value="">Choose…</option>
                  {lists[p.part].map((x) => (
                    <option key={x.id} value={x.id}>
                      {x.name || x.username || x.title || x.id}
                    </option>
                  ))}
                </select>
              ) : (
                <input
                  value={values[p.part] ?? ""}
                  placeholder={p.name === "id" ? "Its ID" : undefined}
                  onChange={(e) => set(e.target.value)}
                />
              )}
            </Field>
          );
        })}
        <div className="form-actions identity-wide">
          <button className="primary" disabled={!ready}>
            Check Access
          </button>
        </div>
      </form>
      <ErrorBox error={error} />
      {result && <TraceResult trace={result} />}
    </Panel>
  );
}

export function TraceResult({ trace: t }: { trace: Trace }) {
  return (
    <div className="access-trace" role="status">
      <p>
        <Status tone={t.allowed ? "good" : "bad"}>
          {t.username} {t.allowed ? "is allowed" : "is denied"}
        </Status>
      </p>
      <p>
        <strong>
          {t.rule === "none"
            ? "No rule allows it."
            : `Decided by ${ruleTitles[t.rule] ?? t.rule}.`}
        </strong>{" "}
        {t.reason}
      </p>
      {t.sources.length > 0 && (
        <>
          <h3>{t.allowed ? "Where It Comes From" : "What They Have Now"}</h3>
          <ul>
            {t.sources.map((s) => (
              <li key={s}>{s}</li>
            ))}
          </ul>
        </>
      )}
      {t.ways.length > 0 && (
        <>
          <h3>Any of These Would Allow It</h3>
          <ul>
            {t.ways.map((s) => (
              <li key={s}>{s}</li>
            ))}
          </ul>
        </>
      )}
      {t.notes.map((n) => (
        <p key={n} className="muted">
          {n}
        </p>
      ))}
    </div>
  );
}
