import { useState } from "react";
import { ExternalLink, Plus, RefreshCw } from "lucide-react";
import ActionGroup from "../../components/ActionGroup";
import { confirmAction } from "../../components/ConfirmDialog";
import { HelpTip } from "../../components/HelpTip";
import { knownCount, ListState, ReadStatus } from "../../components/ListState";
import {
  Badge,
  Empty,
  ErrorBox,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Ago, Tabs } from "../../components/workspace";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { usePoll } from "../../lib/poll";
import { targetTitle } from "../../lib/target";
import { JobDialog, type Job } from "../jobs/Executions";
import {
  canApply,
  canGoBack,
  changeLabels,
  changeTones,
  duration,
  findings,
  findingTone,
  imageLabels,
  imageTones,
  kindLabels,
  policyText,
  splitRef,
  stateLabels,
  stateTones,
  versionOf,
  type BotEvent,
  type Image,
  type Overview,
  type Proposal,
  type Source,
} from "./model";
import ProposalDialog, { Versions } from "./ProposalDialog";
import RulesPanel from "./RulesPanel";
import SettingsPanel from "./SettingsPanel";
import SourceDialog from "./SourceDialog";

type TabId =
  "proposals" | "images" | "sources" | "rules" | "activity" | "settings";

// UpdateProposals is where newer image versions wait for a decision: merge
// requests in Git for what is deployed from Git, and changes to review here
// for Stacks and containers WeManageIt keeps itself.
export default function UpdateProposals({ admin }: { admin: boolean }) {
  const [tab, setTab] = useState<TabId>("proposals"),
    [past, setPast] = useState(false),
    [source, setSource] = useState<Source | "new" | null>(null),
    [open, setOpen] = useState(""),
    [job, setJob] = useState(""),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  const overview = useList<Overview>("/update-bot", { isEmpty: () => false });
  const proposals = useList<Proposal[]>(
    "/update-bot/proposals?state=" + (past ? "past" : "open"),
  );
  const sources = useList<Source[]>("/update-bot/sources");
  const o = overview.data;
  const reload = () => {
    void overview.retry();
    void proposals.retry();
    void sources.retry();
  };
  // A proposal that is being applied or watched changes by itself.
  const moving = proposals.data?.some(
    (p) => p.state === "applying" || p.state === "watching",
  );
  usePoll(() => void proposals.retry(), moving ? 15000 : null);

  async function act(fn: () => Promise<unknown>, done?: string) {
    setBusy(true);
    setNotice("");
    setError("");
    try {
      const v = (await fn()) as Partial<Job> & { jobId?: string };
      // An execution to follow, or the changed proposal itself.
      if (v?.id && v.kind?.startsWith("updatebot.")) setJob(v.id);
      else if (done) setNotice(done);
      reload();
      return true;
    } catch (e) {
      setError(message(e));
      return false;
    } finally {
      setBusy(false);
    }
  }
  const scan = (s: Source) =>
    act(() => api("/update-bot/sources/" + s.id + "/scan", "POST"));
  async function apply(p: Proposal) {
    const git = p.kind === "repository";
    const names = p.evidence.affected.map((a) => a.name);
    const sure = await confirmAction({
      title: targetTitle(git ? "Merge" : "Apply", {
        kind: "Update Proposal",
        names: [p.title],
      }),
      body:
        (names.length
          ? `This restarts ${names.join(", ")}. `
          : "No Stack here deploys from these files. ") +
        (git
          ? "A failed update can be reverted from here."
          : "WeManageIt puts the previous version back when it is not healthy."),
      confirmLabel: git ? "Merge Request" : "Apply Update",
    });
    if (sure)
      await act(
        () => api("/update-bot/proposals/" + p.id + "/apply", "POST"),
        "Merged. Its Stacks are watched for a while.",
      );
  }
  async function close(p: Proposal) {
    const sure = await confirmAction({
      title: targetTitle("Close", {
        kind: "Update Proposal",
        names: [p.title],
      }),
      body: "These versions are not proposed again. The next ones are.",
      confirmLabel: "Close Proposal",
      danger: true,
    });
    if (sure)
      await act(
        () => api("/update-bot/proposals/" + p.id + "/close", "POST"),
        "Closed. These versions are not proposed again.",
      );
  }
  async function goBack(p: Proposal) {
    const git = p.kind === "repository";
    const sure = await confirmAction({
      title: targetTitle(git ? "Propose Revert of" : "Roll Back", {
        kind: "Update",
        names: [p.title],
      }),
      body: git
        ? "A new request puts the previous versions back. Nothing changes until someone merges it."
        : "The previous images run again. Data the new version wrote stays as it is.",
      confirmLabel: git ? "Propose Revert" : "Roll Back",
      danger: !git,
    });
    if (sure)
      await act(
        () => api("/update-bot/proposals/" + p.id + "/rollback", "POST"),
        "A revert waits for review.",
      );
  }
  async function remove(s: Source) {
    const sure = await confirmAction({
      title: targetTitle("Remove", { kind: "Update Source", names: [s.name] }),
      body: "Its proposals and history go with it. Requests already open in Git stay open.",
      confirmLabel: "Remove Source",
      danger: true,
    });
    if (sure)
      await act(
        () => api("/update-bot/sources/" + s.id, "DELETE"),
        `${s.name} removed.`,
      );
  }

  const none = !!sources.data && sources.data.length === 0;
  const add = admin ? (
    <button type="button" onClick={() => setSource("new")}>
      Add Source
    </button>
  ) : undefined;
  const shown = proposals.data?.find((p) => p.id === open);
  const actions = (p: Proposal, variant: "row" | "header" = "row") => {
    const git = p.kind === "repository";
    const can = canApply(p);
    return (
      <ActionGroup
        target={p.title}
        variant={variant}
        main={[
          ...(variant === "row"
            ? [{ label: "Review", onSelect: () => setOpen(p.id) }]
            : []),
          ...(admin && p.state === "open"
            ? [
                {
                  label: git ? "Merge" : "Apply",
                  disabled: busy || !can.ok,
                  reason: can.why,
                  onSelect: () => void apply(p),
                },
              ]
            : []),
          ...(admin && canGoBack(p)
            ? [
                {
                  label: git ? "Propose Revert" : "Roll Back",
                  disabled: busy,
                  onSelect: () => void goBack(p),
                },
              ]
            : []),
        ]}
        more={[
          ...(p.jobId
            ? [{ label: "View Execution", onSelect: () => setJob(p.jobId) }]
            : []),
          ...(admin && p.state === "open"
            ? [
                {
                  label: "Close Proposal",
                  danger: true,
                  disabled: busy,
                  onSelect: () => void close(p),
                },
              ]
            : []),
        ]}
      />
    );
  };

  return (
    <>
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            reload();
          }}
        />
      )}
      {source && o && (
        <SourceDialog
          source={source === "new" ? null : source}
          kinds={o.kinds}
          onClose={() => setSource(null)}
          onSaved={(s, added) => {
            setSource(null);
            setNotice(`${s.name} saved.`);
            reload();
            if (added) {
              setTab("sources");
              void scan(s);
            }
          }}
        />
      )}
      {shown && (
        <ProposalDialog
          proposal={shown}
          actions={actions(shown, "header")}
          onClose={() => setOpen("")}
        />
      )}
      <SectionTitle
        helpDoc="updatebot"
        eyebrow="KEEP CURRENT"
        title="Update Proposals"
        description="Newer image versions, each as one change to review. Nothing is applied until you say so."
        action={
          admin && (
            <button
              className="primary"
              disabled={!o}
              onClick={() => setSource("new")}
            >
              <Plus size={17} aria-hidden="true" />
              Add Source
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <ReadStatus read={overview} />
      {o && !o.settings.enabled && (
        <p className="notice" role="note">
          Update proposals are paused. Scans run only when you start them, and
          nothing is applied automatically.
        </p>
      )}
      <section className="update-summary" aria-label="Update summary">
        <div>
          <span>Waiting for review</span>
          <strong>{knownCount(overview, o?.open)}</strong>
          <small>
            {o?.waiting
              ? `${o.waiting} more held by limits or windows`
              : "Proposals open now"}
          </small>
        </div>
        <div>
          <span>Images behind</span>
          <strong>{knownCount(overview, o?.outdated.total)}</strong>
          <small>
            {o
              ? `${o.outdated.major} major, ${o.outdated.minor} minor, ${o.outdated.patch} patch, of ${o.images}`
              : " "}
          </small>
        </div>
        <div>
          <span>Behind over 30 days</span>
          <strong>{knownCount(overview, o?.outdated.older)}</strong>
          <small>
            {o ? `${o.outdated.severe} with critical or high findings` : " "}
          </small>
        </div>
        <div>
          <span>Mean time to update</span>
          <strong>
            {o
              ? o.hoursToUpdate === null
                ? "—"
                : duration(o.hoursToUpdate)
              : knownCount(overview, undefined)}
          </strong>
          <small>
            {o
              ? o.applied
                ? `${o.applied} applied in 90 days`
                : "None applied in 90 days"
              : " "}
          </small>
        </div>
      </section>
      <Tabs
        label="Update proposals"
        active={tab}
        onChange={(t) => setTab(t as TabId)}
        tabs={[
          { id: "proposals", label: "Proposals" },
          { id: "images", label: "Images" },
          { id: "sources", label: "Sources" },
          { id: "rules", label: "Rules" },
          { id: "activity", label: "Activity" },
          ...(admin ? [{ id: "settings", label: "Settings" }] : []),
        ]}
      >
        {tab === "proposals" && (
          <>
            <div className="toolbar">
              <select
                aria-label="Show proposals"
                value={past ? "past" : "open"}
                onChange={(e) => setPast(e.target.value === "past")}
              >
                <option value="open">Open</option>
                <option value="past">Past</option>
              </select>
            </div>
            <ListState
              read={proposals}
              loading="Loading proposals"
              empty={
                none ? (
                  <Empty title="No Sources Yet" action={add}>
                    Add a Git repository, a Stack or a Server, and newer image
                    versions wait here for your review.
                  </Empty>
                ) : (
                  <Empty
                    title={past ? "Nothing Decided Yet" : "Nothing to Review"}
                  >
                    {past
                      ? "Applied, closed and failed proposals show here."
                      : "No newer version waits for a decision."}
                  </Empty>
                )
              }
            >
              <TableWrap>
                <table aria-label="Proposals">
                  <thead>
                    <tr>
                      <th>Update</th>
                      <th>Versions</th>
                      <th>Known Vulnerabilities</th>
                      <th>State</th>
                      <th>Actions</th>
                    </tr>
                  </thead>
                  <tbody>
                    {proposals.data?.map((p) => (
                      <tr key={p.id}>
                        <td>
                          <strong>{p.title}</strong>
                          <small>
                            {p.source}
                            {p.evidence.affected.length > 0 &&
                              " · restarts " +
                                p.evidence.affected
                                  .slice(0, 3)
                                  .map((a) => a.name)
                                  .join(", ") +
                                (p.evidence.affected.length > 3
                                  ? ` and ${p.evidence.affected.length - 3} more`
                                  : "")}
                          </small>
                          {p.url && (
                            <small>
                              <a
                                href={p.url}
                                target="_blank"
                                rel="noopener noreferrer"
                              >
                                Request {p.number}
                                <ExternalLink size={13} aria-hidden="true" />
                                <span className="sr-only">
                                  {" "}
                                  (opens in a new tab)
                                </span>
                              </a>
                            </small>
                          )}
                        </td>
                        <td>
                          <Versions updates={p.updates.slice(0, 3)} />
                          {p.updates.length > 3 && (
                            <small>and {p.updates.length - 3} more</small>
                          )}
                          <Badge tone={changeTones[p.change]}>
                            {changeLabels[p.change]}
                          </Badge>
                        </td>
                        <td>
                          <Delta proposal={p} />
                        </td>
                        <td>
                          <Badge tone={stateTones[p.state]}>
                            {stateLabels[p.state]}
                          </Badge>
                          <small>
                            <Ago at={p.updatedAt} />
                          </small>
                          {(p.message ||
                            (p.state === "open" && canApply(p).why)) && (
                            <small>{p.message || canApply(p).why}</small>
                          )}
                        </td>
                        <td>{actions(p)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            </ListState>
          </>
        )}
        {tab === "images" && <Images sources={sources.data ?? []} add={add} />}
        {tab === "sources" && (
          <ListState
            read={sources}
            loading="Loading sources"
            empty={
              <Empty title="No Sources Yet" action={add}>
                Add a Git repository, a Stack or a Server to follow.
              </Empty>
            }
          >
            <TableWrap>
              <table aria-label="Sources">
                <thead>
                  <tr>
                    <th>Source</th>
                    <th>Policy</th>
                    <th>Last Scan</th>
                    <th>Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {sources.data?.map((s) => (
                    <tr key={s.id}>
                      <td>
                        <strong>{s.name}</strong>
                        <small>
                          {kindLabels[s.kind]} {s.targetName}
                          {s.branch && ` on ${s.branch}`}
                        </small>
                      </td>
                      <td>
                        {policyText(s)}
                        {s.policy.auto && (
                          <>
                            {" "}
                            <Badge tone="warn">Automatic</Badge>
                          </>
                        )}
                      </td>
                      <td>
                        {s.lastScan ? <Ago at={s.lastScan} /> : "Not yet"}
                        <small>
                          {s.enabled
                            ? `Next ${formatDateTime(s.nextScan)}`
                            : "Paused"}
                        </small>
                        {s.waiting > 0 && (
                          <small>{s.waiting} held by limits or windows</small>
                        )}
                        {s.error && (
                          <small className="connection-error">{s.error}</small>
                        )}
                      </td>
                      <td>
                        {admin && (
                          <ActionGroup
                            target={s.name}
                            main={[
                              {
                                label: "Scan Now",
                                icon: RefreshCw,
                                disabled: busy,
                                onSelect: () => void scan(s),
                              },
                              { label: "Edit", onSelect: () => setSource(s) },
                            ]}
                            more={[
                              {
                                label: "Remove Source",
                                danger: true,
                                disabled: busy,
                                onSelect: () => void remove(s),
                              },
                            ]}
                          />
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          </ListState>
        )}
        {tab === "rules" && (
          <RulesPanel admin={admin} sources={sources.data ?? []} />
        )}
        {tab === "activity" && <Activity />}
        {tab === "settings" && admin && (
          <SettingsPanel
            read={overview}
            onSaved={() => void overview.retry()}
          />
        )}
      </Tabs>
    </>
  );
}

/** Delta is a proposal's known vulnerabilities, now and after, added up
 * over its images. One image that was not scanned makes the sum unknown. */
function Delta({ proposal }: { proposal: Proposal }) {
  const sum = (side: "before" | "after") => {
    const list = proposal.evidence.findings.map((f) => f[side]);
    if (!list.length || list.some((c) => !c)) return null;
    return list.reduce((a, c) => ({
      critical: a!.critical + c!.critical,
      high: a!.high + c!.high,
      medium: a!.medium + c!.medium,
      low: a!.low + c!.low,
    }))!;
  };
  const before = sum("before"),
    after = sum("after");
  return (
    <div className="update-findings">
      <small>Now</small>
      <Badge tone={findingTone(before)}>{findings(before)}</Badge>
      <small>After</small>
      <Badge tone={findingTone(after)}>{findings(after)}</Badge>
    </div>
  );
}

function Images({
  sources,
  add,
}: {
  sources: Source[];
  add?: React.ReactNode;
}) {
  const [source, setSource] = useState(""),
    [state, setState] = useState(""),
    [q, setQ] = useState("");
  const read = useList<Image[]>(
    "/update-bot/images?" + new URLSearchParams({ source, state }),
  );
  const list = read.data?.filter((i) =>
    `${i.reference} ${i.path} ${i.where}`
      .toLowerCase()
      .includes(q.trim().toLowerCase()),
  );
  const clear = (
    <button
      type="button"
      onClick={() => {
        setSource("");
        setState("");
        setQ("");
      }}
    >
      Clear Filters
    </button>
  );
  const nothing = (
    <Empty title="No Images Match" action={clear}>
      No image fits these filters.
    </Empty>
  );
  return (
    <>
      <div className="toolbar">
        <input
          type="search"
          className="search"
          aria-label="Search images"
          placeholder="Search images"
          value={q}
          onChange={(e) => setQ(e.target.value)}
        />
        <select
          aria-label="Source"
          value={source}
          onChange={(e) => setSource(e.target.value)}
        >
          <option value="">All Sources</option>
          {sources.map((s) => (
            <option key={s.id} value={s.id}>
              {s.name}
            </option>
          ))}
        </select>
        <select
          aria-label="State"
          value={state}
          onChange={(e) => setState(e.target.value)}
        >
          <option value="">All States</option>
          {Object.entries(imageLabels).map(([v, l]) => (
            <option key={v} value={v}>
              {l}
            </option>
          ))}
        </select>
      </div>
      <ListState
        read={read}
        loading="Loading images"
        empty={
          source || state ? (
            nothing
          ) : (
            <Empty title="No Images Read Yet" action={add}>
              Images show here after a source's first scan.
            </Empty>
          )
        }
      >
        {list?.length ? (
          <TableWrap>
            <table aria-label="Images">
              <thead>
                <tr>
                  <th>Image</th>
                  <th>Where</th>
                  <th>State</th>
                  <th>Known Vulnerabilities</th>
                </tr>
              </thead>
              <tbody>
                {list.map((i) => {
                  const counts = i.scanned ? i.vulnerabilities : null;
                  return (
                    <tr key={i.sourceId + i.path + i.where + i.reference}>
                      <td>
                        <strong className="mono">
                          {splitRef(i.reference).name}
                        </strong>
                        <small className="mono">{versionOf(i.reference)}</small>
                      </td>
                      <td>
                        {i.source}
                        <small className="mono">
                          {i.path}
                          {i.line > 0 && `:${i.line}`}
                        </small>
                        {i.where !== i.path && <small>{i.where}</small>}
                      </td>
                      <td>
                        <Badge tone={imageTones[i.state]}>
                          {imageLabels[i.state]}
                        </Badge>
                        {i.target && (
                          <small>
                            {i.change && changeLabels[i.change]} to{" "}
                            <span className="mono">{versionOf(i.target)}</span>
                            {i.since && (
                              <>
                                , out <Ago at={i.since} />
                              </>
                            )}
                          </small>
                        )}
                        {i.message && <small>{i.message}</small>}
                      </td>
                      <td className="update-findings">
                        <Badge tone={findingTone(counts)}>
                          {findings(counts)}
                        </Badge>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        ) : (
          nothing
        )}
      </ListState>
    </>
  );
}

const outcomes: Record<string, [string, string]> = {
  opened: ["Proposed", "neutral"],
  updated: ["Updated", "neutral"],
  edited: ["Edited", "warn"],
  changed: ["New Content", "warn"],
  tampered: ["Request Changed", "bad"],
  merged: ["Merged", "good"],
  applying: ["Applying", "neutral"],
  applied: ["Applied", "good"],
  blocked: ["Held Back", "warn"],
  closed: ["Closed", "neutral"],
  superseded: ["Not Needed", "neutral"],
  failed: ["Failed", "bad"],
  "rolled-back": ["Rolled Back", "bad"],
};

function Activity() {
  const read = useList<BotEvent[]>("/update-bot/events");
  return (
    <ListState
      read={read}
      loading="Loading activity"
      empty={
        <Empty title="Nothing Happened Yet">
          <HelpTip as="span" doc="updatebot">
            Proposals, merges, updates and failures are listed here.
          </HelpTip>
        </Empty>
      }
    >
      <TableWrap>
        <table aria-label="Activity">
          <thead>
            <tr>
              <th>When</th>
              <th>Source</th>
              <th>What Happened</th>
            </tr>
          </thead>
          <tbody>
            {read.data?.map((e, i) => {
              const [label, tone] = outcomes[e.outcome] ?? [
                e.outcome,
                "neutral",
              ];
              return (
                <tr key={e.at + i}>
                  <td>{formatDateTime(e.at)}</td>
                  <td>{e.source}</td>
                  <td>
                    <Badge tone={tone}>{label}</Badge>
                    <small>{e.message}</small>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </TableWrap>
    </ListState>
  );
}
