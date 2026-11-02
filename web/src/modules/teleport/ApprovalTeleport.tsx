import { useCallback, useEffect, useState } from "react";
import { ExternalLink } from "lucide-react";
import { api } from "../../lib/api";
import { useLive } from "../../lib/live";
import { Status, type Tone } from "../../components/workspace";
import type { TeleportApprovalStatus } from "./types";

const applied: Record<
  Exclude<TeleportApprovalStatus["applyState"], "">,
  [Tone, string]
> = {
  pending: ["warn", "Not yet applied in Teleport; retrying"],
  applied: ["good", "Applied in Teleport"],
  failed: ["bad", "Teleport refused the answer"],
  conflict: ["warn", "Teleport was answered differently"],
};

// ApprovalTeleport says where a Teleport access request stands in Teleport:
// its state there and whether the answer given here is applied.
export function ApprovalTeleport({
  approvalId,
  state,
}: {
  approvalId: string;
  state: string;
}) {
  const [status, setStatus] = useState<TeleportApprovalStatus | null>(null);
  const load = useCallback(async () => {
    try {
      setStatus(
        await api<TeleportApprovalStatus>("/teleport/approvals/" + approvalId),
      );
    } catch {
      setStatus(null);
    }
  }, [approvalId]);
  useEffect(() => {
    void load();
  }, [load, state]);
  useLive(["api:/approvals", "api:/teleport/connections"], load);
  if (!status) return null;
  const a = status.applyState ? applied[status.applyState] : null;
  return (
    <p className="muted">
      Teleport {status.name}: request {status.state}
      {a && (
        <>
          {" · "}
          <Status tone={a[0]}>{a[1]}</Status>
          {status.error ? ` (${status.error})` : ""}
        </>
      )}{" "}
      <a href={status.webUrl} target="_blank" rel="noreferrer">
        Open in Teleport <ExternalLink size={14} aria-hidden="true" />
      </a>
    </p>
  );
}
