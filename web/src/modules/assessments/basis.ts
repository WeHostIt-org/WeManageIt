// What an assessment score rests on, in words, and the Compliance findings
// behind it: the packs are Compliance benchmarks, so their failing checks
// are ordinary findings there.
import { oldestRead, plural, type Basis } from "../../components/ScoreBasis";
import { formatDateTime } from "../../lib/datetime";
import { findingsHref } from "../compliance/score";
import type { AssessOverview, AssessServer, PackInfo } from "./model";

export const findingsOf = (environmentId?: string) =>
  findingsHref(environmentId ? { asset: "server:" + environmentId } : {});

const packNames = (ids: string[], packs: PackInfo[]) =>
  packs
    .filter((p) => ids.includes(p.id))
    .map((p) => p.name)
    .join(", ");

const how =
  "The share of the checks that pass, weighted by severity. Excepted checks and checks that do not apply are left out.";

export function serverBasis(s: AssessServer, packs: PackInfo[]): Basis {
  return {
    source: packNames(s.packs, packs) || "No pack is chosen",
    counted: `${plural(s.passed + s.failed, "check")}: ${s.passed} passed and ${s.failed} failed`,
    leftOut: `${s.waived} excepted, ${s.notApplicable} not applicable, ${s.errors} not checked`,
    period: s.checkedAt
      ? `The assessment of ${formatDateTime(s.checkedAt)}`
      : "Not assessed yet",
    how,
  };
}

export function averageBasis(data: AssessOverview): Basis {
  const on = data.servers.filter((s) => s.enabled);
  const scored = on.filter((s) => s.score !== null);
  const eligible = data.servers.filter((s) => s.eligible);
  const oldest = oldestRead(scored.map((s) => s.checkedAt));
  const sum = (of: (s: AssessServer) => number) =>
    scored.reduce((n, s) => n + of(s), 0);
  return {
    source:
      packNames([...new Set(on.flatMap((s) => s.packs))], data.packs) ||
      "No pack is turned on",
    counted: `${scored.length} of ${plural(eligible.length, "Server")} that can be assessed, ${plural(
      sum((s) => s.passed + s.failed),
      "check",
    )}`,
    leftOut: `${sum((s) => s.waived)} excepted, ${sum((s) => s.notApplicable)} not applicable, ${sum((s) => s.errors)} not checked`,
    period: oldest
      ? `The latest assessment of each Server, the oldest from ${formatDateTime(oldest)}`
      : "No Server has been assessed yet",
    how: "The average of the Servers' scores. " + how,
  };
}
