// Recovery objectives (docs/RECOVERY.md#objectives-and-coverage): every
// service you can see with its RTO and RPO, what backs it up, how old its
// newest copy is, its restore evidence, copies and sites, and the points
// it lost. Objectives are edited one service at a time or for several.
import { useCallback, useEffect, useMemo, useState } from "react";
import { Pencil } from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useLive } from "../../lib/live";
import { ReviewStep, useReview } from "../../components/ReviewStep";
import type { Review } from "../../lib/review";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import {
  filters,
  joinMinutes,
  kindLabel,
  kindLabels,
  matches,
  minutesText,
  protectionLabel,
  protectionTone,
  protectorText,
  rpoStatusText,
  rpoText,
  rpoTone,
  scoreTone,
  siteText,
  splitMinutes,
  testText,
  type Filter,
  type Service,
  type ServiceList,
  type Unit,
} from "./model";
import "./recovery.css";

function fromHash() {
  const q = new URLSearchParams(location.hash.split("?")[1] ?? "");
  const f = q.get("filter") as Filter | null;
  return {
    filter: f && filters.some(([id]) => id === f) ? f : ("all" as Filter),
    service: q.get("service") ?? "",
  };
}

export default function RecoveryObjectivesPage() {
  const [list, setList] = useState<ServiceList | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [filter, setFilter] = useState<Filter>(() => fromHash().filter),
    [kind, setKind] = useState(""),
    [query, setQuery] = useState(""),
    [selected, setSelected] = useState<Set<string>>(new Set()),
    [editing, setEditing] = useState<Service[] | null>(null),
    [detail, setDetail] = useState(() => fromHash().service);
  const load = useCallback(async () => {
    try {
      setList(await api<ServiceList>("/recovery/services"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/recovery*"], load, { dirty: () => editing !== null });
  const shown = useMemo(
    () => (list?.services ?? []).filter((s) => matches(s, filter, kind, query)),
    [list, filter, kind, query],
  );
  const kinds = useMemo(
    () => [...new Set((list?.services ?? []).map((s) => s.kind))].sort(),
    [list],
  );
  const canManage = !!list?.canManage;
  const chosen = shown.filter((s) => selected.has(s.key));
  const allChosen = shown.length > 0 && chosen.length === shown.length;
  const toggle = (key: string, on: boolean) => {
    const next = new Set(selected);
    if (on) next.add(key);
    else next.delete(key);
    setSelected(next);
  };
  const open = list?.services.find((s) => s.key === detail);
  return (
    <>
      <SectionTitle
        helpDoc="recovery"
        eyebrow="BACKUP & RECOVERY"
        title="Recovery Objectives"
        description="Each service's RTO and RPO against what backs it up, its restore evidence, copies and sites. Restore-tested means a passed restore test, verification or drill, not a repository check."
      />
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      {list?.stale && (
        <p className="notice warning" role="status">
          These facts are too old to rely on, so every service reads as unknown
          until coverage is evaluated again.
        </p>
      )}
      <div className="toolbar" role="group" aria-label="Filter services">
        <Field label="Show">
          <select
            value={filter}
            onChange={(e) => setFilter(e.target.value as Filter)}
          >
            {filters.map(([id, label]) => (
              <option key={id} value={id}>
                {label}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Kind">
          <select value={kind} onChange={(e) => setKind(e.target.value)}>
            <option value="">All Kinds</option>
            {kinds.map((k) => (
              <option key={k} value={k}>
                {kindLabels[k] ?? k}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Search">
          <input
            type="search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
        </Field>
        {canManage && (
          <button
            type="button"
            disabled={chosen.length === 0}
            onClick={() => setEditing(chosen)}
          >
            <Pencil size={16} aria-hidden="true" /> Set Objectives
            {chosen.length > 0 ? ` (${chosen.length})` : ""}
          </button>
        )}
      </div>
      {list?.collectedAt && (
        <p className="muted">
          Evaluated <Ago at={list.collectedAt} />
        </p>
      )}
      {!list ? (
        !error && <LoadingPlaceholder label="Loading…" kind="table" />
      ) : list.services.length === 0 ? (
        <Empty title="No Services">
          {list.collectedAt
            ? "There are no services you can see in scope."
            : "Coverage has not been evaluated yet."}
        </Empty>
      ) : shown.length === 0 ? (
        <Empty title="Nothing Matches">No service matches these filters.</Empty>
      ) : (
        <Panel title="Services" meta={`${shown.length} shown`} flush>
          <div className="table-scroll">
            <table aria-label="Services and their recovery coverage">
              <thead>
                <tr>
                  {canManage && (
                    <th>
                      <input
                        type="checkbox"
                        aria-label="Select all shown services"
                        checked={allChosen}
                        onChange={(e) =>
                          setSelected(
                            e.target.checked
                              ? new Set(shown.map((s) => s.key))
                              : new Set(),
                          )
                        }
                      />
                    </th>
                  )}
                  <th>Service</th>
                  <th>Backup</th>
                  <th>RPO</th>
                  <th>Newest Copy</th>
                  <th>RTO</th>
                  <th>Restore Test</th>
                  <th>Copies</th>
                  <th className="numeric">Score</th>
                </tr>
              </thead>
              <tbody>
                {shown.map((s) => {
                  const [test, testTone] = testText(s);
                  const [site, siteTone] = siteText(s);
                  return (
                    <tr key={s.key}>
                      {canManage && (
                        <td>
                          <input
                            type="checkbox"
                            aria-label={`Select ${s.name}`}
                            checked={selected.has(s.key)}
                            onChange={(e) => toggle(s.key, e.target.checked)}
                          />
                        </td>
                      )}
                      <td>
                        <button
                          type="button"
                          className="text-button"
                          onClick={() => setDetail(s.key)}
                        >
                          {s.name}
                        </button>
                        <div className="muted">{kindLabel(s.kind)}</div>
                      </td>
                      <td>
                        <Status tone={protectionTone(s.protection)}>
                          {protectionLabel(s.protection)}
                        </Status>
                      </td>
                      <td>
                        <div>{rpoText(s)}</div>
                        <Status tone={rpoTone(s)}>{rpoStatusText(s)}</Status>
                      </td>
                      <td>
                        {s.dataAgeMinutes !== null ? (
                          `${minutesText(s.dataAgeMinutes)} old`
                        ) : (
                          <span className="muted">None</span>
                        )}
                      </td>
                      <td>
                        {s.objective?.rtoMinutes ? (
                          <>
                            <div>{minutesText(s.objective.rtoMinutes)}</div>
                            <span className="muted">Not measured</span>
                          </>
                        ) : (
                          <span className="muted">Not set</span>
                        )}
                      </td>
                      <td>
                        <Status tone={testTone}>{test}</Status>
                      </td>
                      <td>
                        <div>{s.copies}</div>
                        <Status tone={siteTone}>{site}</Status>
                      </td>
                      <td className="numeric">
                        <Status tone={scoreTone(s.score)}>{s.score}</Status>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      {open && (
        <ServiceDetail
          s={open}
          canManage={canManage}
          onClose={() => setDetail("")}
          onEdit={() => {
            setDetail("");
            setEditing([open]);
          }}
        />
      )}
      {editing && (
        <ObjectiveEditor
          services={editing}
          onClose={() => setEditing(null)}
          onSaved={(n) => {
            setEditing(null);
            setSelected(new Set());
            setNotice(
              n === 1
                ? "Objectives saved."
                : `Objectives saved for ${n} services.`,
            );
            void load();
          }}
        />
      )}
    </>
  );
}

function ServiceDetail({
  s,
  canManage,
  onClose,
  onEdit,
}: {
  s: Service;
  canManage: boolean;
  onClose: () => void;
  onEdit: () => void;
}) {
  return (
    <Modal title={s.name} onClose={onClose} medium closeOnBackdrop>
      <dl className="recovery-facts">
        <dt>Kind</dt>
        <dd>{kindLabel(s.kind)}</dd>
        <dt>Backup</dt>
        <dd>
          <Status tone={protectionTone(s.protection)}>
            {protectionLabel(s.protection)}
          </Status>
          {s.why && <div className="muted">{s.why}</div>}
        </dd>
        <dt>Backed Up By</dt>
        <dd>{protectorText(s.protectors)}</dd>
        <dt>Newest Copy</dt>
        <dd>{s.lastCopy ? formatDateTime(s.lastCopy) : "None"}</dd>
        <dt>Restore Evidence</dt>
        <dd>{s.lastTested ? formatDateTime(s.lastTested) : "None"}</dd>
        <dt>Site</dt>
        <dd>{s.site || "Not set"}</dd>
        <dt>Copy Sites</dt>
        <dd>{s.sites.length ? s.sites.join(", ") : "Unknown"}</dd>
        {s.objective?.notes && (
          <>
            <dt>Notes</dt>
            <dd className="recovery-wrap">{s.objective.notes}</dd>
          </>
        )}
      </dl>
      <h3 className="recovery-subtitle">Score {s.score} of 100</h3>
      {s.findings.length === 0 ? (
        <p className="muted">No points lost.</p>
      ) : (
        <ul className="recovery-findings">
          {s.findings.map((f) => (
            <li key={f.code}>
              <Status
                tone={
                  f.severity === "critical"
                    ? "bad"
                    : f.severity === "warning"
                      ? "warn"
                      : "neutral"
                }
              >
                −{f.points}
              </Status>{" "}
              <span>{f.message}</span>
            </li>
          ))}
        </ul>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
        {canManage && (
          <button type="button" className="primary" onClick={onEdit}>
            Edit Objectives
          </button>
        )}
      </div>
    </Modal>
  );
}

function DurationField({
  label,
  value,
  unit,
  onValue,
  onUnit,
  hint,
}: {
  label: string;
  value: string;
  unit: Unit;
  onValue: (v: string) => void;
  onUnit: (u: Unit) => void;
  hint?: string;
}) {
  return (
    <Field label={label} hint={hint}>
      <span className="recovery-duration">
        <input
          inputMode="decimal"
          aria-label={label}
          value={value}
          onChange={(e) => onValue(e.target.value)}
        />
        <select
          aria-label={label + " unit"}
          value={unit}
          onChange={(e) => onUnit(e.target.value as Unit)}
        >
          <option value="minutes">Minutes</option>
          <option value="hours">Hours</option>
          <option value="days">Days</option>
        </select>
      </span>
    </Field>
  );
}

function ObjectiveEditor({
  services,
  onClose,
  onSaved,
}: {
  services: Service[];
  onClose: () => void;
  onSaved: (n: number) => void;
}) {
  const one = services.length === 1 ? services[0] : null;
  const first = one?.objective;
  const rpo0 = splitMinutes(first?.rpoMinutes ?? 0),
    rto0 = splitMinutes(first?.rtoMinutes ?? 0);
  const [rpo, setRpo] = useState(rpo0.value),
    [rpoUnit, setRpoUnit] = useState<Unit>(rpo0.unit),
    [rto, setRto] = useState(rto0.value),
    [rtoUnit, setRtoUnit] = useState<Unit>(rto0.unit),
    [site, setSite] = useState(first?.site ?? ""),
    [notes, setNotes] = useState(first?.notes ?? ""),
    [excluded, setExcluded] = useState(first?.excluded ?? false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const review = useReview<{ items: unknown[] }>();
  const rpoMinutes = joinMinutes(rpo, rpoUnit),
    rtoMinutes = joinMinutes(rto, rtoUnit);
  const problems = [
    ...(rpoMinutes === null
      ? ["The RPO is a positive duration up to a year."]
      : []),
    ...(rtoMinutes === null
      ? ["The RTO is a positive duration up to a year."]
      : []),
  ];
  async function save() {
    if (rpoMinutes === null || rtoMinutes === null) return;
    setBusy(true);
    setError("");
    try {
      await review.open(
        {
          items: services.map((s) => ({
            serviceKey: s.key,
            rpoMinutes,
            rtoMinutes,
            site: one ? site : (s.objective?.site ?? site),
            notes: one ? notes : (s.objective?.notes ?? ""),
            excluded,
            version: s.objective?.version ?? 0,
          })),
        },
        (body) => api<Review>("/recovery/objectives/review", "POST", body),
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function apply() {
    if (!review.step) return;
    setBusy(true);
    setError("");
    try {
      await api("/recovery/objectives", "PUT", review.step.body);
      onSaved(services.length);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={
        one
          ? `Objectives for ${one.name}`
          : `Objectives for ${services.length} Services`
      }
      onClose={onClose}
      medium
    >
      <form
        hidden={!!review.step}
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={review.step ? "" : error} />
        {!one && (
          <p className="help-text">
            The RPO, RTO and scope below replace those of every selected
            service. Sites and notes stay as they are.
          </p>
        )}
        <DurationField
          label="RPO"
          hint="The most data you can lose: how old the newest copy may be. Empty is not set."
          value={rpo}
          unit={rpoUnit}
          onValue={setRpo}
          onUnit={setRpoUnit}
        />
        <DurationField
          label="RTO"
          hint="How long the service may be down. Drills measure it in a later release."
          value={rto}
          unit={rtoUnit}
          onValue={setRto}
          onUnit={setRtoUnit}
        />
        {one && (
          <>
            <Field
              label="Site"
              hint="Where the service runs, to find copies kept at the same site. Empty uses the inventory's site."
            >
              <input
                maxLength={100}
                value={site}
                onChange={(e) => setSite(e.target.value)}
              />
            </Field>
            <Field label="Notes">
              <textarea
                maxLength={2000}
                rows={3}
                value={notes}
                onChange={(e) => setNotes(e.target.value)}
              />
            </Field>
          </>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={excluded}
            onChange={(e) => setExcluded(e.target.checked)}
          />{" "}
          Out of Scope
          <small className="help-text">
            Listed but not judged, scored or alerted on.
          </small>
        </label>
        {problems.length > 0 && (
          <ul className="notice warning plain-list" role="status">
            {problems.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || problems.length > 0}
          >
            {busy ? "Checking…" : "Review Objectives"}
          </button>
        </div>
      </form>
      {review.step && (
        <ReviewStep
          review={review.step.review}
          confirmLabel="Save Objectives"
          busyLabel="Saving…"
          busy={busy}
          error={error}
          onBack={() => {
            setError("");
            review.close();
          }}
          onConfirm={() => void apply()}
        />
      )}
    </Modal>
  );
}
