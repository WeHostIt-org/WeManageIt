// ScoreBasis stands beside a score and says what it rests on: where its
// data comes from, what it counted, what it left out, its period, and links
// to the findings behind it. A score without results still shows it, so
// "no score" is explained too.
import type { ReactNode } from "react";
import { Panel } from "./workspace";

export type Basis = {
  // source names where the data comes from.
  source: ReactNode;
  // counted is what the score was worked out from.
  counted: ReactNode;
  // leftOut is what does not count, such as waived findings.
  leftOut?: ReactNode;
  // period is the time the score covers, or when it was read.
  period: ReactNode;
  // how is how the number is worked out, in one sentence.
  how?: ReactNode;
};

export default function ScoreBasis({
  basis,
  links = [],
  title = "What This Score Counts",
}: {
  basis: Basis;
  links?: { label: string; href: string }[];
  title?: string;
}) {
  const facts: [string, ReactNode][] = [
    ["Source", basis.source],
    ["Counted", basis.counted],
    ["Not Counted", basis.leftOut],
    ["Period", basis.period],
  ];
  return (
    <Panel title={title}>
      <dl className="facts">
        {facts
          .filter(([, v]) => v !== undefined && v !== null && v !== "")
          .map(([name, v]) => (
            <div key={name}>
              <dt>{name}</dt>
              <dd>{v}</dd>
            </div>
          ))}
      </dl>
      {basis.how && <p className="help-text">{basis.how}</p>}
      {links.length > 0 && (
        <div className="button-row">
          {links.map((l) => (
            <a key={l.href} className="button" href={l.href}>
              {l.label}
            </a>
          ))}
        </div>
      )}
    </Panel>
  );
}

/** plural writes a count with its noun: "1 check", "3 checks". */
export const plural = (n: number, one: string, many = one + "s") =>
  `${n.toLocaleString()} ${n === 1 ? one : many}`;

/** oldestRead is the oldest of several read times, for a chart that adds up
 * what several Servers reported; undefined when none was read. */
export function oldestRead(
  times: (string | null | undefined)[],
): string | undefined {
  return times
    .filter((t): t is string => !!t)
    .sort((a, b) => Date.parse(a) - Date.parse(b))[0];
}
