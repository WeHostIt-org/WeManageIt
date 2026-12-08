// Bare-metal restores: the recovery server and which of its disks each of
// the machine's disks goes onto, and the review of what gets erased.
import { useEffect, useState } from "react";
import { HardDrive, RefreshCw } from "lucide-react";
import { api, message, type Environment } from "../../../lib/api";
import { ErrorBox, Field } from "../../../components/ui";
import { Status, bytes } from "../../../components/workspace";
import type {
  MachineManifest,
  MachinePlan,
  RecoveryDisk,
  RecoveryItem,
} from "./types";
import { HelpTip } from "../../../components/HelpTip";

export type MachineTarget = {
  environmentId: string;
  disks: Record<string, string>;
  newIdentity: boolean;
};

// recoveryServers puts servers enrolled from recovery media first; the
// machine's own agent cannot rebuild its own disks.
export const recoveryServers = (servers: Environment[], item: RecoveryItem) =>
  servers
    .filter((s) => s.name !== item.host)
    .sort(
      (a, b) =>
        Number(b.tags.includes("recovery")) -
          Number(a.tags.includes("recovery")) || a.name.localeCompare(b.name),
    );

export function MachineTargetFields({
  item,
  servers,
  manifest,
  value,
  onChange,
}: {
  item: RecoveryItem;
  servers: Environment[];
  manifest: MachineManifest | null;
  value: MachineTarget;
  onChange: (patch: Partial<MachineTarget>) => void;
}) {
  const [disks, setDisks] = useState<RecoveryDisk[] | null>(null),
    [error, setError] = useState(""),
    [loading, setLoading] = useState(false);
  const candidates = recoveryServers(servers, item);
  async function load(env: string) {
    if (!env) return;
    setLoading(true);
    try {
      const list = await api<RecoveryDisk[]>(
        "/backup-recovery/disks?environmentId=" + env,
      );
      setDisks(list);
      setError("");
      // Propose a mapping: each original disk onto the first free disk
      // here that is large enough and not in use.
      if (manifest) {
        const used = new Set<string>(),
          next: Record<string, string> = {};
        for (const d of manifest.disks.filter((d) => d.partitions.length > 0)) {
          const fit = list.find(
            (t) =>
              !used.has(t.path) && t.mounted.length === 0 && t.size >= d.size,
          );
          if (fit) {
            next[d.path] = fit.path;
            used.add(fit.path);
          }
        }
        onChange({ disks: next });
      }
    } catch (e) {
      setDisks(null);
      setError(message(e));
    } finally {
      setLoading(false);
    }
  }
  useEffect(() => {
    void load(value.environmentId);
    // Disks are read when the recovery server changes.
  }, [value.environmentId, manifest]);
  return (
    <div className="rc-target">
      <div className="form-grid">
        <Field
          helpDoc="backups.recovery"
          label="Recovery Server"
          hint="The machine booted from recovery media, enrolled with a recovery command. Not the machine's own running agent."
        >
          <select
            value={value.environmentId}
            onChange={(e) =>
              onChange({ environmentId: e.target.value, disks: {} })
            }
            required
          >
            <option value="" disabled>
              Choose the recovery Server
            </option>
            {candidates.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
                {s.tags.includes("recovery") ? " (recovery media)" : ""}
              </option>
            ))}
          </select>
        </Field>
      </div>
      {candidates.length === 0 && (
        <p className="muted">
          No other Server is connected.{" "}
          <HelpTip as="span" doc="backups.recovery">
            Create a recovery command under Recovery media and run it in a live
            system on the machine.
          </HelpTip>
        </p>
      )}
      <ErrorBox error={error} />
      {manifest && value.environmentId && (
        <div
          className="table-scroll rc-table"
          tabIndex={0}
          aria-label="Disk mapping"
        >
          <table>
            <thead>
              <tr>
                <th scope="col">Disk of {manifest.hostname}</th>
                <th scope="col">Was</th>
                <th scope="col">Restore onto</th>
              </tr>
            </thead>
            <tbody>
              {manifest.disks.map((d) => (
                <tr key={d.path}>
                  <th scope="row">
                    <span className="mono">{d.path}</span>
                    <small className="row-detail">
                      {[d.model, d.table.toUpperCase()]
                        .filter(Boolean)
                        .join(" · ")}
                    </small>
                  </th>
                  <td>
                    {bytes(d.size)}
                    <small className="row-detail">
                      {d.partitions
                        .map(
                          (p) =>
                            p.mountpoint || p.fstype || "partition " + p.number,
                        )
                        .filter(Boolean)
                        .join(", ") || "No partitions"}
                    </small>
                  </td>
                  <td>
                    <select
                      aria-label={"Restore " + d.path + " onto"}
                      value={value.disks[d.path] ?? ""}
                      onChange={(e) => {
                        const next = { ...value.disks };
                        if (e.target.value) next[d.path] = e.target.value;
                        else delete next[d.path];
                        onChange({ disks: next });
                      }}
                    >
                      <option value="">Do not restore this disk</option>
                      {(disks ?? []).map((t) => (
                        <option
                          key={t.path}
                          value={t.path}
                          disabled={t.mounted.length > 0 || t.size < d.size}
                        >
                          {t.path} · {bytes(t.size)}
                          {t.model ? " · " + t.model : ""}
                          {t.mounted.length > 0
                            ? " · in use"
                            : t.size < d.size
                              ? " · too small"
                              : ""}
                        </option>
                      ))}
                    </select>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {value.environmentId && (
        <div className="button-row">
          <button
            type="button"
            disabled={loading}
            onClick={() => void load(value.environmentId)}
          >
            <RefreshCw size={16} aria-hidden="true" />
            {loading ? "Reading disks…" : "Read Disks Again"}
          </button>
        </div>
      )}
      <label className="check">
        <input
          type="checkbox"
          checked={value.newIdentity}
          onChange={(e) => onChange({ newIdentity: e.target.checked })}
        />
        Enrol the restored machine as a new Server (when the original still
        runs, two machines must not share one identity)
      </label>
    </div>
  );
}

// MachineReview puts the disks that will be erased first, then every step.
export function MachineReview({
  plan,
  server,
}: {
  plan: MachinePlan;
  server: string;
}) {
  return (
    <div className="rc-review">
      <p className="rc-lede">
        Rebuilds <strong>{plan.hostname}</strong> (
        {plan.mode === "block" ? "disk images" : "file systems"},{" "}
        {plan.boot.toUpperCase()} boot) on the disks of {server}.
      </p>
      {plan.conflicts.length > 0 && (
        <ul className="rc-issues" aria-label="Problems">
          {plan.conflicts.map((c) => (
            <li key={c}>
              <Status tone="bad">{c}</Status>
            </li>
          ))}
        </ul>
      )}
      {plan.warnings.length > 0 && (
        <ul className="rc-issues" aria-label="Notes">
          {plan.warnings.map((c) => (
            <li key={c}>
              <Status tone="warn">{c}</Status>
            </li>
          ))}
        </ul>
      )}
      <section className="rc-erase" aria-labelledby="rc-erase-title">
        <h3 id="rc-erase-title">
          <Status tone="bad">Everything on these disks is erased</Status>
        </h3>
        <ul>
          {plan.erase.map((d) => {
            const from = plan.mapping.find((m) => m.target === d.path);
            return (
              <li key={d.path}>
                <HardDrive size={18} aria-hidden="true" />
                <span>
                  <strong className="mono">{d.path}</strong> {bytes(d.size)}
                  {d.model && ` · ${d.model}`}
                  {d.serial && <span className="mono"> · {d.serial}</span>}
                  <small>
                    {d.partitions.length > 0
                      ? `Holds ${d.partitions.join(", ")} now`
                      : "No partitions now"}
                    {from && ` · becomes ${from.original}`}
                  </small>
                </span>
              </li>
            );
          })}
        </ul>
      </section>
      <ol className="rc-steps">
        {plan.steps.map((s) => (
          <li key={s}>{s}</li>
        ))}
      </ol>
    </div>
  );
}
