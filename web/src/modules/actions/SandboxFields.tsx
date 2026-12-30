import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { ShieldCheck } from "lucide-react";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { api, message, type Environment } from "../../lib/api";
import { HelpTip } from "../../components/HelpTip";

export type Sandbox = {
  mode?: "" | "process" | "container";
  network?: "full" | "none" | "allowlist";
  hosts?: string[];
  readPaths?: string[];
  writePaths?: string[];
  memoryMb?: number;
  cpus?: number;
  pids?: number;
  readOnlyRoot?: boolean;
  runtime?: string;
  user?: string;
};

const list = (s: string) =>
  s
    .split(/[\s,]+/)
    .map((x) => x.trim())
    .filter(Boolean);

// SandboxFields edits a sandbox profile. kind limits the choices to what a
// runtime supports: network allowlists are enforced by Deno.
export function SandboxFields({
  value,
  onChange,
  kind,
  inherit,
  template = false,
}: {
  value: Sandbox;
  onChange: (s: Sandbox) => void;
  kind?: "deno" | "container";
  // inherit labels the empty choice: the default, or no sandbox.
  inherit: string;
  // template edits a sandbox template, which is always a container.
  template?: boolean;
}) {
  const set = (patch: Partial<Sandbox>) => onChange({ ...value, ...patch });
  const [hosts, setHosts] = useState((value.hosts ?? []).join(", ")),
    [read, setRead] = useState((value.readPaths ?? []).join("\n")),
    [write, setWrite] = useState((value.writePaths ?? []).join("\n"));
  const mode = template ? "container" : (value.mode ?? "");
  const allowlist = !template && mode === "process" && kind !== "container";
  return (
    <div className="sandbox-fields">
      <div className="form-grid">
        {!template && (
          <Field
            helpDoc="actions"
            label="Sandbox"
            hint={
              mode === "process"
                ? "Linux namespaces (bubblewrap) around the process on Core or a Linux worker."
                : mode === "container"
                  ? "A container with no capabilities and no privilege escalation, on a Docker Server" +
                    (kind === "deno"
                      ? ": Deno runs in the denoland/deno image."
                      : ".")
                  : undefined
            }
          >
            <select
              value={mode}
              onChange={(e) =>
                onChange(
                  e.target.value
                    ? {
                        ...value,
                        mode: e.target.value as Sandbox["mode"],
                        network: value.network ?? "full",
                      }
                    : {},
                )
              }
            >
              <option value="">{inherit}</option>
              <option value="process">Process sandbox</option>
              <option value="container">Container sandbox</option>
            </select>
          </Field>
        )}
        {mode && (
          <Field
            helpDoc="actions"
            label="Network"
            hint={
              value.network === "none"
                ? "Nothing is reachable, including the WeManageIt API."
                : undefined
            }
          >
            <select
              value={value.network ?? "full"}
              onChange={(e) =>
                set({ network: e.target.value as Sandbox["network"] })
              }
            >
              <option value="full">Full access</option>
              <option value="none">None</option>
              {(allowlist || value.network === "allowlist") && (
                <option value="allowlist">Only listed hosts</option>
              )}
            </select>
          </Field>
        )}
      </div>
      {mode && (
        <>
          {value.network === "allowlist" && (
            <Field
              helpDoc="actions"
              label="Allowed hosts"
              hint="Host names or addresses, optionally with a port. Core's API is always allowed."
            >
              <input
                value={hosts}
                placeholder="api.example.org, 10.0.0.5:5432"
                onChange={(e) => setHosts(e.target.value)}
                onBlur={() => set({ hosts: list(hosts) })}
              />
            </Field>
          )}
          <div className="form-grid">
            <Field
              label="Also readable"
              hint="Absolute host paths, one per line."
            >
              <textarea
                rows={2}
                className="mono"
                value={read}
                onChange={(e) => setRead(e.target.value)}
                onBlur={() => set({ readPaths: list(read) })}
              />
            </Field>
            <Field
              label="Also writable"
              hint="The working directory is always writable."
            >
              <textarea
                rows={2}
                className="mono"
                value={write}
                onChange={(e) => setWrite(e.target.value)}
                onBlur={() => set({ writePaths: list(write) })}
              />
            </Field>
          </div>
          <div className="form-grid sandbox-limits">
            <Field
              helpDoc="actions"
              label="Memory (MB)"
              hint={
                mode === "process"
                  ? "Deno's heap, or the address space of other programs."
                  : "0 is no limit."
              }
            >
              <input
                type="number"
                min={0}
                value={value.memoryMb ?? 0}
                onChange={(e) =>
                  set({ memoryMb: Number(e.target.value) || undefined })
                }
              />
            </Field>
            {mode === "container" && (
              <>
                <Field label="CPUs">
                  <input
                    type="number"
                    min={0}
                    step={0.25}
                    value={value.cpus ?? 0}
                    onChange={(e) =>
                      set({ cpus: Number(e.target.value) || undefined })
                    }
                  />
                </Field>
                <Field label="Processes">
                  <input
                    type="number"
                    min={0}
                    value={value.pids ?? 0}
                    onChange={(e) =>
                      set({ pids: Number(e.target.value) || undefined })
                    }
                  />
                </Field>
                <Field
                  helpDoc="actions"
                  label="Container runtime"
                  hint="Such as runsc (gVisor); empty uses the Server's default."
                >
                  <input
                    value={value.runtime ?? ""}
                    onChange={(e) =>
                      set({ runtime: e.target.value || undefined })
                    }
                  />
                </Field>
                <Field
                  label="Run as user"
                  hint="A user or UID, optionally :group."
                >
                  <input
                    value={value.user ?? ""}
                    placeholder="1000:1000"
                    onChange={(e) => set({ user: e.target.value || undefined })}
                  />
                </Field>
              </>
            )}
          </div>
          {mode === "container" && (
            <label className="check">
              <input
                type="checkbox"
                checked={!!value.readOnlyRoot}
                onChange={(e) => set({ readOnlyRoot: e.target.checked })}
              />
              Read-only root filesystem (with a private /tmp and a fresh /work)
            </label>
          )}
        </>
      )}
    </div>
  );
}

type Isolation = { required: boolean; default: Sandbox; process?: string };

// IsolationDialog edits the instance's script isolation.
export function IsolationDialog({ onClose }: { onClose: () => void }) {
  const [iso, setIso] = useState<Isolation | null>(null),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(false),
    // The Default Docker Server for Container Runtimes (where scripts
    // placed on WeManageIt run when no runner offers their language).
    [fallback, setFallback] = useState<string | null>(null),
    [servers, setServers] = useState<Environment[]>([]);
  useEffect(() => {
    api<Isolation>("/actions/isolation")
      .then(setIso)
      .catch((e) => setError(message(e)));
    api<{ defaultEnvironmentId: string }>("/actions/placement")
      .then((p) => setFallback(p.defaultEnvironmentId))
      .catch(() => {});
    api<Environment[]>("/environments")
      .then((list) => setServers(list.filter((s) => s.kind === "docker")))
      .catch(() => {});
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    // The dialog is portalled out of an Action's form; its submit must not
    // reach that form through React's tree.
    e.stopPropagation();
    if (!iso) return;
    setError("");
    try {
      setIso(
        await api<Isolation>("/actions/isolation", "PUT", {
          required: iso.required,
          default: iso.default,
        }),
      );
      if (fallback !== null) {
        const p = await api<{ defaultEnvironmentId: string }>(
          "/actions/placement",
          "PUT",
          { defaultEnvironmentId: fallback },
        );
        setFallback(p.defaultEnvironmentId);
      }
      setSaved(true);
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title="Script Isolation" onClose={onClose} wide>
      <form onSubmit={save} className="fleet-form">
        <ErrorBox error={error} />
        {!iso ? (
          <LoadingPlaceholder label="Loading…" />
        ) : (
          <>
            <p
              className={
                "status-text " +
                (iso.process === "available" ? "good" : "neutral")
              }
            >
              <ShieldCheck size={16} aria-hidden />
              {iso.process === "available"
                ? "Core can run process sandboxes."
                : iso.process}
            </p>
            <SandboxFields
              value={iso.default}
              inherit="No sandbox by default"
              onChange={(d) => {
                setIso({ ...iso, default: d });
                setSaved(false);
              }}
            />
            <label className="check">
              <input
                type="checkbox"
                checked={iso.required}
                onChange={(e) => {
                  setIso({ ...iso, required: e.target.checked });
                  setSaved(false);
                }}
              />
              Require a sandbox for every run: Actions without one, and without
              a default, do not run
            </label>
            <HelpTip doc="actions" className="muted">
              Actions with their own sandbox use it instead of the default. SQL
              and SSH Actions are never sandboxed.
            </HelpTip>
            {fallback !== null && (
              <Field
                label="Default Docker Server for Container Runtimes"
                hint="Used when no runner offers a script's language, and for Container Image, Browser and dependency scripts. With none, those runs fail."
                keepHint
              >
                <select
                  value={fallback}
                  onChange={(e) => {
                    setFallback(e.target.value);
                    setSaved(false);
                  }}
                >
                  <option value="">None</option>
                  {servers.map((s) => (
                    <option key={s.id} value={s.id}>
                      {s.name}
                    </option>
                  ))}
                </select>
              </Field>
            )}
            {fallback !== null && (
              <HelpTip doc="actions" className="muted">
                In-app upgrades replace Core only. Update the bundled runner on
                Core&apos;s host with{" "}
                <code>
                  docker compose pull runner &amp;&amp; docker compose up -d
                  runner
                </code>
                .
              </HelpTip>
            )}
          </>
        )}
        {saved && (
          <p className="status-text good" role="status">
            Saved.
          </p>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Close
          </button>
          <button className="primary" disabled={!iso}>
            Save Isolation
          </button>
        </div>
      </form>
    </Modal>
  );
}
