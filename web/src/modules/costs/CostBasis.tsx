// CostBasis says what the Cost page's figures stand on: which sources they
// come from, the currency, how much is tied to a Server, and what is reported,
// added by hand or estimated, each with where to change it.
import { useEffect, useState, type ReactNode } from "react";
import { api } from "../../lib/api";
import { Ago, Facts, Panel } from "../../components/workspace";
import {
  amount,
  formatMoney,
  monthName,
  ratesNote,
  type Breakdown,
  type CostSource,
  type CostSummary,
} from "./model";
import "./cost-basis.css";

/** sourceCounts counts the provider plugins that report costs, those that
 * fail and those never read, and finds the newest good read. */
export function sourceCounts(sources: CostSource[]) {
  const plugins = sources.filter(
    (s) => s.kind === "plugin" && s.state !== "removed",
  );
  return {
    plugins: plugins.length,
    failing: plugins.filter((s) => s.error).length,
    unread: plugins.filter((s) => !s.error && !s.lastOk).length,
    newest:
      plugins
        .map((s) => s.lastOk)
        .filter((at): at is string => !!at)
        .sort((a, b) => Date.parse(a) - Date.parse(b))
        .at(-1) ?? null,
  };
}

/** coverage is how much of the spend is tied to a Server, in whole percent,
 * or null when nothing was spent. */
export function coverage(s: Pick<CostSummary, "spend" | "unattached">) {
  const spend = amount(s.spend);
  if (spend <= 0) return null;
  const tied = 1 - amount(s.unattached) / spend;
  return Math.round(Math.min(1, Math.max(0, tied)) * 100);
}

export default function CostBasis({
  summary: s,
  onTab,
}: {
  summary: CostSummary;
  onTab: (tab: string) => void;
}) {
  const [split, setSplit] = useState<Breakdown | null>(null);
  useEffect(() => {
    if (s.restricted) return;
    let live = true;
    api<Breakdown>(`/costs/breakdown?by=source&month=${s.month}`)
      .then((b) => live && setSplit(b))
      .catch(() => live && setSplit(null));
    return () => {
      live = false;
    };
  }, [s]);
  const counts = sourceCounts(s.sources),
    tied = coverage(s);
  const change = (label: string, tab: string) =>
    s.canManage && (
      <button type="button" className="link-button" onClick={() => onTab(tab)}>
        {label}
      </button>
    );
  const row = (text: ReactNode, action: ReactNode) => (
    <span className="cost-basis-row">
      <span>{text}</span>
      {action}
    </span>
  );
  const byHand = split?.rows.find((r) => r.key === "manual"),
    reported = split?.rows.filter((r) => r.key !== "manual") ?? [];
  return (
    <Panel title="What These Figures Stand On" meta={monthName(s.month)}>
      <Facts
        items={[
          [
            "Data Source",
            s.restricted
              ? undefined
              : row(
                  counts.plugins === 0 ? (
                    "No provider plugin reports costs."
                  ) : (
                    <>
                      {counts.plugins} provider plugin
                      {counts.plugins === 1 ? "" : "s"}
                      {counts.failing > 0 && `, ${counts.failing} failing`}
                      {counts.unread > 0 && `, ${counts.unread} not read yet`}
                      {counts.newest && (
                        <>
                          {", last read "}
                          <Ago at={counts.newest} />
                        </>
                      )}
                    </>
                  ),
                  s.canManage && <a href="#Marketplace">Add a Provider</a>,
                ),
          ],
          [
            "Currency",
            row(
              s.currency + (s.rates ? `. ${ratesNote(s.rates)}` : ""),
              change("Change Currency", "settings"),
            ),
          ],
          [
            "Coverage",
            s.restricted
              ? "Only the Servers and Stacks you can open."
              : row(
                  tied === null
                    ? "Nothing was spent, so there is nothing to tie to a Server."
                    : `${tied}% is tied to a Server. ${formatMoney(s.unattached)} is not.`,
                  tied !== null &&
                    tied < 100 &&
                    change("Assign Costs", "unattached"),
                ),
          ],
          [
            "Reported",
            split
              ? reported.length
                ? reported
                    .map((r) => `${r.label} ${formatMoney(r.spend)}`)
                    .join(", ")
                : "Nothing from a provider."
              : undefined,
          ],
          [
            "Added by Hand",
            split
              ? row(
                  byHand ? formatMoney(byHand.spend) : "No manual costs.",
                  change("Manual Costs", "manual"),
                )
              : undefined,
          ],
          [
            "Estimated",
            s.current
              ? `The forecast of ${formatMoney(s.forecast)} is an estimate. Providers may also report estimates until their invoice arrives.`
              : "Nothing. The month is over.",
          ],
        ]}
      />
    </Panel>
  );
}
