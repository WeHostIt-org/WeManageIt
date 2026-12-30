import type { ReactNode } from "react";
import { ArrowRight } from "lucide-react";
import { Badge, ErrorBox, Modal, TableWrap } from "../../components/ui";
import { formatDateTime } from "../../lib/datetime";
import { pageHash } from "../../lib/workspaces";
import {
  changeLabels,
  changeTones,
  checkLabels,
  duration,
  findings,
  findingTone,
  splitRef,
  stateLabels,
  stateTones,
  versionOf,
  type Proposal,
  type Update,
} from "./model";

/** Versions lists what each image goes from and to. */
export function Versions({ updates }: { updates: Update[] }) {
  const seen = new Set<string>();
  return (
    <>
      {updates
        .filter((u) => !seen.has(u.from + u.to) && seen.add(u.from + u.to))
        .map((u) => (
          <span className="update-versions" key={u.from + u.to}>
            <small className="mono">{splitRef(u.from).name}</small>
            <span className="mono">
              {versionOf(u.from)} <ArrowRight size={13} aria-hidden="true" />
              <span className="sr-only">to</span> {versionOf(u.to)}
            </span>
          </span>
        ))}
    </>
  );
}

const ruleLabels = {
  block: "Refused",
  approve: "Needs Approval",
  warn: "Warning",
};

// ProposalDialog is everything a reviewer needs to decide on one update.
export default function ProposalDialog({
  proposal: p,
  actions,
  onClose,
}: {
  proposal: Proposal;
  actions: ReactNode;
  onClose: () => void;
}) {
  const e = p.evidence;
  return (
    <Modal title={p.title} onClose={onClose} wide>
      <div className="update-proposal">
        <div className="chips">
          <Badge tone={stateTones[p.state]}>{stateLabels[p.state]}</Badge>
          <Badge tone={changeTones[p.change]}>{changeLabels[p.change]}</Badge>
          {p.kind === "repository" && p.state === "open" && (
            <Badge
              tone={
                p.checks === "failed"
                  ? "bad"
                  : p.checks === "passed"
                    ? "good"
                    : "neutral"
              }
            >
              {checkLabels[p.checks]}
            </Badge>
          )}
          {p.revert && <Badge tone="warn">Revert</Badge>}
          {p.tampered && <Badge tone="bad">Request Changed</Badge>}
        </div>
        {actions}
        {p.tampered && (
          <ErrorBox
            error={`The request was changed at the provider: ${p.tampered}. WeManageIt does not merge it.`}
          />
        )}
        {p.message && !p.tampered && (
          <p className="notice" role="note">
            {p.message}
          </p>
        )}
        {p.edited && (
          <p className="notice" role="note">
            Someone else committed to this branch, so WeManageIt leaves it
            alone. Merge it in the Git provider.
          </p>
        )}
        <h3>What Changes</h3>
        <TableWrap>
          <table aria-label="What changes">
            <thead>
              <tr>
                <th>Image</th>
                <th>From</th>
                <th>To</th>
                <th>Where</th>
              </tr>
            </thead>
            <tbody>
              {p.updates.map((u) => (
                <tr key={u.path + u.where + u.from}>
                  <td className="mono">{splitRef(u.from).name}</td>
                  <td className="mono">{versionOf(u.from)}</td>
                  <td className="mono">
                    {versionOf(u.to)}
                    {u.digest && !splitRef(u.to).digest && (
                      <small title={u.digest}>
                        content {u.digest.slice(7, 19)}
                      </small>
                    )}
                  </td>
                  <td>
                    <span className="mono">
                      {u.path}
                      {u.line > 0 && `:${u.line}`}
                    </span>
                    {u.where !== u.path && <small>{u.where}</small>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
        <h3>Known Vulnerabilities</h3>
        <TableWrap>
          <table aria-label="Known vulnerabilities">
            <thead>
              <tr>
                <th>Image</th>
                <th>Now</th>
                <th>After</th>
                <th>Source</th>
              </tr>
            </thead>
            <tbody>
              {e.findings.map((f) => (
                <tr key={f.from + f.to}>
                  <td>
                    <span className="mono">{splitRef(f.to).name}</span>
                    {f.policy && (
                      <small className="connection-error">
                        A policy refuses it: {f.policy}
                      </small>
                    )}
                  </td>
                  <td>
                    <Badge tone={findingTone(f.before)}>
                      {findings(f.before)}
                    </Badge>
                  </td>
                  <td>
                    <Badge tone={findingTone(f.after)}>
                      {findings(f.after)}
                    </Badge>
                  </td>
                  <td>
                    {f.source.startsWith("https://") ? (
                      <a
                        href={f.source}
                        target="_blank"
                        rel="noopener noreferrer"
                      >
                        Code and Release Notes
                        <span className="sr-only"> (opens in a new tab)</span>
                      </a>
                    ) : (
                      <span className="muted">Not published</span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
        {e.findings.some((f) => f.notes) && (
          <>
            <h3>Release Notes</h3>
            {e.findings.map(
              (f) =>
                f.notes && (
                  <details key={f.from + f.to}>
                    <summary>
                      <span className="mono">{splitRef(f.to).name}</span>{" "}
                      {f.notes.version}
                    </summary>
                    <pre className="update-notes">{f.notes.text}</pre>
                    {f.notes.url.startsWith("https://") && (
                      <a
                        href={f.notes.url}
                        target="_blank"
                        rel="noopener noreferrer"
                      >
                        {f.notes.cut ? "Read the Rest" : "Open the Release"}
                        <span className="sr-only"> (opens in a new tab)</span>
                      </a>
                    )}
                  </details>
                ),
            )}
          </>
        )}
        <h3>Effect</h3>
        <dl className="facts">
          <div>
            <dt>Restarts</dt>
            <dd>
              {e.affected.length === 0
                ? "Nothing WeManageIt deploys"
                : e.affected.map((a) => (
                    <div key={a.kind + a.id + a.name}>
                      {a.name}
                      {a.alerts > 0 && (
                        <>
                          {" "}
                          <Badge tone="warn">
                            {a.alerts} open{" "}
                            {a.alerts === 1 ? "alert" : "alerts"}
                          </Badge>
                        </>
                      )}
                      {a.owner && <small>Owned by {a.owner}</small>}
                      {a.readiness?.map((r) => (
                        <small key={r.service}>
                          Readiness of {r.service}:{" "}
                          {r.level || "below the lowest level"} ({r.score}%)
                        </small>
                      ))}
                    </div>
                  ))}
            </dd>
          </div>
          {e.affected.some((a) => a.rules?.length) && (
            <div>
              <dt>Deploy policies</dt>
              <dd>
                {e.affected.flatMap((a) =>
                  (a.rules ?? []).map((r) => (
                    <div key={a.id + r.message}>
                      <Badge
                        tone={
                          r.mode === "block"
                            ? "bad"
                            : r.mode === "approve"
                              ? "warn"
                              : "neutral"
                        }
                      >
                        {ruleLabels[r.mode]}
                      </Badge>{" "}
                      {a.name}: {r.message}
                    </div>
                  )),
                )}
              </dd>
            </div>
          )}
          <div>
            <dt>Watched by</dt>
            <dd>
              {e.monitors.length === 0 ? (
                "No monitor"
              ) : (
                <a href={pageHash("Monitors")}>
                  {e.monitors.map((m) => m.name).join(", ")}
                </a>
              )}
            </dd>
          </div>
          <div>
            <dt>Expected interruption</dt>
            <dd>
              {e.downtimeSeconds
                ? `About ${e.downtimeSeconds < 120 ? `${e.downtimeSeconds} seconds` : `${Math.round(e.downtimeSeconds / 60)} minutes`}, as the last updates took`
                : "Unknown. Each container restarts once"}
            </dd>
          </div>
          <div>
            <dt>Going back</dt>
            <dd>{e.rollback}</dd>
          </div>
          <div>
            <dt>Proposed</dt>
            <dd>{formatDateTime(p.createdAt)}</dd>
          </div>
          {p.appliedAt && (
            <div>
              <dt>Applied</dt>
              <dd>
                {formatDateTime(p.appliedAt)}
                {p.actor &&
                  ` by ${p.automatic ? "the bot, for " : ""}${p.actor}`}
                {p.since &&
                  `, ${duration((Date.parse(p.appliedAt) - Date.parse(p.since)) / 3_600_000)} after it was first seen`}
              </dd>
            </div>
          )}
          {p.url && (
            <div>
              <dt>Request</dt>
              <dd>
                <a href={p.url} target="_blank" rel="noopener noreferrer">
                  Request {p.number}
                  <span className="sr-only"> (opens in a new tab)</span>
                </a>{" "}
                from <span className="mono">{p.branch}</span>
              </dd>
            </div>
          )}
        </dl>
      </div>
    </Modal>
  );
}
