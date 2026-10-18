import type { ReactNode } from "react";
import { Status, type Tone } from "../../../components/workspace";

// HealthSummary is the backup workspace's verdict in one sentence: whether
// everything that should be protected is, and if not, how much is not. It
// never reads healthy while something could not be checked.
export function HealthSummary({
  tone,
  title,
  children,
}: {
  tone: Tone;
  title: string;
  children?: ReactNode;
}) {
  return (
    <div className={"bk-health " + tone} role="status">
      <Status tone={tone}>{title}</Status>
      {children && <p>{children}</p>}
    </div>
  );
}

// backupHealth turns the dashboard's counts into the verdict.
export function backupHealth({
  failing,
  attention,
  stale,
  missing,
  copies,
  unchecked,
}: {
  failing: number;
  attention: number;
  stale: number;
  missing: number;
  copies: number;
  unchecked: number;
}): { tone: Tone; title: string } {
  if (failing)
    return {
      tone: "bad",
      title: `${failing} polic${failing === 1 ? "y is" : "ies are"} failing`,
    };
  if (missing)
    return {
      tone: "bad",
      title: `${missing} of ${copies} cop${copies === 1 ? "y has" : "ies have"} no recovery point`,
    };
  if (attention)
    return {
      tone: "warn",
      title: `${attention} polic${attention === 1 ? "y needs" : "ies need"} attention`,
    };
  if (stale)
    return {
      tone: "warn",
      title: `${stale} of ${copies} cop${copies === 1 ? "y is" : "ies are"} older than 2 days`,
    };
  if (unchecked)
    return {
      tone: "neutral",
      title: "Every copy is fresh; integrity is not checked everywhere",
    };
  return { tone: "good", title: "Every copy is fresh and checked" };
}
