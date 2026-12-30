// A tenant's data as a whole (docs/TENANTS.md, "A Tenant's Data"): its
// health, copies of what it has, erasing it once it is archived, and making
// a tenant of a copy from another WeManageIt.
import { useEffect, useState, type FormEvent } from "react";
import { Download, Upload } from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { useFormErrors } from "../../lib/formErrors";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  StateIcon,
  TableWrap,
} from "../../components/ui";
import { Ago, Facts, bytes } from "../../components/workspace";
import {
  copyHolds,
  copyTitle,
  healthTone,
  type ImportCheck,
  type Imported,
  type TenantCopy,
  type TenantErasure,
  type TenantHealth,
  type TenantRecord,
} from "./types";

const plural = (n: number, one: string, many: string) =>
  n.toLocaleString() + " " + (n === 1 ? one : many);

export function HealthPanel({ base }: { base: string }) {
  const [health, setHealth] = useState<TenantHealth | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const load = async (now = false) => {
    setBusy(true);
    try {
      setHealth(
        await api<TenantHealth>(base + "/health" + (now ? "?now=1" : "")),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  };
  useEffect(() => {
    void load();
  }, [base]);
  return (
    <section className="panel tenancy-panel" aria-labelledby="health-title">
      <div className="tenancy-panel-head">
        <div>
          <h2 id="health-title">Health</h2>
          <p className="muted">
            Worked out every hour
            {health && (
              <>
                , last <Ago at={health.checkedAt} />
              </>
            )}
          </p>
        </div>
        <button type="button" disabled={busy} onClick={() => void load(true)}>
          Check Now
        </button>
      </div>
      <ErrorBox error={error} />
      {!health ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : (
        <div className="tenant-health">
          <p className={"tenant-score score-" + healthTone(health.score)}>
            <strong>{health.score}</strong> of 100
          </p>
          {health.findings.length === 0 ? (
            <p>
              <StateIcon state="good" /> Nothing takes points off.
            </p>
          ) : (
            <ul aria-label="What takes points off">
              {health.findings.map((f, i) => (
                <li key={i}>
                  <b>{f.points ? "\u2212" + f.points : ""}</b>
                  <span>{f.text}</span>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </section>
  );
}

// DataPanel lists the copies of a tenant's data and makes new ones. full
// says whether the person may copy everything, not only the Activity.
export function DataPanel({
  base,
  full,
  readOnly = false,
}: {
  base: string;
  full: boolean;
  readOnly?: boolean;
}) {
  const [copies, setCopies] = useState<TenantCopy[] | null>(null),
    [error, setError] = useState(""),
    [asking, setAsking] = useState<"" | "full" | "activity">("");
  const load = () =>
    api<TenantCopy[]>(base + "/copies")
      .then((c) => {
        setCopies(c);
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [base]);
  const running = copies?.some((c) => c.status === "running");
  useEffect(() => {
    if (!running) return;
    const t = setInterval(() => void load(), 2000);
    return () => clearInterval(t);
  }, [running, base]);
  async function remove(c: TenantCopy) {
    try {
      await api(base + "/copies/" + c.id, "DELETE");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <section className="panel tenancy-panel" aria-labelledby="data-title">
      <div className="tenancy-panel-head">
        <div>
          <h2 id="data-title">{full ? "Data" : "Activity Exports"}</h2>
          <p className="muted">
            Exports are signed zip files, kept here for 7 days.
          </p>
        </div>
        {!readOnly && (
          <div className="tenancy-actions">
            {full && (
              <button type="button" onClick={() => setAsking("full")}>
                Export Everything
              </button>
            )}
            <button type="button" onClick={() => setAsking("activity")}>
              Export Activity
            </button>
          </div>
        )}
      </div>
      <ErrorBox error={error} />
      {copies === null ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : copies.length === 0 ? (
        <Empty title="No Exports">
          {full
            ? "Export everything to keep a copy or to move the tenant to another WeManageIt."
            : "Export the Activity of a period for an auditor."}
        </Empty>
      ) : (
        <TableWrap label="Exports">
          <table>
            <thead>
              <tr>
                <th scope="col">Export</th>
                <th scope="col">What It Holds</th>
                <th scope="col">Made By</th>
                <th scope="col">Actions</th>
              </tr>
            </thead>
            <tbody>
              {copies.map((c) => (
                <tr key={c.id}>
                  <td>
                    <strong>{copyTitle(c)}</strong>
                    <div className="muted">
                      <Ago at={c.createdAt} />
                      {c.status === "ready" &&
                        ", kept until " + formatDate(c.expiresAt)}
                    </div>
                  </td>
                  <td>
                    {c.status === "running" ? (
                      <span aria-busy="true">
                        Being made
                        {c.size > 0 ? ", " + bytes(c.size) + " so far" : ""}
                      </span>
                    ) : c.status === "failed" ? (
                      <span>
                        <StateIcon state="bad" /> {c.problem}
                      </span>
                    ) : (
                      copyHolds(c, bytes(c.size))
                    )}
                  </td>
                  <td>{c.createdBy}</td>
                  <td>
                    <div className="tenancy-actions">
                      {c.status === "ready" && (
                        <a
                          className="button"
                          href={`/api${base}/copies/${c.id}/file`}
                          download
                          aria-label={"Download " + copyTitle(c)}
                        >
                          <Download size={16} aria-hidden="true" /> Download
                        </a>
                      )}
                      <button
                        type="button"
                        onClick={() => void remove(c)}
                        aria-label={
                          (c.status === "running" ? "Cancel " : "Delete ") +
                          copyTitle(c)
                        }
                      >
                        {c.status === "running" ? "Cancel" : "Delete"}
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {asking && (
        <CopyDialog
          kind={asking}
          base={base}
          onClose={() => setAsking("")}
          onDone={(c) => {
            setAsking("");
            setCopies((all) => [c, ...(all ?? [])]);
          }}
        />
      )}
    </section>
  );
}

function CopyDialog({
  kind,
  base,
  onClose,
  onDone,
}: {
  kind: "full" | "activity";
  base: string;
  onClose: () => void;
  onDone: (c: TenantCopy) => void;
}) {
  const errs = useFormErrors();
  const [busy, setBusy] = useState(false);
  const today = new Date().toISOString().slice(0, 10);
  const start = new Date(Date.now() - 90 * 86_400_000)
    .toISOString()
    .slice(0, 10);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    try {
      onDone(
        await api<TenantCopy>(
          base + "/copies",
          "POST",
          kind === "full"
            ? { kind }
            : { kind, from: f.get("from"), to: f.get("to") },
        ),
      );
    } catch (err) {
      errs.fail(err, { from: ["day"] });
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={kind === "full" ? "Export Everything" : "Export Activity"}
      onClose={onClose}
    >
      <form onSubmit={submit}>
        {kind === "full" ? (
          <>
            <p>
              A signed zip file with every record and uploaded file of the
              tenant: settings, members, Docs, Flows, Runbooks, On-Call, Stacks
              and its Activity.
            </p>
            <p>
              Not in it: the values of Secrets, passwords and keys, logs and
              metrics, and what is inside containers and volumes. Whoever has
              the file can read the rest, so keep it safe.
            </p>
          </>
        ) : (
          <>
            <p>
              A signed zip file with every entry of the Activity on these days.
              The signature shows that nothing was changed afterwards.
            </p>
            <div className="form-grid">
              <Field label="First Day (UTC)" {...errs.field("from")}>
                <input
                  type="date"
                  name="from"
                  required
                  max={today}
                  defaultValue={start}
                />
              </Field>
              <Field label="Last Day (UTC)">
                <input
                  type="date"
                  name="to"
                  required
                  max={today}
                  defaultValue={today}
                />
              </Field>
            </div>
          </>
        )}
        <ErrorBox error={errs.error} stay />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Export
          </button>
        </div>
      </form>
    </Modal>
  );
}

export function ErasePanel({
  tenant,
  base,
  onErased,
}: {
  tenant: TenantRecord;
  base: string;
  onErased: () => void;
}) {
  const [state, setState] = useState<TenantErasure | null>(null),
    [error, setError] = useState(""),
    [asking, setAsking] = useState(false);
  const load = () =>
    api<TenantErasure>(base + "/erasure")
      .then((e) => {
        setState((was) => {
          if (was?.status === "running" && e.status === "done") onErased();
          return e;
        });
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [base, tenant.status]);
  const running = state?.status === "running";
  useEffect(() => {
    if (!running) return;
    const t = setInterval(() => void load(), 2000);
    return () => clearInterval(t);
  }, [running, base]);
  const report = state?.report;
  return (
    <section className="panel tenancy-panel" aria-labelledby="erase-title">
      <div className="tenancy-panel-head">
        <div>
          <h2 id="erase-title">Erase</h2>
          <p className="muted">
            {report
              ? `Erased ${formatDateTime(report.erasedAt)} by ${report.erasedBy}.`
              : "Only an archived tenant can be erased. A signed report stays as proof."}
          </p>
        </div>
        {report ? (
          <a className="button" href={`/api${base}/erasure/report`} download>
            <Download size={16} aria-hidden="true" /> Download Report
          </a>
        ) : (
          <button
            type="button"
            className="button danger"
            disabled={!state?.allowed}
            onClick={() => setAsking(true)}
          >
            Erase Tenant
          </button>
        )}
      </div>
      <ErrorBox error={error} />
      {running && (
        <p role="status" aria-busy="true">
          Being erased. You can leave this page.
        </p>
      )}
      {state && !running && !report && state.problem && (
        <p>
          {state.status === "failed" && <StateIcon state="bad" />}{" "}
          {state.problem}
          {tenant.status === "archived" &&
            !state.allowed &&
            tenant.retainUntil &&
            ` That is ${formatDateTime(tenant.retainUntil)}.`}
        </p>
      )}
      {report && (
        <>
          <Facts
            items={[
              [
                "Records deleted",
                `${report.records.toLocaleString()} in ${plural(report.tables.length, "table", "tables")}`,
              ],
              ["Log lines deleted", report.logLines.toLocaleString()],
              [
                "Encryption key",
                report.keyDestroyed ? "Destroyed" : "It had none",
              ],
              [
                "Activity entries without words",
                report.activity.toLocaleString(),
              ],
              [
                "Counted again",
                `${plural(report.leftAfter, "record", "records")} left, ${formatDateTime(report.checkedAt)}`,
              ],
            ]}
          />
          <h3>What Remains</h3>
          <ul>
            {report.remains.map((r) => (
              <li key={r}>{r}</li>
            ))}
          </ul>
        </>
      )}
      {asking && state && (
        <EraseDialog
          tenant={tenant}
          state={state}
          base={base}
          onClose={() => setAsking(false)}
          onDone={(e) => {
            setAsking(false);
            setState(e);
          }}
        />
      )}
    </section>
  );
}

function EraseDialog({
  tenant,
  state,
  base,
  onClose,
  onDone,
}: {
  tenant: TenantRecord;
  state: TenantErasure;
  base: string;
  onClose: () => void;
  onDone: (e: TenantErasure) => void;
}) {
  const errs = useFormErrors();
  const [busy, setBusy] = useState(false),
    [typed, setTyped] = useState("");
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setBusy(true);
    try {
      onDone(
        await api<TenantErasure>(base + "/erasure", "POST", { confirm: typed }),
      );
    } catch (err) {
      errs.fail(err, { confirm: ["slug"] });
      setBusy(false);
    }
  }
  const goes: [string, string][] = [
    [
      "Records and files",
      `${state.records.toLocaleString()} in ${plural(state.tables, "table", "tables")}`,
    ],
    [
      "Logs and metrics",
      state.telemetry ? "All of them" : "Kept outside this Core: not deleted",
    ],
    [
      "Encryption key",
      state.key
        ? "Destroyed, so its secrets in older backups cannot be read"
        : "It has none",
    ],
    [
      "Its Activity",
      `${plural(state.activity, "entry loses its", "entries lose their")} words; time and action stay`,
    ],
  ];
  return (
    <Modal title={`Erase “${tenant.name}”?`} onClose={onClose} medium>
      <form className="tenant-data-form" onSubmit={submit}>
        <div className="tenancy-banner state-surface state-bad">
          <StateIcon state="bad" />
          <div>
            This cannot be undone.
            {tenant.retainUntil &&
              ` ${tenant.name}’s retention ended ${formatDate(tenant.retainUntil)}.`}
          </div>
        </div>
        <TableWrap label="What is erased">
          <table>
            <thead>
              <tr>
                <th scope="col">What Goes</th>
                <th scope="col">How Much</th>
              </tr>
            </thead>
            <tbody>
              {goes.map(([what, much]) => (
                <tr key={what}>
                  <th scope="row">{what}</th>
                  <td>{much}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
        <p>
          Members keep their own accounts. The tenant&apos;s name stays in the
          platform&apos;s Activity. Its stopped containers and its volumes stay
          on the servers until you remove them there.
        </p>
        <ErrorBox error={errs.error} stay />
        <Field
          label={`Type ${tenant.slug} to confirm`}
          {...errs.field("confirm")}
        >
          <input
            name="confirm"
            required
            autoComplete="off"
            className="mono"
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="button danger"
            disabled={busy || typed !== tenant.slug}
          >
            Erase Tenant
          </button>
        </div>
      </form>
    </Modal>
  );
}

// ImportTenant takes a full export, shows what is in it, and makes a tenant
// of it.
export function ImportTenant({
  onClose,
  onDone,
}: {
  onClose: () => void;
  onDone: () => void;
}) {
  const errs = useFormErrors();
  const [busy, setBusy] = useState(false),
    [file, setFile] = useState<File | null>(null),
    [check, setCheck] = useState<ImportCheck | null>(null),
    [made, setMade] = useState<Imported | null>(null);
  function close() {
    if (check && !made)
      void api("/tenancy/imports/" + check.id, "DELETE").catch(() => {});
    if (made) onDone();
    else onClose();
  }
  async function upload(e: FormEvent) {
    e.preventDefault();
    if (!file) return;
    setBusy(true);
    try {
      setCheck(await api<ImportCheck>("/tenancy/imports", "POST", file));
      errs.clear();
    } catch (err) {
      errs.fail(err, {});
    } finally {
      setBusy(false);
    }
  }
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    try {
      setMade(
        await api<Imported>("/tenancy/imports/" + check!.id, "POST", {
          name: f.get("name"),
          slug: f.get("slug"),
        }),
      );
    } catch (err) {
      errs.fail(err, { slug: ["slug"], name: ["name"] });
    } finally {
      setBusy(false);
    }
  }
  if (made)
    return (
      <Modal
        title={`“${made.tenant.name}” Is Imported`}
        onClose={close}
        closeOnBackdrop={false}
        wide
      >
        <p role="status">
          <StateIcon state="good" /> {plural(made.records, "record", "records")}{" "}
          copied
          {made.skipped > 0 &&
            `, ${plural(made.skipped, "one", "of them")} left out because what it belongs to is not here`}
          . {plural(made.joined, "member", "members")} joined.
        </p>
        {made.invited.length > 0 && (
          <>
            <h3>Invitation Links</h3>
            <p>
              Pass each link on yourself. They are shown only now and last 14
              days.
            </p>
            <TableWrap label="Invitation links">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Member</th>
                    <th scope="col">Link</th>
                  </tr>
                </thead>
                <tbody>
                  {made.invited.map((i) => (
                    <tr key={i.path}>
                      <td>
                        {i.name}
                        {i.email && <div className="muted">{i.email}</div>}
                      </td>
                      <td>
                        <code className="tenant-invite-link">
                          {location.origin + i.path}
                        </code>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          </>
        )}
        {made.secrets.length > 0 && (
          <p className="tenant-again">
            Type these Secrets again: <strong>{made.secrets.join(", ")}</strong>
          </p>
        )}
        <div className="form-actions">
          <button type="button" className="primary" onClick={close}>
            Done
          </button>
        </div>
      </Modal>
    );
  if (!check)
    return (
      <Modal title="Import a Tenant" onClose={close} wide>
        <form onSubmit={upload}>
          <p>
            Choose a full export of a tenant, made by this or another
            WeManageIt. You see what is in it before anything is created.
          </p>
          <ErrorBox error={errs.error} stay />
          <Field label="Export File (.zip)">
            <input
              type="file"
              accept=".zip,application/zip"
              required
              onChange={(e) => setFile(e.target.files?.[0] ?? null)}
            />
          </Field>
          <div className="form-actions">
            <button type="button" onClick={close}>
              Cancel
            </button>
            <button className="primary" disabled={busy || !file}>
              <Upload size={16} aria-hidden="true" />{" "}
              {busy ? "Checking…" : "Check File"}
            </button>
          </div>
        </form>
      </Modal>
    );
  return (
    <Modal title="Import a Tenant" onClose={close} wide>
      <form className="tenant-data-form" onSubmit={submit}>
        <p role="status">
          <StateIcon state="good" /> Checked: {check.name}, exported{" "}
          {formatDateTime(check.madeAt)} on{" "}
          {check.here ? "this WeManageIt" : "another WeManageIt"}.
        </p>
        <ErrorBox error={errs.error} stay />
        <div className="form-grid">
          <Field label="Name" {...errs.field("name")}>
            <input
              name="name"
              required
              maxLength={200}
              defaultValue={check.name}
            />
          </Field>
          <Field
            label="Slug"
            hint={
              check.suggested !== check.slug
                ? `“${check.slug}” is taken here. The slug never changes later.`
                : "Part of its sign-in address. It never changes later."
            }
            keepHint
            {...errs.field("slug")}
          >
            <input
              name="slug"
              required
              className="mono"
              defaultValue={check.suggested}
            />
          </Field>
        </div>
        <TableWrap label="What is in the file">
          <table>
            <thead>
              <tr>
                <th scope="col">Part</th>
                <th scope="col">In the File</th>
                <th scope="col">What Happens</th>
              </tr>
            </thead>
            <tbody>
              {check.parts.map((p) => (
                <tr key={p.key}>
                  <th scope="row">{p.label}</th>
                  <td>
                    {p.key === "settings" ? "Yes" : p.count.toLocaleString()}
                  </td>
                  <td>{p.what}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
        <div className="form-actions">
          <button type="button" onClick={close}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {busy ? "Importing…" : "Import"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
