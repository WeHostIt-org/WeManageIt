// SLOs (#observe/slos): objectives with what was achieved, the error budget left and
// how fast it burns, those in trouble first. #observe/slos?slo=<id> opens one
// (SLODetail.tsx); SLOWizard.tsx creates and edits.
import { useEffect, useState } from "react";
import { FileText, Pencil, Plus, Trash2 } from "lucide-react";
import { allows, api, message, type User } from "../../../lib/api";
import { useList } from "../../../lib/liststate";
import { Empty, ErrorBox, Field, Modal } from "../../../components/ui";
import { HelpTip } from "../../../components/HelpTip";
import { ListState, ReadStatus } from "../../../components/ListState";
import { confirmAction } from "../../../components/ConfirmDialog";
import RowMenu, { type RowAction } from "../../../components/RowMenu";
import { Panel, ResourceHeader, Status } from "../../../components/workspace";
import { Sparkline } from "../panels/Stat";
import { toneVar } from "../lib/palette";
import { Breaches, SLODetail } from "./SLODetail";
import { SLOWizard } from "./SLOWizard";
import {
  leftWords,
  matching,
  noFilters,
  reportPath,
  services,
  share,
  sloFrom,
  sloHref,
  sourceWords,
  stateOf,
  states,
  windowWords,
  type Filters,
  type SLO,
} from "./slo";
import "./slo.css";

export default function SLOs({ user }: { user: User }) {
  const canWrite = allows(user.role, "operator");
  const read = useList<SLO[]>("/observe/slos", { maxAge: 60_000 });
  const [open, setOpen] = useState(() => sloFrom(location.hash));
  const [filters, setFilters] = useState<Filters>(noFilters);
  const [grouped, setGrouped] = useState(false);
  const [editing, setEditing] = useState<SLO | "new" | null>(null);
  const [reporting, setReporting] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    const follow = () => {
      if (location.hash.startsWith(sloHref())) setOpen(sloFrom(location.hash));
    };
    addEventListener("hashchange", follow);
    return () => removeEventListener("hashchange", follow);
  }, []);
  const all = read.data ?? [];
  const shown = matching(all, filters);
  const one = open ? all.find((s) => s.id === open) : undefined;
  async function remove(s: SLO) {
    if (
      !(await confirmAction({
        title: `Delete SLO “${s.name}”?`,
        body: "Its alert rules, counts, exclusions and breaches are deleted too. This cannot be undone.",
        confirmLabel: "Delete SLO",
        danger: true,
      }))
    )
      return;
    try {
      await api(`/observe/slos/${s.id}`, "DELETE");
      if (open === s.id) location.hash = sloHref();
      void read.retry();
    } catch (e) {
      setError(message(e));
    }
  }
  const actionsFor = (s: SLO): RowAction[] => [
    { label: "Edit", icon: Pencil, onSelect: () => setEditing(s) },
    {
      label: "Delete",
      icon: Trash2,
      danger: true,
      onSelect: () => void remove(s),
    },
  ];
  const wizard = editing && (
    <SLOWizard
      slo={editing === "new" ? null : editing}
      latest={editing === "new" ? null : all.find((x) => x.id === editing.id)}
      onClose={() => setEditing(null)}
      onSaved={() => {
        setEditing(null);
        void read.retry();
      }}
    />
  );
  if (open)
    return (
      <div className="workspace-page ox-page">
        <ErrorBox error={error} />
        {one ? (
          <SLODetail
            slo={one}
            actions={canWrite ? actionsFor(one) : []}
            onChanged={() => void read.retry()}
          />
        ) : (
          <>
            <ResourceHeader
              crumbs={[
                { label: "Observe" },
                { label: "SLOs", onClick: () => (location.hash = sloHref()) },
              ]}
              title="Service Level Objective"
            />
            <ReadStatus read={read} />
            <ListState
              read={read}
              status={false}
              loading="Loading the SLO…"
              empty={<Missing />}
            >
              <Missing />
            </ListState>
          </>
        )}
        {wizard}
      </div>
    );
  return (
    <div className="workspace-page ox-page">
      <ResourceHeader
        crumbs={[{ label: "Observe" }, { label: "SLOs" }]}
        title="Service Level Objectives"
        actions={
          <>
            {all.length > 0 && (
              <button type="button" onClick={() => setReporting(true)}>
                <FileText size={16} aria-hidden="true" /> Report
              </button>
            )}
            {canWrite && (
              <button
                type="button"
                className="primary"
                onClick={() => setEditing("new")}
              >
                <Plus size={16} aria-hidden="true" /> New SLO
              </button>
            )}
          </>
        }
      />
      <ErrorBox error={error} />
      <ReadStatus read={read} />
      {all.length > 0 && (
        <SLOFilters
          list={all}
          filters={filters}
          grouped={grouped}
          onChange={setFilters}
          onGrouped={setGrouped}
        />
      )}
      <ListState
        read={read}
        status={false}
        loading="Loading SLOs…"
        empty={
          <Empty
            title="No SLOs Yet"
            action={
              canWrite ? (
                <button type="button" onClick={() => setEditing("new")}>
                  New SLO
                </button>
              ) : undefined
            }
          >
            An SLO sets how good a service must be, and shows how much failure
            is still allowed.
          </Empty>
        }
      >
        <Panel
          title="Objectives"
          meta={
            shown.length === all.length
              ? String(all.length)
              : `${shown.length} of ${all.length}`
          }
          flush
        >
          {shown.length ? (
            <SLOTable
              slos={shown}
              grouped={grouped}
              actions={canWrite ? actionsFor : undefined}
            />
          ) : (
            <Empty
              title="No SLOs Match"
              action={
                <button type="button" onClick={() => setFilters(noFilters)}>
                  Clear Filters
                </button>
              }
            >
              No SLO matches these filters.
            </Empty>
          )}
        </Panel>
        <Breaches />
      </ListState>
      {wizard}
      {reporting && (
        <ReportDialog list={all} onClose={() => setReporting(false)} />
      )}
    </div>
  );
}

const Missing = () => (
  <Empty title="SLO Not Found" action={<a href={sloHref()}>All SLOs</a>}>
    It was deleted, or you may not see it.
  </Empty>
);

const servicesOf = (list: SLO[]) =>
  services(list)
    .filter((g) => g.id)
    .sort((a, b) => a.name.localeCompare(b.name));

export function SLOFilters({
  list,
  filters: f,
  grouped,
  onChange,
  onGrouped,
}: {
  list: SLO[];
  filters: Filters;
  grouped: boolean;
  onChange: (f: Filters) => void;
  onGrouped: (v: boolean) => void;
}) {
  const named = servicesOf(list);
  return (
    <div className="slo-filters" role="search" aria-label="Filter SLOs">
      <Field label="Search">
        <input
          type="search"
          value={f.q}
          onChange={(e) => onChange({ ...f, q: e.target.value })}
        />
      </Field>
      <Field label="Error Budget">
        <select
          value={f.state}
          onChange={(e) => onChange({ ...f, state: e.target.value })}
        >
          <option value="">Any</option>
          {Object.entries(states).map(([id, [, label]]) => (
            <option key={id} value={id}>
              {label}
            </option>
          ))}
        </select>
      </Field>
      {named.length > 0 && (
        <>
          <Field label="Service">
            <select
              value={f.service}
              onChange={(e) => onChange({ ...f, service: e.target.value })}
            >
              <option value="">All Services</option>
              {named.map((g) => (
                <option key={g.id} value={g.id}>
                  {g.name}
                </option>
              ))}
            </select>
          </Field>
          <label className="check">
            <input
              type="checkbox"
              checked={grouped}
              onChange={(e) => onGrouped(e.target.checked)}
            />
            Group by Service
          </label>
        </>
      )}
    </div>
  );
}

export function SLOTable({
  slos,
  grouped = false,
  actions,
}: {
  slos: SLO[];
  grouped?: boolean;
  actions?: (s: SLO) => RowAction[];
}) {
  const groups = grouped ? services(slos) : [{ id: "", name: "", slos }];
  return (
    <div
      className="table-scroll"
      tabIndex={0}
      role="region"
      aria-label="Service level objectives"
    >
      <table className="ox-table">
        <thead>
          <tr>
            <th scope="col">SLO</th>
            <th scope="col" className="num">
              Target
            </th>
            <th scope="col" className="num">
              Achieved
            </th>
            <th scope="col">Error Budget</th>
            <th scope="col" className="num">
              Burn Rate, 1 h
            </th>
            <th scope="col">Budget Over the Window</th>
            {actions && (
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            )}
          </tr>
        </thead>
        {groups.map((g) => (
          <tbody key={g.id || "none"}>
            {grouped && (
              <tr className="slo-group">
                <th scope="rowgroup" colSpan={actions ? 7 : 6}>
                  {g.name}
                </th>
              </tr>
            )}
            {g.slos.map((s) => (
              <SLORow key={s.id} slo={s} actions={actions?.(s)} />
            ))}
          </tbody>
        ))}
      </table>
    </div>
  );
}

function SLORow({ slo, actions }: { slo: SLO; actions?: RowAction[] }) {
  const st = slo.standing;
  const [tone, word] = states[stateOf(slo)];
  const burn = st?.burnRates["1h"];
  return (
    <tr>
      <th scope="row">
        <a href={sloHref(slo.id)}>{slo.name}</a>
        <span className="ox-detail">
          {[slo.serviceName, sourceWords(slo), windowWords(slo)]
            .filter(Boolean)
            .join(" · ")}
        </span>
      </th>
      <td className="num">{share(slo.target)}</td>
      <td className="num">{share(st?.achieved)}</td>
      <td>
        {slo.hidden ? (
          <Status tone="unknown">Not Visible to You</Status>
        ) : (
          <>
            <Status tone={tone}>
              {st && st.budgetRemaining !== null
                ? `${share(st.budgetRemaining, 1)} · ${word}`
                : word}
            </Status>
            <span className="ox-detail">
              {st ? leftWords(st) : "Not counted yet"}
            </span>
          </>
        )}
        {slo.collectError && (
          <span className="ox-detail">
            <Status tone="warn">{slo.collectError}</Status>
          </span>
        )}
      </td>
      <td className="num">
        {burn === null || burn === undefined
          ? "Unknown"
          : `${burn.toFixed(1)}×`}
      </td>
      <td>
        {st && st.history.length > 1 ? (
          <Sparkline
            x={st.history.map((p) => Date.parse(p.at))}
            y={st.history.map((p) => p.remaining)}
            color={toneVar(tone)}
            width={120}
            height={28}
          />
        ) : (
          <span className="muted">—</span>
        )}
      </td>
      {actions && (
        <td>
          <RowMenu label={slo.name} actions={actions} />
        </td>
      )}
    </tr>
  );
}

export function ReportDialog({
  list,
  onClose,
}: {
  list: SLO[];
  onClose: () => void;
}) {
  const [month, setMonth] = useState("");
  const [service, setService] = useState("");
  const link = (format: string) => reportPath({ month, service, format });
  return (
    <Modal title="Service Level Report" onClose={onClose}>
      <HelpTip as="p" doc="observe.slos">
        What each SLO achieved over a month, whether it met its target, and what
        was left out and why. SLOs you may not read are not in it.
      </HelpTip>
      <Field
        label="Month"
        hint="Empty is this month so far. Results are kept for 400 days."
      >
        <input
          type="month"
          value={month}
          onChange={(e) => setMonth(e.target.value)}
        />
      </Field>
      <Field label="Service">
        <select value={service} onChange={(e) => setService(e.target.value)}>
          <option value="">All Services</option>
          {servicesOf(list).map((g) => (
            <option key={g.id} value={g.id}>
              {g.name}
            </option>
          ))}
        </select>
      </Field>
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
        <a className="button" href={link("csv")} download>
          Download CSV
        </a>
        <a className="button primary" href={link("pdf")} download>
          Download PDF
        </a>
      </div>
    </Modal>
  );
}
