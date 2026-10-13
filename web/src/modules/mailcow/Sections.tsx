import { useEffect, useMemo, useState, type FormEvent } from "react";
import { Play, RefreshCw } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field } from "../../components/ui";
import {
  MetricStrip,
  Panel,
  Status,
  type Tone,
} from "../../components/workspace";
import { base, str, type Ctx, type Row } from "./shared";
import { formatValue } from "./ResourceView";

type Overview = {
  version: string;
  containers: Row[];
  vmail: Row | null;
  domains: number;
  mailboxes: number;
  aliases: number;
  queue: number;
  quarantine: number;
  links: number;
  linkErrors: number;
  nearQuota: { username: string; percent: number }[];
  errors: string[];
};

export function OverviewSection({
  ctx,
  open,
}: {
  ctx: Ctx;
  open: (section: string, q?: string) => void;
}) {
  const [o, setO] = useState<Overview | null>(null),
    [error, setError] = useState("");
  async function load() {
    try {
      setO(await api<Overview>(`${base(ctx.server)}/overview`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setO(null);
    void load();
  }, [ctx.server.id]);
  const failed = (what: string) =>
    o?.errors.some((e) => e.startsWith(what + ":"));
  const count = (what: string, n: number | undefined) =>
    o && !failed(what) ? String(n ?? 0) : "Unknown";
  const down = (o?.containers ?? []).filter((c) => str(c.state) !== "running");
  return (
    <>
      <ErrorBox error={error} />
      <MetricStrip
        label="mailcow summary"
        items={[
          { label: "Version", value: o?.version || "Unknown" },
          { label: "Domains", value: count("domains", o?.domains) },
          { label: "Mailboxes", value: count("mailboxes", o?.mailboxes) },
          { label: "Aliases", value: count("aliases", o?.aliases) },
          { label: "Queued", value: count("mail queue", o?.queue) },
          { label: "Quarantined", value: count("quarantine", o?.quarantine) },
          {
            label: "Linked mailboxes",
            value: o ? String(o.links) : "Unknown",
            detail: o?.linkErrors ? `${o.linkErrors} failed` : undefined,
          },
        ]}
      />
      <Panel
        title="Needs attention"
        action={
          <button
            className="icon-button"
            aria-label="Reload overview"
            onClick={() => void load()}
          >
            <RefreshCw size={16} />
          </button>
        }
      >
        {!o && !error && <p className="muted">Reading mailcow…</p>}
        {o && (
          <ul className="mailcow-attention">
            {o.errors.map((e) => (
              <li key={e}>
                <Status tone="unknown">Not read: {e}</Status>
              </li>
            ))}
            {down.map((c) => (
              <li key={str(c.name)}>
                <Status tone="bad">
                  {str(c.name)} is {str(c.state) || "not running"}
                </Status>
              </li>
            ))}
            {o.linkErrors > 0 && (
              <li>
                <Status tone="bad">
                  {o.linkErrors} mailbox links failed to apply
                </Status>{" "}
                <button className="text-button" onClick={() => open("links")}>
                  Review links
                </button>
              </li>
            )}
            {o.nearQuota.map((b) => (
              <li key={b.username}>
                <Status tone="warn">
                  {b.username} uses {b.percent}% of its quota
                </Status>{" "}
                <button
                  className="text-button"
                  onClick={() => open("mailboxes", b.username)}
                >
                  Open
                </button>
              </li>
            ))}
            {o.queue > 0 && (
              <li>
                <Status tone="warn">
                  {o.queue} messages are waiting in the mail queue
                </Status>{" "}
                <button className="text-button" onClick={() => open("queue")}>
                  Open queue
                </button>
              </li>
            )}
            {o.errors.length +
              down.length +
              o.linkErrors +
              o.nearQuota.length ===
              0 &&
              o.queue === 0 && (
                <li>
                  <Status tone="good">
                    Containers are running and nothing is waiting
                  </Status>
                </li>
              )}
          </ul>
        )}
      </Panel>
      {o && o.containers.length > 0 && (
        <Panel title="Containers" flush>
          <div className="table-wrap">
            <table aria-label="mailcow containers">
              <thead>
                <tr>
                  <th>Container</th>
                  <th>State</th>
                  <th>Started</th>
                  <th>Image</th>
                </tr>
              </thead>
              <tbody>
                {o.containers.map((c) => (
                  <tr key={str(c.name)}>
                    <td className="mono">{str(c.name)}</td>
                    <td>
                      <Status
                        tone={str(c.state) === "running" ? "good" : "bad"}
                      >
                        {str(c.state) || "Unknown"}
                      </Status>
                    </td>
                    <td>
                      {formatValue(c.started_at, {
                        field: "started_at",
                        label: "",
                        format: "date",
                      })}
                    </td>
                    <td className="mono">{str(c.image) || "—"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
    </>
  );
}

export function LogsSection({ ctx }: { ctx: Ctx }) {
  const [log, setLog] = useState("postfix"),
    [count, setCount] = useState(200),
    [rows, setRows] = useState<Row[] | null>(null),
    [error, setError] = useState("");
  async function load() {
    setError("");
    try {
      const res = await api<Row[] | Row>(
        `${base(ctx.server)}/logs/${log}?count=${count}`,
      );
      setRows(Array.isArray(res) ? res : [res]);
    } catch (e) {
      setRows([]);
      setError(message(e));
    }
  }
  useEffect(() => {
    setRows(null);
    void load();
  }, [ctx.server.id, log, count]);
  const q = ctx.query.trim().toLowerCase();
  const shown = useMemo(
    () =>
      (rows ?? []).filter(
        (r) => !q || JSON.stringify(r).toLowerCase().includes(q),
      ),
    [rows, q],
  );
  const when = (r: Row) => {
    const t = Number(r.time ?? r.unix_time ?? r.datetime);
    return Number.isFinite(t) && t > 0
      ? new Date(t * 1000).toLocaleString()
      : str(r.time ?? r.datetime);
  };
  const text = (r: Row) =>
    str(r.message ?? r.msg) ||
    JSON.stringify(
      Object.fromEntries(
        Object.entries(r).filter(
          ([k]) => !["time", "unix_time", "datetime"].includes(k),
        ),
      ),
    );
  return (
    <Panel
      title="Logs"
      meta={rows ? `${shown.length} of ${rows.length} lines` : undefined}
      flush
      action={
        <div className="toolbar mailcow-actions">
          <select
            aria-label="Log"
            value={log}
            onChange={(e) => setLog(e.target.value)}
          >
            {ctx.catalog.logs.map((l) => (
              <option key={l}>{l}</option>
            ))}
          </select>
          <select
            aria-label="Lines"
            value={count}
            onChange={(e) => setCount(Number(e.target.value))}
          >
            {[100, 200, 500, 1000, 5000].map((n) => (
              <option key={n} value={n}>
                {n} lines
              </option>
            ))}
          </select>
          <button
            className="icon-button"
            aria-label="Reload log"
            onClick={() => void load()}
          >
            <RefreshCw size={16} />
          </button>
        </div>
      }
    >
      <ErrorBox error={error} />
      {rows === null && <p className="muted mailcow-pad">Reading the log…</p>}
      {shown.length > 0 && (
        <div className="table-wrap">
          <table aria-label={log + " log"} className="mailcow-log">
            <thead>
              <tr>
                <th>Time</th>
                {shown.some((r) => r.priority || r.type) && <th>Level</th>}
                <th>Message</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((r, i) => (
                <tr key={i}>
                  <td className="mailcow-nowrap">{when(r)}</td>
                  {shown.some((x) => x.priority || x.type) && (
                    <td>{str(r.priority ?? r.type)}</td>
                  )}
                  <td className="mono mailcow-wrap">{text(r)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Panel>
  );
}

type Check = {
  name: string;
  type: string;
  expected: string;
  found: string[];
  status: "ok" | "warn" | "bad";
  hint: string;
};

const checkTone: Record<Check["status"], Tone> = {
  ok: "good",
  warn: "warn",
  bad: "bad",
};

export function DnsCheck({
  ctx,
  domain: initial = "",
}: {
  ctx: Ctx;
  domain?: string;
}) {
  const [domain, setDomain] = useState(initial || ctx.domains[0] || ""),
    [checks, setChecks] = useState<Check[] | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function run() {
    if (!domain) return;
    setBusy(true);
    setError("");
    try {
      setChecks(
        (
          await api<{ checks: Check[] }>(
            `${base(ctx.server)}/dns/${encodeURIComponent(domain)}`,
          )
        ).checks,
      );
    } catch (e) {
      setChecks(null);
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  useEffect(() => {
    if (initial) void run();
  }, [initial]);
  return (
    <Panel
      title="DNS check"
      flush
      action={
        <div className="toolbar mailcow-actions">
          <select
            aria-label="Domain"
            value={domain}
            onChange={(e) => setDomain(e.target.value)}
          >
            {ctx.domains.map((d) => (
              <option key={d}>{d}</option>
            ))}
          </select>
          <button disabled={busy || !domain} onClick={() => void run()}>
            <Play size={16} />
            {busy ? "Checking…" : "Check"}
          </button>
        </div>
      }
    >
      <p className="muted mailcow-pad">
        Checks MX, SPF against the domain's relayhost, mailcow's DKIM key,
        DMARC, autodiscover and autoconfig (often caught by a proxied wildcard),
        the SRV record and reverse DNS, using WeManageIt's resolver.
      </p>
      <ErrorBox error={error} />
      {checks && (
        <div className="table-wrap">
          <table aria-label={"DNS checks for " + domain}>
            <thead>
              <tr>
                <th>Record</th>
                <th>Status</th>
                <th>Found</th>
                <th>Expected</th>
              </tr>
            </thead>
            <tbody>
              {checks.map((c) => (
                <tr key={c.type + c.name}>
                  <th scope="row" className="mono">
                    {c.name}
                    <small>{c.type}</small>
                  </th>
                  <td>
                    <Status tone={checkTone[c.status]}>
                      {c.status === "ok"
                        ? "OK"
                        : c.status === "warn"
                          ? "Check"
                          : "Wrong"}
                    </Status>
                    {c.hint && <small>{c.hint}</small>}
                  </td>
                  <td className="mono mailcow-wrap">
                    {c.found.length ? c.found.join("\n") : "—"}
                  </td>
                  <td className="mono mailcow-wrap">{c.expected || "—"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Panel>
  );
}

type ImportRow = {
  line: number;
  email: string;
  status: string;
  error: string;
  password?: string;
};

function ImportTool({ ctx }: { ctx: Ctx }) {
  const [csv, setCsv] = useState("email,name,quota\n"),
    [rows, setRows] = useState<ImportRow[] | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function run(dryRun: boolean) {
    setBusy(true);
    setError("");
    try {
      setRows(
        await api<ImportRow[]>(`${base(ctx.server)}/import/mailboxes`, "POST", {
          csv,
          dryRun,
        }),
      );
      if (!dryRun) ctx.refreshNames();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const tone = (s: string): Tone =>
    s === "created" || s === "ready"
      ? "good"
      : s === "exists"
        ? "neutral"
        : "bad";
  return (
    <Panel title="Import mailboxes from CSV">
      <p className="muted">
        A header row naming email (required), name, quota (MiB), password,
        active and force_pw_update. Rows without a password get a generated one,
        shown once below.
      </p>
      <ErrorBox error={error} />
      <Field label="CSV">
        <textarea
          className="mono"
          rows={8}
          value={csv}
          onChange={(e) => setCsv(e.target.value)}
        />
      </Field>
      <div className="form-actions">
        <button disabled={busy} onClick={() => void run(true)}>
          Check
        </button>
        <button
          className="primary"
          disabled={busy}
          onClick={() => void run(false)}
        >
          Import
        </button>
      </div>
      {rows && (
        <div className="table-wrap">
          <table aria-label="Import results">
            <thead>
              <tr>
                <th>Line</th>
                <th>Mailbox</th>
                <th>Result</th>
                <th>Password</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.line}>
                  <td>{r.line}</td>
                  <td className="mono">{r.email || "—"}</td>
                  <td>
                    <Status tone={tone(r.status)}>{r.status}</Status>
                    {r.error && <small>{r.error}</small>}
                  </td>
                  <td className="mono">{r.password || "—"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Panel>
  );
}

function PasswordTool({ ctx }: { ctx: Ctx }) {
  const [items, setItems] = useState(""),
    [force, setForce] = useState(true),
    [confirmText, setConfirm] = useState(""),
    [rows, setRows] = useState<
      { username: string; password?: string; error: string }[] | null
    >(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const list = items
    .split(/[\s,;]+/)
    .map((s) => s.trim())
    .filter(Boolean);
  async function run(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      setRows(
        await api(`${base(ctx.server)}/mailboxes/passwords`, "POST", {
          items: list,
          forceChange: force,
          confirm: confirmText,
        }),
      );
      setConfirm("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Panel title="Reset passwords">
      <form onSubmit={run}>
        <p className="muted">
          Sets a new generated password on each mailbox; their current passwords
          stop working.
        </p>
        <ErrorBox error={error} />
        <Field
          label="Mailboxes"
          hint="Addresses separated by spaces, commas or lines."
        >
          <textarea
            className="mono"
            rows={4}
            value={items}
            onChange={(e) => setItems(e.target.value)}
          />
        </Field>
        <label className="check mailcow-check">
          <input
            type="checkbox"
            checked={force}
            onChange={(e) => setForce(e.target.checked)}
          />
          Require a new password at next login
        </label>
        <Field label={`Type ${list.length} to confirm`}>
          <input
            value={confirmText}
            onChange={(e) => setConfirm(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button
            className="primary"
            type="submit"
            disabled={
              busy || !list.length || confirmText !== String(list.length)
            }
          >
            Reset {list.length || ""}
          </button>
        </div>
      </form>
      {rows && (
        <div className="table-wrap">
          <table aria-label="New passwords">
            <thead>
              <tr>
                <th>Mailbox</th>
                <th>New password</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.username}>
                  <td className="mono">{r.username}</td>
                  <td className="mono">
                    {r.password || <Status tone="bad">{r.error}</Status>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Panel>
  );
}

function Console({ ctx }: { ctx: Ctx }) {
  const [path, setPath] = useState("get/status/version"),
    [body, setBody] = useState(""),
    [result, setResult] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const reads = path
    .trim()
    .replace(/^\/?(api\/v1\/)?/, "")
    .startsWith("get/");
  async function run(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const res = await api<{ result: unknown }>(
        `${base(ctx.server)}/call`,
        "POST",
        {
          path,
          ...(reads ? {} : { body: JSON.parse(body || "null") }),
        },
      );
      setResult(JSON.stringify(res.result, null, 2));
    } catch (e) {
      setResult("");
      setError(
        e instanceof SyntaxError
          ? "Fix the JSON body: " + e.message
          : message(e),
      );
    } finally {
      setBusy(false);
    }
  }
  return (
    <Panel title="API console">
      <form onSubmit={run}>
        <p className="muted">
          Any call below /api/v1/ for what has no form here. Reads (get/) take
          no body; add/, edit/ and delete/ calls change mailcow and are recorded
          in Activity.
        </p>
        <ErrorBox error={error} />
        <Field label="Path" hint="Such as get/domain/all or edit/mailbox.">
          <input
            className="mono"
            value={path}
            onChange={(e) => setPath(e.target.value)}
            list="mailcow-paths"
          />
        </Field>
        <datalist id="mailcow-paths">
          {ctx.catalog.kinds.flatMap((k) =>
            [k.get, k.add, k.edit, k.delete]
              .filter(Boolean)
              .map((p) => <option key={k.id + p} value={p} />),
          )}
        </datalist>
        {!reads && (
          <Field
            label="Body (JSON)"
            hint='Edits take {"items": [...], "attr": {...}}; deletes a list of items.'
          >
            <textarea
              className="mono"
              rows={6}
              value={body}
              onChange={(e) => setBody(e.target.value)}
            />
          </Field>
        )}
        <div className="form-actions">
          <button className="primary" type="submit" disabled={busy}>
            {reads ? "Read" : "Send"}
          </button>
        </div>
      </form>
      {result && <pre className="mailcow-json">{result}</pre>}
    </Panel>
  );
}

export function ToolsSection({ ctx, tool }: { ctx: Ctx; tool: string }) {
  switch (tool) {
    case "passwords":
      return <PasswordTool ctx={ctx} />;
    case "dns":
      return <DnsCheck ctx={ctx} />;
    case "console":
      return <Console ctx={ctx} />;
  }
  return <ImportTool ctx={ctx} />;
}
