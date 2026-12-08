// Container and machine sources in the backup policy editor: their fields,
// how they read as text, and how a draft becomes a source.
import { Field } from "../../../components/ui";
import { HelpTip } from "../../../components/HelpTip";

export type RecoverySource = {
  container?: string;
  consistency?: "none" | "exec" | "pause" | "stop";
  preExec?: string[];
  postExec?: string[];
  includeImage?: boolean;
  timeout?: number;
  mode?: "filesystem" | "block";
  devices?: string[];
  snapshot?: "none" | "lvm";
};

// RecoveryDraft holds the editable fields, with lists as text.
export type RecoveryDraft = {
  container: string;
  consistency: "none" | "exec" | "pause" | "stop";
  preExec: string;
  postExec: string;
  includeImage: boolean;
  mode: "filesystem" | "block";
  devices: string;
  snapshot: "none" | "lvm";
};

export const recoveryKinds = {
  container: "A container (data, configuration, image)",
  machine: "The whole machine (image)",
} as const;

const lines = (s: string) =>
  s
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);

export const recoveryDraftOf = (s: RecoverySource): RecoveryDraft => ({
  container: s.container ?? "",
  consistency: s.consistency ?? "pause",
  preExec: (s.preExec ?? []).join("\n"),
  postExec: (s.postExec ?? []).join("\n"),
  includeImage: s.includeImage ?? false,
  mode: s.mode ?? "filesystem",
  devices: (s.devices ?? []).join("\n"),
  snapshot: s.snapshot ?? "none",
});

export function recoverySourceOf(
  kind: "container" | "machine",
  d: RecoveryDraft,
  timeout: number,
): RecoverySource {
  if (kind === "container")
    return {
      container: d.container.trim(),
      consistency: d.consistency,
      preExec: d.consistency === "exec" ? lines(d.preExec) : [],
      postExec: d.consistency === "exec" ? lines(d.postExec) : [],
      includeImage: d.includeImage,
      timeout: d.consistency === "exec" ? timeout : 0,
    };
  return d.mode === "block"
    ? { mode: "block", devices: lines(d.devices), snapshot: d.snapshot }
    : { mode: "filesystem" };
}

export function describeRecovery(kind: string, s: RecoverySource) {
  if (kind === "container")
    return `container ${s.container}${s.includeImage ? " with its image" : ""}, ${consistencyWords[s.consistency ?? "none"]}`;
  return s.mode === "block"
    ? `disk images of ${(s.devices ?? []).join(", ")}${s.snapshot === "lvm" ? " through LVM snapshots" : ""}`
    : "every local file system and the disk layout";
}

const consistencyWords: Record<string, string> = {
  none: "copied while it runs",
  exec: "with commands inside it",
  pause: "paused for the copy",
  stop: "stopped for the copy",
};

const consistencies: [RecoveryDraft["consistency"], string, string][] = [
  [
    "pause",
    "Pause for the copy",
    "Freezes the container while its data is copied, then resumes it. No writes land mid-copy; seconds of stall.",
  ],
  [
    "exec",
    "Run commands inside it",
    "Application-consistent: a dump or flush before the copy (needs -backup-commands). Keeps running.",
  ],
  [
    "stop",
    "Stop for the copy",
    "Fully consistent; the container is down for the copy and started again after.",
  ],
  [
    "none",
    "Copy while it runs",
    "No downtime, crash-consistent at best. For static content.",
  ],
];

// RecoverySourceFields edits a container or machine source.
export function RecoverySourceFields({
  kind,
  draft,
  timeout,
  onChange,
  onTimeout,
}: {
  kind: "container" | "machine";
  draft: RecoveryDraft;
  timeout: number;
  onChange: (patch: Partial<RecoveryDraft>) => void;
  onTimeout: (seconds: number) => void;
}) {
  if (kind === "container")
    return (
      <div className="rc-source">
        <Field label="Container" hint="Its name on the policy's Server.">
          <input
            className="mono"
            value={draft.container}
            placeholder="postgres-1"
            onChange={(e) => onChange({ container: e.target.value })}
            required
          />
        </Field>
        <fieldset className="rc-choices">
          <legend>Consistency</legend>
          {consistencies.map(([value, label, detail]) => (
            <label key={value} className="rc-choice">
              <input
                type="radio"
                name={"consistency-" + draft.container}
                checked={draft.consistency === value}
                onChange={() => onChange({ consistency: value })}
              />
              <span>
                <strong>{label}</strong>
                <small>{detail}</small>
              </span>
            </label>
          ))}
        </fieldset>
        {draft.consistency === "exec" && (
          <div className="form-grid">
            <Field
              label="Before the copy, inside the container"
              keepHint
              hint="Command and arguments, one per line, no shell. Write the dump onto one of its volumes."
            >
              <textarea
                className="mono"
                rows={4}
                value={draft.preExec}
                placeholder={
                  "pg_dumpall\n-U\npostgres\n-f\n/var/lib/postgresql/data/dump.sql"
                }
                onChange={(e) => onChange({ preExec: e.target.value })}
                required
              />
            </Field>
            <Field
              helpDoc="backups.recovery"
              label="After the copy"
              hint="Runs even when the copy fails, such as removing the dump."
            >
              <textarea
                className="mono"
                rows={4}
                value={draft.postExec}
                placeholder={"rm\n/var/lib/postgresql/data/dump.sql"}
                onChange={(e) => onChange({ postExec: e.target.value })}
              />
            </Field>
            <Field label="Command timeout (seconds)" hint="0: 300 seconds.">
              <input
                type="number"
                min={0}
                max={86400}
                value={timeout}
                onChange={(e) => onTimeout(Number(e.target.value))}
              />
            </Field>
          </div>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={draft.includeImage}
            onChange={(e) => onChange({ includeImage: e.target.checked })}
          />
          Also save the image, for images built locally or from registries that
          may go away (otherwise restores pull its recorded digest)
        </label>
      </div>
    );
  return (
    <div className="rc-source">
      <fieldset className="rc-choices">
        <legend>Image</legend>
        <label className="rc-choice">
          <input
            type="radio"
            name="machine-mode"
            checked={draft.mode === "filesystem"}
            onChange={() => onChange({ mode: "filesystem" })}
          />
          <span>
            <strong>Every local file system</strong>
            <HelpTip as="small" doc="backups.recovery">
              A file-level image for bare-metal restores and single files alike.
              Network and pseudo file systems are left out.
            </HelpTip>
          </span>
        </label>
        <label className="rc-choice">
          <input
            type="radio"
            name="machine-mode"
            checked={draft.mode === "block"}
            onChange={() => onChange({ mode: "block" })}
          />
          <span>
            <strong>Whole disks, block by block</strong>
            <HelpTip as="small" doc="backups.recovery">
              Each device as a raw image. Exact, but files cannot be browsed;
              in-use disks are crash-consistent unless read through LVM
              snapshots.
            </HelpTip>
          </span>
        </label>
      </fieldset>
      {draft.mode === "block" && (
        <div className="form-grid">
          <Field label="Devices" hint="Block devices, one per line.">
            <textarea
              className="mono"
              rows={2}
              value={draft.devices}
              placeholder={"/dev/vda"}
              onChange={(e) => onChange({ devices: e.target.value })}
              required
            />
          </Field>
          <Field label="Read through">
            <select
              value={draft.snapshot}
              onChange={(e) =>
                onChange({ snapshot: e.target.value as "none" | "lvm" })
              }
            >
              <option value="none">The device as it is</option>
              <option value="lvm">
                An LVM snapshot of each logical volume
              </option>
            </select>
          </Field>
        </div>
      )}
      <p className="muted">
        Needs the agent running as root on the host with{" "}
        <code>-machine-backups</code>; it reads every file on the Server.{" "}
        <HelpTip as="span" doc="backups.recovery">
          Restores boot the machine from recovery media (Backups → Recovery).
        </HelpTip>
      </p>
    </div>
  );
}
