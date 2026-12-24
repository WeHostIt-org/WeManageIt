import { Button } from "../../components/Button";
import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { api, message, type Stack } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { JobDialog } from "../jobs/JobDialog";
import { DriftDialog } from "../stacks/GitDrift";
import { useLive } from "../../lib/live";
import { Tabs } from "../../components/workspace";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import {
  ReviewDialog,
  ReviewStep,
  useReview,
} from "../../components/ReviewStep";
import type { Review } from "../../lib/review";
import ScoreBasis from "../../components/ScoreBasis";
import {
  anyFinding,
  findingsHref,
  isCompliance,
  routeFrom,
  scoreBasis,
  tabHref,
  type CoreBasis,
  type FindingFilter,
  type Score,
  type Tab,
} from "./score";
import { differs, SettingScope } from "../../components/SettingsSection";

type GroupScore = { key: string; name: string; score: Score };
type Overview = {
  score: Score;
  basis: CoreBasis;
  frameworks: {
    id: string;
    name: string;
    score: Score;
    controls: number;
    passing: number;
    failing: number;
    manual: number;
  }[];
  environments: GroupScore[];
  projects: GroupScore[];
  lowestAssets: GroupScore[];
  open: Record<string, number>;
  drift: Record<string, number>;
  newThisWeek: number;
  waiversExpiring: Waiver[];
  blockedLast7Days: number;
  pendingApprovals: number;
};
type Finding = {
  id: string;
  checkId: string;
  asset: string;
  assetName?: string;
  source: string;
  severity: string;
  state: string;
  title: string;
  key?: string;
  evidence: unknown;
  firstSeen: string;
  lastSeen: string;
};
type FindingDetail = Finding & {
  fix: { text: string; procedure?: string };
  rationale?: string;
  controls: { framework: string; control: string; strength: string }[];
  events: { at: string; kind: string; actor: string }[];
};
type Control = {
  control: string;
  title: string;
  manual: boolean;
  state?: string;
  checks?: string[];
  passed: number;
  failed: number;
  waived: number;
};
type Framework = {
  id: string;
  name: string;
  version: string;
  origin: string;
  description: string;
  controls: Control[];
};
type Policy = {
  id: string;
  name: string;
  description: string;
  subjects: string[];
  expr: string;
  message: string;
  params: Record<string, unknown>;
  severity: string;
  admission: string;
  continuous: boolean;
  enabled: boolean;
  origin: string;
  readOnly: boolean;
  openFindings: number;
  version: number;
  template?: string;
};
type Template = {
  id: string;
  name: string;
  description: string;
  subjects: string[];
  severity: string;
  admission: string;
};
type Admission = {
  id: string;
  at: string;
  hook: string;
  subject: string;
  outcome: string;
  actor: string;
  breaches: { name: string; message: string; severity: string }[];
};
type Drift = {
  id: string;
  detector: string;
  asset: string;
  assetName?: string;
  key: string;
  kind: string;
  desired: string;
  actual: string;
  diff: string;
  firstSeen: string;
  fixes: string[];
};
type Waiver = {
  id: string;
  reason: string;
  kind: string;
  severity: string;
  ownerName: string;
  ownerActive: boolean;
  expiresAt: string;
  status: string;
  source: string;
  covered: number;
};
type Plan = {
  id: string;
  name: string;
  status: string;
  steps: {
    name: string;
    label: string;
    kind: string;
    status?: string;
    findings: string[];
  }[];
  createdBy: string;
  stale?: boolean;
};
type Assignment = {
  id: string;
  benchmarkId: string;
  schedule: string;
  enabled: boolean;
  lastRun: string | null;
};
type Benchmark = {
  id: string;
  name: string;
  assetKind: string;
  source: string;
  checks: string[];
};
type Endpoint = {
  id: string;
  host: string;
  port: number;
  source: string;
  internal: boolean;
  daysLeft?: number;
  posture?: { passed: number; failed: number };
};
type Report = {
  id: string;
  kind: string;
  format: string;
  sha256: string;
  size: number;
  actor: string;
  at: string;
};

const sevTone: Record<string, string> = {
  critical: "danger",
  high: "danger",
  medium: "warning",
  low: "info",
  info: "neutral",
};
const pct = (v: number | null | undefined) =>
  v === null || v === undefined ? "—" : `${v.toFixed(1)}%`;
const when = (s: string | null | undefined) => (s ? formatDateTime(s) : "—");
const DISCLAIMER =
  "Automated checks support these controls; they do not establish compliance. Control owners and auditors decide.";

function Table({
  label,
  head,
  children,
}: {
  label: string;
  head: string[];
  children: ReactNode;
}) {
  return (
    <TableWrap>
      <table aria-label={label}>
        <thead>
          <tr>
            {head.map((h) => (
              <th key={h}>{h}</th>
            ))}
          </tr>
        </thead>
        <tbody>{children}</tbody>
      </table>
    </TableWrap>
  );
}

export default function Compliance({
  role,
  userId,
}: {
  role: string;
  userId: string;
}) {
  const [route, setRoute] = useState(() => routeFrom(location.hash));
  const { tab, filter } = route;
  // The tab and the findings filter are in the address, so a score can link
  // to the findings behind it and Back returns here.
  useEffect(() => {
    const follow = () => {
      if (isCompliance(location.hash)) setRoute(routeFrom(location.hash));
    };
    addEventListener("hashchange", follow);
    return () => removeEventListener("hashchange", follow);
  }, []);
  const setTab = (t: Tab) => {
    history.replaceState(null, "", tabHref(t));
    setRoute({ tab: t, filter: anyFinding });
  };
  const [overview, setOverview] = useState<Overview>();
  const [error, setError] = useState("");
  const [job, setJob] = useState("");
  const admin = role === "admin";
  const operator = role === "admin" || role === "operator";

  const load = () =>
    api<Overview>("/compliance/overview")
      .then(setOverview)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, []);

  const tabs: { id: Tab; label: string; group?: string }[] = [
    { id: "overview", label: "Overview" },
    { id: "frameworks", label: "Frameworks", group: "Checks" },
    { id: "benchmarks", label: "Benchmarks", group: "Checks" },
    { id: "policies", label: "Policies", group: "Checks" },
    { id: "admission", label: "Admission", group: "Checks" },
    { id: "drift", label: "Drift", group: "Checks" },
    { id: "findings", label: "Findings", group: "Results" },
    { id: "remediation", label: "Remediation", group: "Results" },
    { id: "waivers", label: "Waivers", group: "Results" },
    { id: "reports", label: "Reports", group: "Results" },
    { id: "settings", label: "Settings", group: "Setup" },
  ];
  return (
    <div className="page compliance-page">
      <SectionTitle
        helpDoc="compliance"
        eyebrow="Security & access"
        title="Compliance"
        description="Hardening benchmarks, policies as code, configuration drift, waivers and auditor reports for the Servers, Stacks, clusters and endpoints you may see."
      />
      <ErrorBox error={error} />
      <Tabs
        label="Compliance sections"
        tabs={tabs}
        active={tab}
        onChange={(t) => setTab(t as Tab)}
      >
        {tab === "overview" && overview && (
          <OverviewTab o={overview} onTab={setTab} admin={admin} />
        )}
        {tab === "findings" && (
          <Findings
            key={findingsHref(filter)}
            operator={operator}
            userId={userId}
            start={filter}
          />
        )}
        {tab === "frameworks" && <Frameworks operator={operator} />}
        {tab === "benchmarks" && (
          <Benchmarks admin={admin} operator={operator} onJob={setJob} />
        )}
        {tab === "policies" && <Policies operator={operator} />}
        {tab === "admission" && <Admissions />}
        {tab === "drift" && <DriftTab operator={operator} onJob={setJob} />}
        {tab === "waivers" && <Waivers admin={admin} userId={userId} />}
        {tab === "remediation" && (
          <Remediation admin={admin} operator={operator} onJob={setJob} />
        )}
        {tab === "reports" && <Reports />}
        {tab === "settings" && <SettingsTab admin={admin} />}
      </Tabs>
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            void load();
          }}
        />
      )}
    </div>
  );
}

function OverviewTab({
  o,
  onTab,
  admin,
}: {
  o: Overview;
  onTab: (t: Tab) => void;
  // admin may start a scan (Benchmarks → Scan Now).
  admin: boolean;
}) {
  const open = ["critical", "high", "medium", "low"];
  return (
    <>
      <section className="update-summary" aria-label="Compliance score">
        <div>
          <span>Effective score</span>
          <strong>{pct(o.score.effective)}</strong>
          <small>
            raw {pct(o.score.raw)} · {o.score.assets} assets
          </small>
        </div>
        {open.map((s) => (
          <div key={s}>
            <span>
              <Badge tone={sevTone[s]}>{s}</Badge>
            </span>
            <strong>
              <a href={findingsHref({ severity: s })}>
                {o.open[s] ?? 0}
                <span className="sr-only"> open {s} findings</span>
              </a>
            </strong>
            <small>open findings</small>
          </div>
        ))}
        <div>
          <span>Drift</span>
          <strong>{Object.values(o.drift).reduce((a, b) => a + b, 0)}</strong>
          <small>{o.newThisWeek} new findings this week</small>
        </div>
        <div>
          <span>Waiting</span>
          <strong>{o.pendingApprovals}</strong>
          <small>{o.blockedLast7Days} changes blocked in 7 days</small>
        </div>
      </section>
      <ScoreBasis
        basis={scoreBasis(o.score, o.basis)}
        links={[
          { label: "Show Open Findings", href: findingsHref() },
          ...(o.score.waived > 0
            ? [
                {
                  label: "Show Waived Findings",
                  href: findingsHref({ state: "waived" }),
                },
              ]
            : []),
        ]}
      />
      <h3>Frameworks</h3>
      <p className="muted">{DISCLAIMER}</p>
      <Table
        label="Frameworks"
        head={[
          "Framework",
          "Effective",
          "Raw",
          "Passing controls",
          "Failing controls",
          "Manual",
        ]}
      >
        {o.frameworks.map((f) => (
          <tr key={f.id}>
            <td>
              <a href={findingsHref({ framework: f.id })}>{f.name}</a>
            </td>
            <td>{pct(f.score.effective)}</td>
            <td>{pct(f.score.raw)}</td>
            <td>{f.passing}</td>
            <td>{f.failing}</td>
            <td>{f.manual}</td>
          </tr>
        ))}
      </Table>
      <h3>Lowest Scores</h3>
      {o.lowestAssets.length === 0 ? (
        <Empty
          title="Nothing Scanned Yet"
          action={
            admin && (
              <button
                type="button"
                className="primary"
                onClick={() => onTab("benchmarks")}
              >
                Open Benchmarks
              </button>
            )
          }
        >
          Scans run daily; start one from Benchmarks.
        </Empty>
      ) : (
        <Table
          label="Lowest scoring assets"
          head={["Asset", "Effective", "Failed", "Waived"]}
        >
          {o.lowestAssets.map((a) => (
            <tr key={a.key}>
              <td>
                <a href={findingsHref({ asset: a.key })}>{a.name}</a>
              </td>
              <td>{pct(a.score.effective)}</td>
              <td>{a.score.failed}</td>
              <td>{a.score.waived}</td>
            </tr>
          ))}
        </Table>
      )}
      {o.waiversExpiring.length > 0 && (
        <p className="notice" role="note">
          {o.waiversExpiring.length} waiver
          {o.waiversExpiring.length === 1 ? "" : "s"} expire within 14 days.{" "}
          <button
            type="button"
            className="text-button"
            onClick={() => onTab("waivers")}
          >
            Review Them
          </button>
        </p>
      )}
    </>
  );
}

function Findings({
  operator,
  userId,
  start,
}: {
  operator: boolean;
  userId: string;
  // start is the filter of the link that opened the findings.
  start: FindingFilter;
}) {
  const [items, setItems] = useState<Finding[]>([]);
  const [state, setState] = useState(start.state);
  const [severity, setSeverity] = useState(start.severity);
  const [q, setQ] = useState(start.q);
  const [selected, setSelected] = useState<string[]>([]);
  const [detail, setDetail] = useState<FindingDetail>();
  const [waive, setWaive] = useState(false);
  const [fix, setFix] = useState(false);
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  const load = () =>
    api<{ items: Finding[] }>(
      `/compliance/findings?state=${state}&severity=${severity}&q=${encodeURIComponent(q)}&asset=${encodeURIComponent(start.asset)}&framework=${encodeURIComponent(start.framework)}&limit=500`,
    )
      .then((p) => setItems(p.items))
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [state, severity]);
  return (
    <>
      <ErrorBox error={error} />
      {note && <p role="status">{note}</p>}
      {(start.asset || start.framework) && (
        <p className="notice" role="note">
          Only findings of{" "}
          {start.asset
            ? (items[0]?.assetName ?? start.asset)
            : `the framework ${start.framework}`}
          . <a href={findingsHref()}>Show All Findings</a>
        </p>
      )}
      <form
        className="toolbar"
        onSubmit={(e) => {
          e.preventDefault();
          void load();
        }}
      >
        <select
          aria-label="State"
          value={state}
          onChange={(e) => setState(e.target.value)}
        >
          {["open", "waived", "resolved", "all"].map((s) => (
            <option key={s}>{s}</option>
          ))}
        </select>
        <select
          aria-label="Severity"
          value={severity}
          onChange={(e) => setSeverity(e.target.value)}
        >
          <option value="">Any severity</option>
          {["critical", "high", "medium", "low", "info"].map((s) => (
            <option key={s}>{s}</option>
          ))}
        </select>
        <input
          aria-label="Search findings"
          placeholder="Search title, asset or check"
          value={q}
          onChange={(e) => setQ(e.target.value)}
        />
        {operator && selected.length > 0 && (
          <>
            <button
              type="button"
              className="primary"
              onClick={() => setFix(true)}
            >
              Fix Selected ({selected.length})
            </button>
            <button type="button" onClick={() => setWaive(true)}>
              Request Waiver
            </button>
          </>
        )}
      </form>
      {items.length === 0 ? (
        <Empty
          title="No Findings"
          action={
            state !== "open" || severity ? (
              <button
                type="button"
                onClick={() => {
                  setState("open");
                  setSeverity("");
                  setQ("");
                }}
              >
                Clear Filters
              </button>
            ) : undefined
          }
        >
          Nothing matches, or nothing has been scanned yet.
        </Empty>
      ) : (
        <Table
          label="Compliance findings"
          head={[
            "",
            "Severity",
            "Finding",
            "Asset",
            "Source",
            "State",
            "Last seen",
          ]}
        >
          {items.map((f) => (
            <tr key={f.id}>
              <td>
                <input
                  type="checkbox"
                  aria-label={"Select " + f.title}
                  checked={selected.includes(f.id)}
                  onChange={(e) =>
                    setSelected(
                      e.target.checked
                        ? [...selected, f.id]
                        : selected.filter((x) => x !== f.id),
                    )
                  }
                />
              </td>
              <td>
                <Badge tone={sevTone[f.severity]}>{f.severity}</Badge>
              </td>
              <td>
                <button
                  type="button"
                  className="text-button"
                  onClick={() =>
                    void api<FindingDetail>(
                      "/compliance/findings/" + f.id,
                    ).then(setDetail)
                  }
                >
                  {f.title}
                </button>
              </td>
              <td>{f.assetName ?? f.asset}</td>
              <td>{f.source}</td>
              <td>{f.state}</td>
              <td>{when(f.lastSeen)}</td>
            </tr>
          ))}
        </Table>
      )}
      {detail && (
        <Modal title={detail.title} onClose={() => setDetail(undefined)} wide>
          <p>
            <Badge tone={sevTone[detail.severity]}>{detail.severity}</Badge>{" "}
            {detail.assetName ?? detail.asset} · {detail.checkId}
          </p>
          {detail.rationale && <p>{detail.rationale}</p>}
          <h4>Fix</h4>
          <p>{detail.fix.text || "No suggested fix."}</p>
          <h4>Evidence</h4>
          <pre className="code">{JSON.stringify(detail.evidence, null, 2)}</pre>
          <h4>Controls</h4>
          <p className="muted">
            {detail.controls
              .map((c) => `${c.framework} ${c.control} (${c.strength})`)
              .join(", ") || "None"}
          </p>
          <h4>History</h4>
          <ul>
            {detail.events.map((e, i) => (
              <li key={i}>
                {when(e.at)} — {e.kind} {e.actor}
              </li>
            ))}
          </ul>
          <p className="muted">{DISCLAIMER}</p>
        </Modal>
      )}
      {fix && (
        <ReviewDialog
          title="Build a Remediation Plan"
          confirmLabel="Create Plan"
          load={() =>
            api<Review>("/compliance/plans/review", "POST", {
              findings: selected,
            })
          }
          onConfirm={async () => {
            await api("/compliance/plans", "POST", { findings: selected });
            setFix(false);
            setSelected([]);
            setError("");
            setNote("Plan created: see Remediation.");
          }}
          onClose={() => setFix(false)}
        />
      )}
      {waive && (
        <WaiverForm
          findings={selected}
          userId={userId}
          onClose={() => {
            setWaive(false);
            void load();
          }}
        />
      )}
    </>
  );
}

function WaiverForm({
  findings,
  userId,
  onClose,
}: {
  findings: string[];
  userId: string;
  onClose: () => void;
}) {
  const [reason, setReason] = useState("");
  const [kind, setKind] = useState("accept");
  const [expires, setExpires] = useState(
    new Date(Date.now() + 30 * 864e5).toISOString().slice(0, 10),
  );
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const review = useReview<Record<string, unknown>>();
  const attempt = async (work: () => Promise<void>) => {
    setBusy(true);
    setError("");
    try {
      await work();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    void attempt(() =>
      review.open(
        {
          findings,
          reason,
          kind,
          ownerId: userId,
          expiresAt: new Date(expires + "T23:59:00Z").toISOString(),
        },
        (body) => api<Review>("/compliance/waivers/review", "POST", body),
      ),
    );
  };
  return (
    <Modal
      title={
        findings.length === 1
          ? "Waive 1 Finding"
          : `Waive ${findings.length} Findings`
      }
      onClose={onClose}
      medium
    >
      {review.step && (
        <ReviewStep
          review={review.step.review}
          confirmLabel="Request Waiver"
          busyLabel="Requesting…"
          busy={busy}
          error={error}
          onBack={() => {
            setError("");
            review.close();
          }}
          onConfirm={() =>
            void attempt(async () => {
              await api("/compliance/waivers", "POST", review.step!.body);
              onClose();
            })
          }
        />
      )}
      <form onSubmit={submit} hidden={!!review.step}>
        <ErrorBox error={review.step ? "" : error} />
        <Field label="Kind">
          <select value={kind} onChange={(e) => setKind(e.target.value)}>
            <option value="accept">Accept the risk</option>
            <option value="compensating">Compensating control</option>
            <option value="false-positive">False positive</option>
          </select>
        </Field>
        <Field label="Reason">
          <textarea
            required
            value={reason}
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        <Field
          label="Expires"
          keepHint
          hint="Required: at most 365 days, 90 for critical findings. High and critical waivers need an approval."
        >
          <input
            type="date"
            required
            value={expires}
            onChange={(e) => setExpires(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy || !reason.trim()}>
            {busy ? "Checking…" : "Review Waiver"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function Frameworks({ operator }: { operator: boolean }) {
  const [list, setList] = useState<Framework[]>([]);
  const [fw, setFw] = useState<Framework>();
  useEffect(() => {
    void api<Framework[]>("/compliance/frameworks").then((l) => {
      setList(l);
      if (l.length)
        void api<Framework>("/compliance/frameworks/" + l[0].id).then(setFw);
    });
  }, []);
  const tone: Record<string, string> = {
    passing: "success",
    supported: "info",
    failing: "danger",
    manual: "neutral",
    unknown: "neutral",
  };
  return (
    <>
      <div className="toolbar">
        <select
          aria-label="Framework"
          value={fw?.id ?? ""}
          onChange={(e) =>
            void api<Framework>(
              "/compliance/frameworks/" + e.target.value,
            ).then(setFw)
          }
        >
          {list.map((f) => (
            <option key={f.id} value={f.id}>
              {f.name} {f.version}
            </option>
          ))}
        </select>
      </div>
      <p className="notice" role="note">
        {DISCLAIMER}
      </p>
      {fw && (
        <Table
          label="Controls"
          head={[
            "Control",
            "Title",
            "State",
            "Passed",
            "Failed",
            "Waived",
            "Checks",
          ]}
        >
          {fw.controls.map((c) => (
            <tr key={c.control}>
              <td>{c.control}</td>
              <td>{c.title}</td>
              <td>
                <Badge tone={tone[c.state ?? "unknown"]}>{c.state}</Badge>
              </td>
              <td>{c.passed}</td>
              <td>{c.failed}</td>
              <td>{c.waived}</td>
              <td>
                <small>
                  {(c.checks ?? []).length}
                  {c.manual && operator ? " · manual evidence" : ""}
                </small>
              </td>
            </tr>
          ))}
        </Table>
      )}
    </>
  );
}

function Benchmarks({
  admin,
  operator,
  onJob,
}: {
  admin: boolean;
  operator: boolean;
  onJob: (id: string) => void;
}) {
  const [assignments, setAssignments] = useState<Assignment[]>([]);
  const [benchmarks, setBenchmarks] = useState<Benchmark[]>([]);
  const [endpoints, setEndpoints] = useState<Endpoint[]>([]);
  const [error, setError] = useState("");
  const load = () => {
    void api<Assignment[]>("/compliance/assignments").then(setAssignments);
    void api<Benchmark[]>("/compliance/benchmarks").then(setBenchmarks);
    void api<Endpoint[]>("/compliance/endpoints").then(setEndpoints);
  };
  useEffect(load, []);
  // asked is the scan or assignment under review.
  const [asked, setAsked] = useState<{
    title: string;
    action: string;
    path: string;
    body: Record<string, string>;
    done: (r: { id: string }) => void;
  } | null>(null);
  const benchmarkName = (id: string) =>
    benchmarks.find((b) => b.id === id)?.name ?? id;
  return (
    <>
      {asked && (
        <ReviewDialog
          title={asked.title}
          confirmLabel={asked.action}
          load={() => api<Review>(asked.path + "/review", "POST", asked.body)}
          onConfirm={async () => {
            const r = await api<{ id: string }>(asked.path, "POST", asked.body);
            setAsked(null);
            asked.done(r);
          }}
          onClose={() => setAsked(null)}
        />
      )}
      <h3>Assignments</h3>
      <Table
        label="Benchmark assignments"
        head={["Benchmark", "Schedule", "Enabled", "Last run", ""]}
      >
        {assignments.map((a) => (
          <tr key={a.id}>
            <td>{benchmarkName(a.benchmarkId)}</td>
            <td>{a.schedule}</td>
            <td>{a.enabled ? "yes" : "no"}</td>
            <td>{when(a.lastRun)}</td>
            <td>
              {admin && (
                <button
                  type="button"
                  onClick={() =>
                    setAsked({
                      title: `Scan with ${benchmarkName(a.benchmarkId)}`,
                      action: "Start Scan",
                      path: "/compliance/scans",
                      body: { assignmentId: a.id },
                      done: (j) => onJob(j.id),
                    })
                  }
                >
                  Scan Now
                </button>
              )}
            </td>
          </tr>
        ))}
      </Table>
      <h3>Benchmarks</h3>
      <Table
        label="Benchmarks"
        head={["Benchmark", "Assets", "Source", "Checks", ""]}
      >
        {benchmarks.map((b) => (
          <tr key={b.id}>
            <td>{b.name}</td>
            <td>{b.assetKind}</td>
            <td>{b.source}</td>
            <td>{b.checks.length || "from the tool"}</td>
            <td>
              {admin && (
                <button
                  type="button"
                  onClick={() =>
                    setAsked({
                      title: `Assign ${b.name}`,
                      action: "Assign Benchmark",
                      path: "/compliance/assignments",
                      body: { benchmarkId: b.id, schedule: "daily" },
                      done: load,
                    })
                  }
                >
                  Assign to All
                </button>
              )}
            </td>
          </tr>
        ))}
      </Table>
      <h3>TLS Endpoints</h3>
      <Table
        label="TLS endpoints"
        head={["Endpoint", "Source", "Certificate", "Posture"]}
      >
        {endpoints.map((e) => (
          <tr key={e.id}>
            <td>
              {e.host}:{e.port}
              {e.internal ? " (internal)" : ""}
            </td>
            <td>{e.source}</td>
            <td>
              {e.daysLeft === undefined ? "—" : `${e.daysLeft} days left`}
            </td>
            <td>
              {e.posture
                ? `${e.posture.passed} passed, ${e.posture.failed} failed`
                : "not checked"}
            </td>
          </tr>
        ))}
      </Table>
      {!operator && (
        <p className="muted">Operators and administrators start scans.</p>
      )}
    </>
  );
}

function Policies({ operator }: { operator: boolean }) {
  const [list, setList] = useState<Policy[]>([]);
  const [templates, setTemplates] = useState<Template[]>([]);
  const [editing, setEditing] = useState<
    Partial<Policy> & { template?: string }
  >();
  const [test, setTest] = useState("");
  const [error, setError] = useState("");
  const load = () => {
    void api<Policy[]>("/compliance/policies")
      .then(setList)
      .catch((e) => setError(message(e)));
    void api<Template[]>("/compliance/policies/templates").then(setTemplates);
  };
  useEffect(load, []);
  const save = async (e: FormEvent) => {
    e.preventDefault();
    if (!editing) return;
    try {
      if (editing.id)
        await api("/compliance/policies/" + editing.id, "PUT", editing);
      else await api("/compliance/policies", "POST", editing);
      setEditing(undefined);
      load();
    } catch (err) {
      setError(message(err));
    }
  };
  const preview = async () => {
    if (!editing?.expr || !editing.subjects?.length) return;
    try {
      const r = await api<{
        checked: number;
        failing: { name: string; message: string }[];
        error?: string;
      }>("/compliance/policies/test", "POST", {
        expr: editing.expr,
        message: editing.message,
        params: editing.params ?? {},
        subject: editing.subjects[0],
        inventory: true,
      });
      setTest(
        r.error ??
          `${r.failing.length} of ${r.checked} would fail${
            r.failing.length
              ? ": " +
                r.failing
                  .slice(0, 5)
                  .map((f) => f.name)
                  .join(", ")
              : ""
          }`,
      );
    } catch (err) {
      setTest(message(err));
    }
  };
  return (
    <>
      <ErrorBox error={error} />
      {operator && (
        <div className="toolbar">
          <select
            aria-label="Start from a template"
            value=""
            onChange={(e) => {
              const t = templates.find((x) => x.id === e.target.value);
              if (t)
                setEditing({
                  template: t.id,
                  name: t.name,
                  subjects: t.subjects,
                  admission: t.admission,
                  severity: t.severity,
                });
            }}
          >
            <option value="">New policy from a template…</option>
            {templates.map((t) => (
              <option key={t.id} value={t.id}>
                {t.name}
              </option>
            ))}
          </select>
          <button
            type="button"
            onClick={() =>
              setEditing({
                subjects: ["compose"],
                admission: "audit",
                severity: "medium",
                expr: "true",
                message: "",
              })
            }
          >
            New CEL Policy
          </button>
        </div>
      )}
      <Table
        label="Policies"
        head={[
          "Policy",
          "Applies to",
          "Admission",
          "Severity",
          "Open",
          "Origin",
        ]}
      >
        {list.map((p) => (
          <tr key={p.id}>
            <td>
              {p.readOnly || !operator ? (
                p.name
              ) : (
                <button
                  type="button"
                  className="text-button"
                  onClick={() => setEditing(p)}
                >
                  {p.name}
                </button>
              )}
            </td>
            <td>{p.subjects.join(", ")}</td>
            <td>{p.admission}</td>
            <td>
              <Badge tone={sevTone[p.severity]}>{p.severity}</Badge>
            </td>
            <td>{p.openFindings}</td>
            <td>
              {p.origin}
              {p.readOnly ? " (read-only)" : ""}
            </td>
          </tr>
        ))}
      </Table>
      {editing && (
        <Modal
          title={editing.id ? "Change a Policy" : "New Policy"}
          onClose={() => setEditing(undefined)}
          wide
        >
          <form onSubmit={save}>
            <Field label="Name">
              <input
                value={editing.name ?? ""}
                onChange={(e) =>
                  setEditing({ ...editing, name: e.target.value })
                }
              />
            </Field>
            <Field
              helpDoc="compliance"
              label="Applies to"
              hint="compose, container, manifest, image, server, endpoint, asset, promotion, flow, action"
            >
              <input
                value={(editing.subjects ?? []).join(", ")}
                onChange={(e) =>
                  setEditing({
                    ...editing,
                    subjects: e.target.value
                      .split(",")
                      .map((s) => s.trim())
                      .filter(Boolean),
                  })
                }
              />
            </Field>
            {!editing.template || editing.id ? (
              <>
                <Field label="Condition (CEL, true passes)">
                  <textarea
                    className="code"
                    rows={6}
                    value={editing.expr ?? ""}
                    onChange={(e) =>
                      setEditing({ ...editing, expr: e.target.value })
                    }
                  />
                </Field>
                <Field label="Message (CEL string)">
                  <textarea
                    className="code"
                    rows={2}
                    value={editing.message ?? ""}
                    onChange={(e) =>
                      setEditing({ ...editing, message: e.target.value })
                    }
                  />
                </Field>
              </>
            ) : (
              <p className="muted">
                The template {editing.template} supplies the condition and
                message.
              </p>
            )}
            <Field
              helpDoc="compliance"
              label="At admission"
              hint="approve holds the change for an approval of exactly that content, valid 24 hours on that server"
            >
              <select
                value={editing.admission}
                onChange={(e) =>
                  setEditing({ ...editing, admission: e.target.value })
                }
              >
                {["off", "audit", "warn", "approve", "enforce"].map((a) => (
                  <option key={a}>{a}</option>
                ))}
              </select>
            </Field>
            <Field label="Severity">
              <select
                value={editing.severity}
                onChange={(e) =>
                  setEditing({ ...editing, severity: e.target.value })
                }
              >
                {["critical", "high", "medium", "low", "info"].map((s) => (
                  <option key={s}>{s}</option>
                ))}
              </select>
            </Field>
            {test && (
              <p className="notice" role="status">
                {test}
              </p>
            )}
            <div className="button-row">
              <Button
                busyLabel="Previewing…"
                type="button"
                onClick={() => preview()}
              >
                Preview on Inventory
              </Button>
              <button className="primary">Save</button>
            </div>
          </form>
        </Modal>
      )}
    </>
  );
}

function Admissions() {
  const [list, setList] = useState<Admission[]>([]);
  useEffect(() => {
    void api<Admission[]>("/compliance/admissions").then(setList);
  }, []);
  const tone: Record<string, string> = {
    blocked: "danger",
    approval: "warning",
    approved: "success",
    warned: "warning",
    passed: "success",
  };
  return list.length === 0 ? (
    <Empty title="No Admission Decisions">
      <HelpTip as="span" doc="compliance">
        Changes that break admission policies are listed here.
      </HelpTip>
    </Empty>
  ) : (
    <Table
      label="Admission decisions"
      head={["When", "Change", "Outcome", "Breaches", "By"]}
    >
      {list.map((a) => (
        <tr key={a.id}>
          <td>{when(a.at)}</td>
          <td>
            {a.hook}: {a.subject}
          </td>
          <td>
            <Badge tone={tone[a.outcome]}>{a.outcome}</Badge>
          </td>
          <td>{a.breaches.map((b) => `${b.name}: ${b.message}`).join("; ")}</td>
          <td>{a.actor}</td>
        </tr>
      ))}
    </Table>
  );
}

// detectorNames name drift detectors for people.
const detectorNames: Record<string, string> = { "git-stack": "Git Stack" };

function DriftTab({
  operator,
  onJob,
}: {
  operator: boolean;
  onJob: (id: string) => void;
}) {
  const [list, setList] = useState<Drift[]>([]);
  const [diff, setDiff] = useState<Drift>();
  // reviewing is the Git Stack whose differences from Git are open.
  const [reviewing, setReviewing] = useState<Stack | null>(null);
  const review = (asset: string) =>
    void api<Stack[]>("/stacks")
      .then((list) => {
        const s = list.find((x) => "stack:" + x.id === asset);
        if (s) setReviewing(s);
        else setError("The Stack was not found");
      })
      .catch((e) => setError(message(e)));
  const [error, setError] = useState("");
  const load = () =>
    void api<Drift[]>("/compliance/drift")
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(load, []);
  // Drift checks publish what they find, so the list follows them.
  useLive(["api:/compliance/drift"], load);
  const check = async () => {
    try {
      const j = await api<{ id: string }>(
        "/compliance/drift/check",
        "POST",
        {},
      );
      onJob(j.id);
    } catch (e) {
      setError(message(e));
    }
  };
  return (
    <>
      <ErrorBox error={error} />
      {operator && (
        <div className="toolbar">
          <Button busyLabel="Checking…" type="button" onClick={() => check()}>
            Check for Drift Now
          </Button>
        </div>
      )}
      {list.length === 0 ? (
        <Empty title="No Drift">
          What runs matches what was saved, deployed and approved.
        </Empty>
      ) : (
        <Table
          label="Drift"
          head={["Asset", "Item", "Kind", "Desired", "Actual", "Since"]}
        >
          {list.map((d, i) => (
            <tr key={d.id}>
              <td>
                {d.assetName ?? d.asset}
                <br />
                <small className="muted">
                  {detectorNames[d.detector] ?? d.detector}
                </small>
                {d.detector === "git-stack" &&
                  list.findIndex(
                    (x) => x.asset === d.asset && x.detector === "git-stack",
                  ) === i && (
                    <>
                      <br />
                      <button
                        type="button"
                        className="text-button"
                        onClick={() => review(d.asset)}
                      >
                        Review Git Differences
                      </button>
                    </>
                  )}
              </td>
              <td>
                {d.diff ? (
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => setDiff(d)}
                  >
                    {d.key}
                  </button>
                ) : (
                  d.key
                )}
              </td>
              <td>{d.kind}</td>
              <td>{d.desired}</td>
              <td>{d.actual}</td>
              <td>{when(d.firstSeen)}</td>
            </tr>
          ))}
        </Table>
      )}
      {reviewing && (
        <DriftDialog stack={reviewing} onClose={() => setReviewing(null)} />
      )}
      {diff && (
        <Modal title={diff.key} onClose={() => setDiff(undefined)} wide>
          <pre className="code">{diff.diff}</pre>
        </Modal>
      )}
    </>
  );
}

const waiverActions = {
  approve: "Approve Waiver",
  reject: "Reject Waiver",
  revoke: "Revoke Waiver",
};

function Waivers({ admin, userId }: { admin: boolean; userId: string }) {
  const [list, setList] = useState<Waiver[]>([]);
  const [error, setError] = useState("");
  const load = () =>
    void api<Waiver[]>("/compliance/waivers")
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(load, []);
  const [asked, setAsked] = useState<{
    id: string;
    action: "approve" | "reject" | "revoke";
  } | null>(null);
  return (
    <>
      <ErrorBox error={error} />
      {asked && (
        <ReviewDialog
          title={waiverActions[asked.action]}
          confirmLabel={waiverActions[asked.action]}
          danger={asked.action === "revoke"}
          load={() =>
            api<Review>(
              `/compliance/waivers/${asked.id}/review?action=${asked.action}`,
            )
          }
          onConfirm={async () => {
            const path = "/compliance/waivers/" + asked.id;
            if (asked.action === "revoke") await api(path, "DELETE");
            else
              await api(path + "/decision", "POST", {
                approve: asked.action === "approve",
              });
            setAsked(null);
            load();
          }}
          onClose={() => setAsked(null)}
        />
      )}
      {list.length === 0 ? (
        <Empty title="No Waivers">
          <HelpTip as="span" doc="compliance">
            Accepted risk, with owners and expiry dates, is listed here.
          </HelpTip>
        </Empty>
      ) : (
        <Table
          label="Waivers"
          head={[
            "Reason",
            "Kind",
            "Severity",
            "Owner",
            "Expires",
            "Status",
            "",
          ]}
        >
          {list.map((w) => (
            <tr key={w.source + w.id}>
              <td>
                {w.reason}
                {w.source !== "compliance" && (
                  <small className="muted"> (vulnerability exception)</small>
                )}
              </td>
              <td>{w.kind}</td>
              <td>
                <Badge tone={sevTone[w.severity]}>{w.severity}</Badge>
              </td>
              <td>
                {w.ownerName}
                {w.source === "compliance" && !w.ownerActive && (
                  <Badge tone="warning">owner left</Badge>
                )}
              </td>
              <td>{formatDate(w.expiresAt)}</td>
              <td>{w.status}</td>
              <td>
                {w.source === "compliance" &&
                  admin &&
                  w.status === "pending" && (
                    <>
                      <button
                        type="button"
                        onClick={() =>
                          setAsked({ id: w.id, action: "approve" })
                        }
                      >
                        Approve
                      </button>{" "}
                      <button
                        type="button"
                        onClick={() => setAsked({ id: w.id, action: "reject" })}
                      >
                        Reject
                      </button>
                    </>
                  )}
                {w.source === "compliance" &&
                  (w.status === "active" || w.status === "pending") &&
                  (admin || userId) && (
                    <button
                      type="button"
                      onClick={() => setAsked({ id: w.id, action: "revoke" })}
                    >
                      Revoke
                    </button>
                  )}
              </td>
            </tr>
          ))}
        </Table>
      )}
    </>
  );
}

function Remediation({
  admin,
  operator,
  onJob,
}: {
  admin: boolean;
  operator: boolean;
  onJob: (id: string) => void;
}) {
  const [list, setList] = useState<Plan[]>([]);
  const [error, setError] = useState("");
  const load = () =>
    void api<Plan[]>("/compliance/plans")
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(load, []);
  const [asked, setAsked] = useState<{
    plan: Plan;
    action: "approval" | "run";
  } | null>(null);
  const act = async (path: string, body?: unknown) => {
    try {
      const r = await api<{ id?: string; state?: string }>(path, "POST", body);
      if (r?.state && r.id) onJob(r.id);
      load();
    } catch (e) {
      setError(message(e));
    }
  };
  return (
    <>
      <ErrorBox error={error} />
      {asked && (
        <ReviewDialog
          title={
            (asked.action === "run" ? "Run " : "Request Approval of ") +
            asked.plan.name
          }
          confirmLabel={
            asked.action === "run" ? "Run Plan" : "Request Approval"
          }
          load={() =>
            api<Review>(
              `/compliance/plans/${asked.plan.id}/review?action=${asked.action}`,
            )
          }
          onConfirm={async () => {
            const r = await api<{ id?: string; state?: string }>(
              `/compliance/plans/${asked.plan.id}/${asked.action}`,
              "POST",
              asked.action === "run" ? { when: "now" } : undefined,
            );
            setAsked(null);
            if (r?.state && r.id) onJob(r.id);
            load();
          }}
          onClose={() => setAsked(null)}
        />
      )}
      {list.length === 0 ? (
        <Empty title="No Plans">
          <HelpTip as="span" doc="compliance">
            Select findings and choose Fix Selected to build a plan.
          </HelpTip>
        </Empty>
      ) : (
        list.map((p) => (
          <section key={p.id} className="card">
            <h3>
              {p.name}{" "}
              <Badge
                tone={
                  p.status === "done"
                    ? "success"
                    : p.status === "failed"
                      ? "danger"
                      : "neutral"
                }
              >
                {p.status}
              </Badge>
            </h3>
            <ul>
              {p.steps.map((s, i) => (
                <li key={i}>
                  {s.name}: {s.label} ({s.findings.length})
                  {s.status ? ` — ${s.status}` : ""}
                </li>
              ))}
            </ul>
            <div className="button-row">
              {operator && (
                <button
                  type="button"
                  onClick={() => void act(`/compliance/plans/${p.id}/dry-run`)}
                >
                  Dry Run
                </button>
              )}
              {operator &&
                (p.status === "draft" || p.status === "rejected") && (
                  <button
                    type="button"
                    onClick={() => setAsked({ plan: p, action: "approval" })}
                  >
                    Request Approval
                  </button>
                )}
              {admin && p.status === "approved" && (
                <button
                  type="button"
                  className="primary"
                  onClick={() => setAsked({ plan: p, action: "run" })}
                >
                  Run
                </button>
              )}
            </div>
          </section>
        ))
      )}
    </>
  );
}

function Reports() {
  const [kind, setKind] = useState("framework");
  const [framework, setFramework] = useState("soc2-2017");
  const [format, setFormat] = useState("pdf");
  const [list, setList] = useState<Report[]>([]);
  useEffect(() => {
    void api<Report[]>("/compliance/reports").then(setList);
  }, []);
  const href = `/api/compliance/reports/${kind}?format=${format}&framework=${framework}`;
  return (
    <>
      <div className="toolbar">
        <select
          aria-label="Report"
          value={kind}
          onChange={(e) => setKind(e.target.value)}
        >
          {[
            "framework",
            "asset",
            "waivers",
            "drift",
            "admissions",
            "executive",
          ].map((k) => (
            <option key={k}>{k}</option>
          ))}
        </select>
        {kind === "framework" && (
          <select
            aria-label="Framework"
            value={framework}
            onChange={(e) => setFramework(e.target.value)}
          >
            {[
              "soc2-2017",
              "iso27001-2022",
              "cis-controls-v8",
              "cis-linux",
              "cis-docker",
              "cis-kubernetes",
            ].map((f) => (
              <option key={f}>{f}</option>
            ))}
          </select>
        )}
        <select
          aria-label="Format"
          value={format}
          onChange={(e) => setFormat(e.target.value)}
        >
          {["pdf", "csv", "json"].map((f) => (
            <option key={f}>{f}</option>
          ))}
        </select>
        <a className="button primary" href={href} download>
          Download
        </a>
      </div>
      <p className="muted">
        {DISCLAIMER} Reports cover the assets you may see; each file's SHA-256
        is recorded below.
      </p>
      <Table
        label="Generated reports"
        head={["When", "Report", "Format", "SHA-256", "By"]}
      >
        {list.map((r) => (
          <tr key={r.id}>
            <td>{when(r.at)}</td>
            <td>{r.kind}</td>
            <td>{r.format}</td>
            <td>
              <code>{r.sha256.slice(0, 16)}…</code>
            </td>
            <td>{r.actor}</td>
          </tr>
        ))}
      </Table>
    </>
  );
}

function SettingsTab({ admin }: { admin: boolean }) {
  const [s, setS] = useState<Record<string, unknown>>();
  const [stored, setStored] = useState<Record<string, unknown>>();
  const [error, setError] = useState("");
  const show = (x: Record<string, unknown>) => {
    setS(x);
    setStored(x);
  };
  useEffect(() => {
    void api<Record<string, unknown>>("/compliance/settings").then(show);
  }, []);
  if (!s) return null;
  const save = async (e: FormEvent) => {
    e.preventDefault();
    try {
      show(await api("/compliance/settings", "PUT", s));
      setError("");
    } catch (err) {
      setError(message(err));
    }
  };
  const num = (k: string, label: string) => (
    <Field label={label}>
      <input
        type="number"
        disabled={!admin}
        value={String(s[k] ?? "")}
        onChange={(e) => setS({ ...s, [k]: Number(e.target.value) })}
      />
    </Field>
  );
  const gitStacks = (s.gitStacks ?? {}) as Record<string, number>;
  const git = (k: string, label: string) => (
    <Field label={label}>
      <input
        type="number"
        min={0}
        disabled={!admin}
        value={String(gitStacks[k] ?? 0)}
        onChange={(e) =>
          setS({
            ...s,
            gitStacks: { ...gitStacks, [k]: Number(e.target.value) },
          })
        }
      />
    </Field>
  );
  return (
    <form onSubmit={save}>
      <SettingScope scope="instance" changed={differs(s, stored)} />

      <ErrorBox error={error} />
      {num("scanHours", "Hours between scheduled scans")}
      {num("tlsHours", "Hours between TLS checks")}
      {num("driftMinutes", "Minutes between drift checks")}
      {git(
        "graceMinutes",
        "Minutes Git Stack drift lasts before it is a finding",
      )}
      {git(
        "behindAlertHours",
        "Hours behind origin before it is a medium finding (0: never)",
      )}
      {num("resultDays", "Keep scan results (days)")}
      {num("scoreDays", "Keep score history (days)")}
      {admin && (
        <div className="button-row">
          <button className="primary">Save</button>
        </div>
      )}
    </form>
  );
}
