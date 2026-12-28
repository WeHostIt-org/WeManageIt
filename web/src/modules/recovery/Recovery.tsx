// Recovery (docs/RECOVERY.md): the readiness score of the services you can
// see, every point it lost and why, the least ready services, and
// evaluating now. Objectives and coverage per service are on Recovery
// objectives.
import { useCallback, useEffect, useState } from "react";
import { RefreshCw, Settings2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Empty, ErrorBox, SectionTitle } from "../../components/ui";
import { Ago, MetricStrip, Panel, Status } from "../../components/workspace";
import ScoreBasis, { plural } from "../../components/ScoreBasis";
import { formatDateTime } from "../../lib/datetime";
import RecoverySettings from "./RecoverySettings";
import {
  kindLabel,
  lossesTotal,
  objectivesLink,
  protectionLabel,
  protectionTone,
  scoreText,
  scoreTone,
  type Overview,
} from "./model";
import "./recovery.css";

export default function RecoveryPage() {
  const [o, setO] = useState<Overview | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false),
    [settings, setSettings] = useState(false);
  const load = useCallback(async () => {
    try {
      setO(await api<Overview>("/recovery/overview"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/recovery*"], load);
  async function evaluate() {
    setBusy(true);
    setNotice("");
    try {
      await api("/recovery/evaluate", "POST");
      setNotice("Coverage evaluated.");
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const actions = o && (o.canManage || o.canConfigure) && (
    <div className="toolbar" role="group" aria-label="Recovery">
      {o.canManage && (
        <button type="button" disabled={busy} onClick={() => void evaluate()}>
          <RefreshCw size={16} aria-hidden="true" />{" "}
          {busy ? "Evaluating…" : "Evaluate Now"}
        </button>
      )}
      {o.canConfigure && (
        <button type="button" onClick={() => setSettings(true)}>
          <Settings2 size={16} aria-hidden="true" /> Settings
        </button>
      )}
    </div>
  );
  return (
    <>
      <SectionTitle
        helpDoc="recovery"
        eyebrow="BACKUP & RECOVERY"
        title="Recovery"
        description="How ready the services you can see are to come back: backups against each RPO, restore tests, copies and sites. Unknown counts as not ready."
        action={actions}
      />
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      {settings && (
        <RecoverySettings
          onClose={() => setSettings(false)}
          onSaved={() => {
            setNotice("Settings saved. Coverage is evaluated again.");
            void load();
          }}
        />
      )}
      {!o ? (
        !error && <LoadingPlaceholder label="Loading…" kind="overview" />
      ) : !o.collectedAt ? (
        <Empty
          title="Not Evaluated Yet"
          action={
            o.canManage ? (
              <button
                type="button"
                className="primary"
                disabled={busy}
                onClick={() => void evaluate()}
              >
                Evaluate Now
              </button>
            ) : undefined
          }
        >
          Coverage is evaluated a minute after Core starts, then on the interval
          in the settings.
        </Empty>
      ) : (
        <OverviewBody o={o} />
      )}
    </>
  );
}

function OverviewBody({ o }: { o: Overview }) {
  const r = o.readiness,
    c = o.counts;
  return (
    <>
      <p className="muted">
        Evaluated <Ago at={o.collectedAt!} />
      </p>
      {o.stale && (
        <p className="notice warning" role="status">
          These facts are too old to rely on, so every service reads as unknown
          until coverage is evaluated again.
        </p>
      )}
      {o.problems.length > 0 && (
        <ul className="notice warning plain-list" role="status">
          {o.problems.map((p) => (
            <li key={p}>{p}</li>
          ))}
        </ul>
      )}
      <div className="recovery-top">
        <Panel title="Readiness Score">
          <div className="recovery-score">
            <strong>{scoreText(r)}</strong>
            {r.score !== null && <span className="muted">of 100</span>}
          </div>
          <Status tone={scoreTone(r.score)}>
            {r.score === null
              ? "Nothing to judge"
              : `${r.services} ${r.services === 1 ? "service" : "services"} judged`}
          </Status>
        </Panel>
        <Panel title="Points Lost" flush>
          {r.losses.length === 0 ? (
            <p className="panel-text">
              {r.score === null ? "Nothing to judge." : "No points lost."}
            </p>
          ) : (
            <div className="table-scroll">
              <table
                className="recovery-losses"
                aria-label="Points lost by finding"
              >
                <thead>
                  <tr>
                    <th>Finding</th>
                    <th>Services</th>
                    <th className="numeric">Points</th>
                  </tr>
                </thead>
                <tbody>
                  {r.losses.map((l) => (
                    <tr key={l.code}>
                      <td>{l.label}</td>
                      <td>{l.services}</td>
                      <td className="numeric">−{l.points.toFixed(1)}</td>
                    </tr>
                  ))}
                </tbody>
                <tfoot>
                  <tr>
                    <th scope="row" colSpan={2}>
                      Total
                    </th>
                    <td className="numeric">−{lossesTotal(r).toFixed(1)}</td>
                  </tr>
                </tfoot>
              </table>
            </div>
          )}
        </Panel>
      </div>
      <ScoreBasis
        basis={{
          source:
            "Backup jobs, the copies they made, restore tests and the objectives of each service",
          counted: `${r.services} of ${plural(c.services, "service")} you can see`,
          leftOut: `${plural(c.stateless, "stateless service")} and ${plural(c.excluded, "service")} out of scope`,
          period: `The evaluation of ${formatDateTime(o.collectedAt!)}`,
          how: "The average of each service's score. A service starts at 100 and loses points for each finding.",
        }}
        links={[
          { label: "Show Services and Findings", href: objectivesLink() },
        ]}
      />
      <MetricStrip
        label="Coverage"
        items={[
          { label: "Services", value: String(c.services) },
          {
            label: "Backed Up",
            value: String(c.protected),
            detail: `${c.partial} partly`,
          },
          { label: "No Backup", value: String(c.none) },
          { label: "Unknown", value: String(c.unknown) },
          {
            label: "RPO Missed",
            value: String(c.rpoBreached),
            detail: `${c.rpoNotSet} without an RPO`,
          },
          { label: "Not Restore-Tested", value: String(c.untested) },
          {
            label: "One Copy or Same Site",
            value: String(c.singleCopy + c.sameSite),
          },
        ]}
      />
      <Panel
        title="Least Ready"
        flush
        action={
          <a className="button" href={objectivesLink()}>
            All Services
          </a>
        }
      >
        {o.worst.length === 0 ? (
          <p className="panel-text">Every service you can see is ready.</p>
        ) : (
          <div className="table-scroll">
            <table aria-label="Least ready services">
              <thead>
                <tr>
                  <th>Service</th>
                  <th>Backup</th>
                  <th>Main Finding</th>
                  <th className="numeric">Score</th>
                </tr>
              </thead>
              <tbody>
                {o.worst.map((s) => (
                  <tr key={s.key}>
                    <td>
                      <a href={objectivesLink({ service: s.key })}>{s.name}</a>
                      <div className="muted">{kindLabel(s.kind)}</div>
                    </td>
                    <td>
                      <Status tone={protectionTone(s.protection)}>
                        {protectionLabel(s.protection)}
                      </Status>
                    </td>
                    <td className="recovery-wrap">
                      {s.findings[0]?.message ?? ""}
                    </td>
                    <td className="numeric">
                      <Status tone={scoreTone(s.score)}>{s.score}</Status>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
    </>
  );
}
