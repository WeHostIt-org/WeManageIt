// OpenBao is the OpenBao add-on's panel on its page, one per installation:
// its state, Initialise (Core holds the unseal keys, and shows a recovery
// kit once), Unseal Now or a manual share, and a backup policy for its
// raft snapshots. Updates live as the watcher sees it seal and unseal.
import { useCallback, useEffect, useState, type FormEvent } from "react";
import {
  Copy,
  DatabaseBackup,
  Download,
  Eye,
  EyeOff,
  KeyRound,
  LockOpen,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  Ago,
  Facts,
  Panel,
  Status,
  type Tone,
} from "../../components/workspace";
import type { AddonInstallation } from "./Addons";
import { shownZone } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

type BaoStatus = {
  installation: string;
  address: string;
  state: "unreachable" | "uninitialized" | "sealed" | "unsealed";
  detail?: string;
  version?: string;
  initialized: boolean;
  sealed: boolean;
  progress: number;
  threshold: number;
  shares: number;
  coreHoldsKeys: boolean;
  initializedAt: string | null;
  initializedBy: string;
  unsealedAt: string | null;
  backend: {
    id: string;
    name: string;
    default: boolean;
    workspaces: number;
  } | null;
  snapshot: {
    environmentId: string;
    container: string;
    preExec: string[];
    path: string;
  };
};
type BaoInit = {
  recoveryKit: string[];
  threshold: number;
  status: BaoStatus;
  warning?: string;
};

const stateText: Record<BaoStatus["state"], [string, Tone]> = {
  unreachable: ["Unreachable", "bad"],
  uninitialized: ["Not initialised", "warn"],
  sealed: ["Sealed", "bad"],
  unsealed: ["Unsealed", "good"],
};

const shareLabel = (n: number) => `Unseal key ${n + 1}`;

function RecoveryKit({
  kit,
  address,
  onDone,
}: {
  kit: BaoInit;
  address: string;
  onDone: () => void;
}) {
  const [stored, setStored] = useState(false),
    [shown, setShown] = useState(false),
    [note, setNote] = useState("");
  const text =
    `OpenBao recovery kit for ${address}\n` +
    `Any ${kit.threshold} of these ${kit.recoveryKit.length} unseal keys unseal it.\n` +
    `Keep them apart from WeManageIt's own backups.\n\n` +
    kit.recoveryKit.map((k, i) => `${shareLabel(i)}: ${k}`).join("\n") +
    "\n";
  function download() {
    const url = URL.createObjectURL(new Blob([text], { type: "text/plain" }));
    const a = document.createElement("a");
    a.href = url;
    a.download = "openbao-recovery-kit.txt";
    a.click();
    URL.revokeObjectURL(url);
  }
  return (
    <Modal
      title="OpenBao Recovery Kit"
      wide
      onClose={() =>
        stored
          ? onDone()
          : setNote("Store the kit and tick the box before closing.")
      }
    >
      {kit.warning && (
        <p>
          <Status tone="warn">{kit.warning}</Status>
        </p>
      )}
      <p>
        Any {kit.threshold} of the {kit.recoveryKit.length} keys unseal OpenBao
        when Core cannot. It is shown this once; store it offline, apart from
        WeManageIt's backups.
      </p>
      <ol className="bao-kit" aria-label="Unseal keys">
        {kit.recoveryKit.map((k, i) => (
          <li key={i}>
            <span className="muted">{shareLabel(i)}</span>
            <code>{shown ? k : "•".repeat(24)}</code>
          </li>
        ))}
      </ol>
      <div className="form-actions bao-kit-actions">
        <button type="button" onClick={() => setShown(!shown)}>
          {shown ? <EyeOff size={16} /> : <Eye size={16} />}
          {shown ? "Hide Keys" : "Show Keys"}
        </button>
        <button
          type="button"
          onClick={() =>
            void navigator.clipboard
              .writeText(text)
              .then(() => setNote("Copied to the clipboard."))
              .catch(() => setNote("The browser would not copy; download it."))
          }
        >
          <Copy size={16} /> Copy
        </button>
        <button type="button" onClick={download}>
          <Download size={16} /> Download
        </button>
      </div>
      <label className="check">
        <input
          type="checkbox"
          checked={stored}
          onChange={(e) => setStored(e.target.checked)}
        />
        I have stored these keys somewhere safe
      </label>
      {note && <p className="muted small">{note}</p>}
      <div className="form-actions">
        <button
          type="button"
          className="primary"
          disabled={!stored}
          onClick={onDone}
        >
          Done
        </button>
      </div>
    </Modal>
  );
}

function ManualShare({
  status,
  base,
  onStatus,
}: {
  status: BaoStatus;
  base: string;
  onStatus: (s: BaoStatus) => void;
}) {
  const [share, setShare] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      onStatus(await api<BaoStatus>(base + "/unseal", "POST", { share }));
      setShare("");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <form className="bao-share" onSubmit={submit}>
      <ErrorBox error={error} />
      <Field
        label="Unseal key from the recovery kit"
        keepHint
        hint={
          status.threshold
            ? `${status.progress} of ${status.threshold} given. Keys are sent to OpenBao and never stored.`
            : "Keys are sent to OpenBao and never stored."
        }
      >
        <input
          type="password"
          autoComplete="off"
          required
          value={share}
          onChange={(e) => setShare(e.target.value)}
        />
      </Field>
      <button disabled={busy}>{busy ? "Sending…" : "Submit Share"}</button>
    </form>
  );
}

type Repository = { id: string; name: string };
const schedules: [string, string][] = [
  ["0 * * * *", "Every hour"],
  ["0 */6 * * *", "Every 6 hours"],
  ["0 3 * * *", "Daily at 03:00"],
];

function ProtectWithBackups({
  status,
  name,
  onClose,
}: {
  status: BaoStatus;
  name: string;
  onClose: () => void;
}) {
  const [repos, setRepos] = useState<Repository[] | null>(null),
    [repo, setRepo] = useState(""),
    [schedule, setSchedule] = useState("0 */6 * * *"),
    [busy, setBusy] = useState(false),
    [done, setDone] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    api<Repository[]>("/backup-repositories")
      .then((r) => {
        setRepos(r);
        setRepo((v) => v || r[0]?.id || "");
      })
      .catch((e) => setError(message(e)));
  }, []);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api("/backup-policies", "POST", {
        name: `${name} OpenBao`,
        environmentId: status.snapshot.environmentId,
        enabled: true,
        sources: [
          {
            name: "openbao",
            kind: "container",
            container: status.snapshot.container,
            consistency: "exec",
            preExec: status.snapshot.preExec,
          },
        ],
        destinations: [{ repositoryId: repo }],
        schedule,
        timezone: shownZone() || "UTC",
      });
      setDone(true);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Protect with Backups" onClose={onClose}>
      {done ? (
        <>
          <p>
            <Status tone="good">
              Backup policy created. It appears in Backups › Policies.
            </Status>
          </p>
          <div className="form-actions">
            <button type="button" className="primary" onClick={onClose}>
              Close
            </button>
          </div>
        </>
      ) : (
        <form onSubmit={submit} className="fleet-form">
          <ErrorBox error={error} />
          <HelpTip doc="marketplace" className="muted">
            Takes a raft snapshot in the {status.snapshot.container} container (
            <code>{status.snapshot.path}</code>) and backs up its data.
          </HelpTip>
          <p className="muted">
            Restoring the snapshot also needs the unseal keys, which Core and
            your recovery kit hold.
          </p>
          {repos && repos.length === 0 ? (
            <p className="muted">
              Add a backup repository first, in Backups › Repositories.
            </p>
          ) : (
            <>
              <Field label="Repository">
                <select
                  required
                  value={repo}
                  onChange={(e) => setRepo(e.target.value)}
                >
                  {(repos ?? []).map((r) => (
                    <option key={r.id} value={r.id}>
                      {r.name}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="Schedule">
                <select
                  value={schedule}
                  onChange={(e) => setSchedule(e.target.value)}
                >
                  {schedules.map(([v, l]) => (
                    <option key={v} value={v}>
                      {l}
                    </option>
                  ))}
                </select>
              </Field>
            </>
          )}
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button className="primary" disabled={busy || !repo}>
              {busy ? "Creating…" : "Create Backup Policy"}
            </button>
          </div>
        </form>
      )}
    </Modal>
  );
}

export function OpenBaoPanel({
  installation: i,
}: {
  installation: AddonInstallation;
}) {
  const base = `/addons/openbao/installations/${i.id}`;
  const [status, setStatus] = useState<BaoStatus | null>(null),
    [kit, setKit] = useState<BaoInit | null>(null),
    [busy, setBusy] = useState(""),
    [backups, setBackups] = useState(false),
    [error, setError] = useState("");
  const load = useCallback(
    () =>
      api<BaoStatus>(base + "/status")
        .then((s) => {
          setStatus(s);
          setError("");
        })
        .catch((e) => setError(message(e))),
    [base],
  );
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/addons/openbao", "api:/secret-backends"], load);

  async function initialise() {
    setBusy("init");
    setError("");
    try {
      const out = await api<BaoInit>(base + "/init", "POST");
      setStatus(out.status);
      setKit(out);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  async function unsealNow() {
    setBusy("unseal");
    setError("");
    try {
      setStatus(await api<BaoStatus>(base + "/unseal", "POST", {}));
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }

  const [label, tone] = status
    ? stateText[status.state]
    : ["Checking…", "unknown" as Tone];
  return (
    <Panel
      title={`OpenBao on ${i.environment}`}
      meta={<Status tone={tone}>{label}</Status>}
      action={
        status?.initialized ? (
          <button type="button" onClick={() => setBackups(true)}>
            <DatabaseBackup size={16} aria-hidden="true" /> Protect with Backups
          </button>
        ) : undefined
      }
    >
      <ErrorBox error={error} />
      {status && (
        <>
          {status.state === "unreachable" && (
            <p>
              Core cannot reach OpenBao at <code>{status.address}</code>
              {status.detail ? `: ${status.detail}` : "."} Check the {i.name}{" "}
              Stack's container; references to OpenBao fail until it answers.
            </p>
          )}
          {status.state === "uninitialized" && (
            <>
              <p>OpenBao is running but empty. You get a recovery kit once.</p>
              <HelpTip doc="marketplace">
                Initialise creates its keys, enables a KV store at secret/ and
                registers it as a Secret Backend for bao:// references.
              </HelpTip>
              <button
                type="button"
                className="primary"
                disabled={busy !== ""}
                onClick={() => void initialise()}
              >
                <KeyRound size={16} aria-hidden="true" />
                {busy === "init" ? "Initialising…" : "Initialise OpenBao"}
              </button>
            </>
          )}
          {status.state === "sealed" && (
            <>
              <p>
                OpenBao is sealed, so references to it fail.{" "}
                {status.coreHoldsKeys
                  ? "Core unseals it automatically within a minute; unseal now to skip the wait."
                  : "Core does not hold its keys: give unseal keys from the recovery kit."}
              </p>
              {status.coreHoldsKeys && (
                <button
                  type="button"
                  className="primary"
                  disabled={busy !== ""}
                  onClick={() => void unsealNow()}
                >
                  <LockOpen size={16} aria-hidden="true" />
                  {busy === "unseal" ? "Unsealing…" : "Unseal Now"}
                </button>
              )}
              <details className="bao-manual" open={!status.coreHoldsKeys}>
                <summary>Unseal with the recovery kit</summary>
                <ManualShare status={status} base={base} onStatus={setStatus} />
              </details>
            </>
          )}
          <Facts
            items={[
              ["Address", <code>{status.address}</code>],
              ["Version", status.version || undefined],
              [
                "Keys",
                status.initialized
                  ? status.coreHoldsKeys
                    ? `Held by Core · ${status.threshold || 3} of ${status.shares || 5} unseal`
                    : "Not held by Core"
                  : undefined,
              ],
              [
                "Initialised",
                status.initializedAt ? (
                  <>
                    <Ago at={status.initializedAt} /> by {status.initializedBy}
                  </>
                ) : undefined,
              ],
              [
                "Unsealed",
                status.unsealedAt && status.state === "unsealed" ? (
                  <Ago at={status.unsealedAt} />
                ) : undefined,
              ],
              [
                "Secret Backend",
                status.backend
                  ? `${status.backend.name}${status.backend.default ? " · default for bao://" : ""} · ${
                      status.backend.workspaces
                        ? `${status.backend.workspaces} workspace${status.backend.workspaces === 1 ? "" : "s"}`
                        : "administrators only"
                    }`
                  : undefined,
              ],
            ]}
          />
          {status.backend && (
            <HelpTip doc="marketplace" className="muted small">
              Choose which workspaces may use it, and their path prefixes, in
              Integrations › Shared configuration › Secret Backends.
            </HelpTip>
          )}
        </>
      )}
      {kit && (
        <RecoveryKit
          kit={kit}
          address={status?.address ?? ""}
          onDone={() => setKit(null)}
        />
      )}
      {backups && status && (
        <ProtectWithBackups
          status={status}
          name={i.name}
          onClose={() => setBackups(false)}
        />
      )}
    </Panel>
  );
}
