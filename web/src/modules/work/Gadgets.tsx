import { useState, type CSSProperties } from "react";
import { Flag, Trash2 } from "lucide-react";
import { Field, TableWrap } from "../../components/ui";
import { DocsMarkdown } from "../docs/render";
import { issueView } from "./markdownEdit";
import {
  dayLabel,
  gadgetFieldLabels,
  type Gadget,
  type GadgetData,
  type GadgetLink,
  type SprintHealth,
} from "./model";
import { slices } from "./dashboard";
import { RichText } from "./RichText";

/** PieChart is a ring of up to six groups and Other. Every slice is named
 * with its number in the list beside it, so no colour has to be told
 * apart. */
export function PieChart({
  label,
  categories,
  values,
  total,
}: {
  label: string;
  categories: string[];
  values: number[];
  total: number;
}) {
  const [over, setOver] = useState("");
  const parts = slices(categories, values);
  // Labels count an issue under each of its own, so the parts are shares
  // of their sum, not of the issues.
  const sum = parts.reduce((n, s) => n + s.value, 0);
  const round = 2 * Math.PI * 40;
  const gap = parts.length > 1 ? 1.5 : 0;
  let at = 0;
  const hovered = parts.find((s) => s.label === over);
  return (
    <div className="work-pie">
      <svg viewBox="0 0 100 100" role="img" aria-label={label}>
        <g transform="rotate(-90 50 50)">
          {parts.map((s, i) => {
            const size = (s.value / sum) * round;
            const start = at;
            at += size;
            return (
              <circle
                key={s.label}
                cx="50"
                cy="50"
                r="40"
                className="work-pie-slice"
                data-slice={s.label === "Other" && i === 6 ? "other" : i + 1}
                data-dim={(over && over !== s.label) || undefined}
                strokeDasharray={`${Math.max(0.5, size - gap)} ${round}`}
                strokeDashoffset={-start}
                onPointerEnter={() => setOver(s.label)}
                onPointerLeave={() => setOver("")}
              />
            );
          })}
        </g>
        <text x="50" y="49" className="work-pie-total">
          {(hovered?.value ?? total).toLocaleString()}
        </text>
        <text x="50" y="60" className="work-pie-unit">
          {hovered
            ? `${Math.round((hovered.value / sum) * 100)}%`
            : total === 1
              ? "issue"
              : "issues"}
        </text>
      </svg>
      <ul>
        {parts.map((s, i) => (
          <li
            key={s.label}
            onPointerEnter={() => setOver(s.label)}
            onPointerLeave={() => setOver("")}
          >
            <span
              className="work-pie-key"
              data-slice={s.label === "Other" && i === 6 ? "other" : i + 1}
              aria-hidden="true"
            />
            <span>{s.label}</span>
            <span className="work-pie-count">
              {s.value.toLocaleString()} ({Math.round((s.value / sum) * 100)}%)
            </span>
          </li>
        ))}
      </ul>
    </div>
  );
}

/** CountTable is a table of numbers by two fields. As a heat map a cell is
 * the stronger the more it counts; the number stays in it. */
export function CountTable({
  title,
  corner,
  data,
  heat,
  each,
}: {
  title: string;
  corner: string;
  data: Pick<GadgetData, "categories" | "rows" | "cells">;
  heat?: boolean;
  /** Each column counts something else, so each has its own strongest. */
  each?: boolean;
}) {
  const most = data.categories.map((_, j) =>
    Math.max(1, ...(each ? data.cells.map((r) => r[j]) : data.cells.flat())),
  );
  return (
    <TableWrap label={title}>
      <table className={"work-table" + (heat ? " work-heat" : "")}>
        <thead>
          <tr>
            <th scope="col">{corner}</th>
            {data.categories.map((c) => (
              <th key={c} scope="col">
                {c}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {data.rows.map((r, i) => (
            <tr key={r}>
              <th scope="row">{r}</th>
              {data.cells[i]?.map((n, j) => (
                <td
                  key={j}
                  style={
                    heat && n
                      ? ({
                          "--heat": `${Math.round(8 + (n / most[j]) * 42)}%`,
                        } as CSSProperties)
                      : undefined
                  }
                >
                  {n.toLocaleString()}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}

const unitLabels: Record<string, string> = {
  points: "points",
  hours: "hours",
  tshirt: "size points",
  count: "issues",
};

const days = (n: number) => `${n} ${n === 1 ? "Day" : "Days"}`;

/** daysLeft says how long a sprint still runs. */
export function daysLeft(s: SprintHealth) {
  if (!s.endsOn) return "No End Date";
  if (s.daysLeft < 0) return `${days(-s.daysLeft)} Over`;
  return s.daysLeft === 1 ? "Last Day" : `${days(s.daysLeft)} Left`;
}

/** SprintCards show how a board's active sprints stand. */
export function SprintCards({
  sprints,
  only,
}: {
  sprints: SprintHealth[];
  only: "health" | "days";
}) {
  return (
    <>
      {sprints.map((s) => {
        const time = s.daysTotal
          ? Math.min(
              100,
              Math.max(
                0,
                Math.round(((s.daysTotal - s.daysLeft) / s.daysTotal) * 100),
              ),
            )
          : null;
        const done = s.total ? Math.round((s.completed / s.total) * 100) : 0;
        const unit = unitLabels[s.unit] ?? s.unit;
        const change = s.committed
          ? Math.round(((s.added + s.removed) / s.committed) * 100)
          : 0;
        return (
          <div key={s.id} className="work-sprint-health">
            <p className="work-hero">
              <strong data-late={s.daysLeft < 0 || undefined}>
                {daysLeft(s)}
              </strong>
              <span>
                {s.name}
                {s.endsOn &&
                  `, ends ${dayLabel(s.endsOn, { month: "short", day: "numeric" })}`}
              </span>
            </p>
            {only === "health" && (
              <>
                {s.goal && <p className="work-note">{s.goal}</p>}
                {time !== null && <Meter label="Time Used" value={time} />}
                <Meter
                  label="Work Done"
                  value={done}
                  detail={`${s.completed} of ${s.total} ${unit}`}
                />
                <dl className="work-health-facts">
                  <div>
                    <dt>Scope Change</dt>
                    <dd>
                      {change}% (+{s.added}, -{s.removed})
                    </dd>
                  </div>
                  <div>
                    <dt>Flagged</dt>
                    <dd>
                      {s.flagged > 0 && <Flag size={14} aria-hidden="true" />}{" "}
                      {s.flagged}
                    </dd>
                  </div>
                </dl>
              </>
            )}
          </div>
        );
      })}
    </>
  );
}

function Meter({
  label,
  value,
  detail,
}: {
  label: string;
  value: number;
  detail?: string;
}) {
  return (
    <div className="work-meter">
      <span>{label}</span>
      <span>
        {value}%{detail && ` (${detail})`}
      </span>
      <span className="work-share-track" aria-hidden="true">
        <span className="work-share-fill" style={{ width: `${value}%` }} />
      </span>
    </div>
  );
}

/** Words are what the owner of a Text or Quick Links gadget wrote. */
export function Words({ gadget }: { gadget: Gadget }) {
  if (gadget.kind === "text")
    return gadget.text ? (
      <DocsMarkdown source={gadget.text} view={issueView} />
    ) : (
      <p className="work-note">Nothing written yet.</p>
    );
  return gadget.links?.length ? (
    <ul className="work-links">
      {gadget.links.map((l, i) => (
        <li key={i}>
          <a
            href={l.url}
            {...(l.url.startsWith("#")
              ? {}
              : { target: "_blank", rel: "noreferrer" })}
          >
            {l.label}
          </a>
        </li>
      ))}
    </ul>
  ) : (
    <p className="work-note">No links yet.</p>
  );
}

/** WordsFields edit a Text or Quick Links gadget. */
export function WordsFields({
  gadget,
  onChange,
}: {
  gadget: Gadget;
  onChange: (p: Partial<Gadget>) => void;
}) {
  if (gadget.kind === "text")
    return (
      <RichText
        label="Text"
        value={gadget.text ?? ""}
        maxLength={5000}
        onChange={(text) => onChange({ text })}
      />
    );
  const links = gadget.links ?? [];
  const set = (i: number, p: Partial<GadgetLink>) =>
    onChange({ links: links.map((l, j) => (j === i ? { ...l, ...p } : l)) });
  return (
    <>
      {links.map((l, i) => (
        <div key={i} className="work-link-edit">
          <Field label={`Label of Link ${i + 1}`}>
            <input
              value={l.label}
              maxLength={100}
              onChange={(e) => set(i, { label: e.target.value })}
            />
          </Field>
          <Field label={`Address of Link ${i + 1}`}>
            <input
              value={l.url}
              maxLength={1000}
              placeholder="https://"
              spellCheck={false}
              onChange={(e) => set(i, { url: e.target.value })}
            />
          </Field>
          <button
            type="button"
            className="icon-button"
            aria-label={`Remove Link ${i + 1}`}
            title="Remove Link"
            onClick={() => onChange({ links: links.filter((_, j) => j !== i) })}
          >
            <Trash2 size={16} aria-hidden="true" />
          </button>
        </div>
      ))}
      {links.length < 20 && (
        <div>
          <button
            type="button"
            onClick={() =>
              onChange({ links: [...links, { label: "", url: "" }] })
            }
          >
            Add Link
          </button>
        </div>
      )}
    </>
  );
}

export const cornerOf = (g: Gadget) =>
  g.kind === "workload"
    ? "Assignee"
    : `${gadgetFieldLabels[g.field] ?? ""} by ${gadgetFieldLabels[g.yField] ?? ""}`;
