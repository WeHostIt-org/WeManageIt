import { Ago, Status, type Tone } from "../../../components/workspace";
import { size } from "../format";

export type RepositoryUse = {
  id: string;
  name: string;
  kind: string;
  enabled: boolean;
  immutability: string;
  snapshots: number;
  policies: number;
  size: { bytes: number; uncompressed: number; at: string } | null;
  verify: { status: string; at: string } | null;
  check: { state: string; at: string } | null;
  syncError: string;
};

const kinds: Record<string, string> = {
  local: "Local",
  s3: "S3",
  restic: "restic",
};

function verifyState(r: RepositoryUse): [Tone, string] {
  if (!r.verify?.status) return ["unknown", "Integrity never checked"];
  if (r.verify.status === "ok") return ["good", "Integrity checked"];
  if (r.verify.status === "damaged") return ["bad", "Damaged"];
  return ["bad", "Check failed"];
}

// CapacityMeter lists repositories by what they store, as a share of
// everything stored, with compression, snapshots and integrity beside
// each. Restic repositories have no fixed size, so free space is never
// guessed; an unmeasured repository says so.
export function CapacityMeter({
  repositories,
  onOpen,
}: {
  repositories: RepositoryUse[];
  onOpen?: () => void;
}) {
  const measured = repositories.filter((r) => r.size);
  const total = measured.reduce((n, r) => n + (r.size?.bytes ?? 0), 0);
  const sorted = [...repositories].sort(
    (a, b) => (b.size?.bytes ?? -1) - (a.size?.bytes ?? -1),
  );
  return (
    <ul className="bk-capacity">
      {sorted.map((r) => {
        const share = r.size && total ? r.size.bytes / total : 0;
        const ratio =
          r.size && r.size.bytes > 0 && r.size.uncompressed > 0
            ? r.size.uncompressed / r.size.bytes
            : null;
        const [tone, text] = verifyState(r);
        return (
          <li key={r.id}>
            <div className="bk-capacity-head">
              {onOpen ? (
                <button type="button" className="row-link" onClick={onOpen}>
                  {r.name}
                </button>
              ) : (
                <strong>{r.name}</strong>
              )}
              <span className="kind-tag">{kinds[r.kind] ?? r.kind}</span>
              <span className="bk-capacity-size">
                {r.size
                  ? `${size(r.size.bytes)} · ${Math.round(share * 100)}% of stored`
                  : "Not measured"}
              </span>
            </div>
            {r.size && (
              <div
                className="bk-meter"
                role="meter"
                aria-label={`${r.name}: share of stored backups`}
                aria-valuemin={0}
                aria-valuemax={100}
                aria-valuenow={Math.round(share * 100)}
                aria-valuetext={`${Math.round(share * 100)}% of ${size(total)} stored`}
              >
                <span
                  style={{
                    inlineSize: `${Math.max(share * 100, 1)}%`,
                  }}
                />
              </div>
            )}
            <small className="bk-capacity-detail">
              <Status tone={tone}>{text}</Status>
              <span>
                {r.snapshots.toLocaleString()} snapshot
                {r.snapshots === 1 ? "" : "s"} · {r.policies} polic
                {r.policies === 1 ? "y" : "ies"}
                {ratio && ratio > 1.05 && ` · ${ratio.toFixed(1)}× compressed`}
                {r.immutability && ` · ${r.immutability}`}
                {!r.enabled && " · disabled"}
              </span>
              {r.size && (
                <span>
                  measured <Ago at={r.size.at} />
                </span>
              )}
              {r.syncError && <Status tone="warn">Catalog out of date</Status>}
            </small>
          </li>
        );
      })}
    </ul>
  );
}
