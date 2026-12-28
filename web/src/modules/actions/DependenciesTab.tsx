import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useRef, useState } from "react";
import { PackageOpen, RefreshCw, Trash2, Upload } from "lucide-react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, TableWrap } from "../../components/ui";
import { JobDialog } from "../jobs/Executions";
import type { RuntimeSettings } from "./RuntimeFields";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

export type Ecosystem = {
  id: string;
  label: string;
  runtimes: string[];
  syntax: string;
  infers: boolean;
};
type Dep = { name: string; version?: string; from?: string };
type Lock = {
  key: string;
  installer: string;
  files: Record<string, string>;
  packages: Dep[];
  resolvedAt: string;
};
type View = {
  ecosystem: string;
  manifest: { key: string; installer: string; deps: Dep[] } | null;
  lock: Lock | null;
  shared: string[];
  jobId?: string;
  registry?: string;
};
export type Codebase = {
  hash: string;
  size: number;
  unpacked: number;
  files: number;
  top: string[];
  uploadedBy: string;
  uploadedAt: string;
  list?: string[];
};

const comment = (runtime: string) =>
  ["python", "browser", "ruby", "r", "powershell", "ansible"].includes(runtime)
    ? "#"
    : "//";
const size = (n: number) =>
  n < 1024
    ? `${n} B`
    : n < 1 << 20
      ? `${(n / 1024).toFixed(1)} KiB`
      : `${(n / (1 << 20)).toFixed(1)} MiB`;

// DependenciesTab shows what an Action needs installed and how it is
// locked, the workspace modules it imports, and its codebase.
export default function DependenciesTab({
  actionId,
  workspaceId,
  runtime,
  settings,
  script,
  codebase,
  ecosystems,
  container,
  onCodebase,
}: {
  actionId?: string;
  workspaceId?: string;
  runtime: string;
  settings: RuntimeSettings;
  script: string;
  codebase: string;
  ecosystems: Ecosystem[];
  // container is true for runtimes that resolve on a Docker server.
  container: boolean;
  onCodebase: (hash: string) => void;
}) {
  const [view, setView] = useState<View | null>(null),
    [info, setInfo] = useState<Codebase | null>(null),
    [job, setJob] = useState(""),
    [error, setError] = useState(""),
    [uploading, setUploading] = useState(false);
  const file = useRef<HTMLInputElement>(null);
  const request = (extra: object = {}) =>
    api<View>("/action-dependencies", "POST", {
      actionId,
      workspaceId,
      runtime,
      settings,
      script,
      codebase,
      ...extra,
    });
  useEffect(() => {
    const timer = setTimeout(() => {
      request()
        .then((v) => {
          setView(v);
          setError("");
        })
        .catch((e) => setError(message(e)));
    }, 500);
    return () => clearTimeout(timer);
  }, [runtime, script, codebase, settings.environmentId, settings.image]);
  useEffect(() => {
    if (!codebase) return setInfo(null);
    void api<Codebase>("/action-codebases/" + codebase)
      .then(setInfo)
      .catch((e) => setError(message(e)));
  }, [codebase]);
  async function resolve(refresh: boolean) {
    try {
      const v = await request(refresh ? { refresh: true } : { resolve: true });
      setView(v);
      if (v.jobId) setJob(v.jobId);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  async function upload(f: File) {
    setUploading(true);
    try {
      const res = await fetch("/api/action-codebases", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/gzip", "X-WMI-Request": "1" },
        body: f,
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) throw new Error(data.error || "Upload failed");
      onCodebase((data as Codebase).hash);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setUploading(false);
      if (file.current) file.current.value = "";
    }
  }
  const ecosystem = ecosystems.find((e) => e.id === view?.ecosystem);
  const mark = comment(runtime);
  return (
    <section className="dependencies-tab" aria-label="Dependencies">
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            void request().then(setView);
          }}
        />
      )}
      <ErrorBox error={error} />
      {runtime === "sql" ? (
        <p className="muted">SQL Actions run on Core and install nothing.</p>
      ) : !view ? (
        <LoadingPlaceholder label="Reading the script…" kind="detail" />
      ) : !view.ecosystem ? (
        <p className="muted">This runtime has no package manager.</p>
      ) : (
        <>
          <HelpTip doc="actions" className="muted small">
            {ecosystem?.label}.{" "}
            {ecosystem?.infers
              ? "Packages are read from the script's imports; the workspace's default set adds and pins packages. "
              : "Declare packages in a requirements block. "}
            A requirements block replaces both:
          </HelpTip>
          <pre className="dependency-syntax" aria-label="Requirements block">
            {`${mark} requirements:\n${mark} ${ecosystem?.syntax ?? "name@version"}\n${mark} @set-name`}
          </pre>
          {view.registry && (
            <p className="muted small">
              Installs use the private registry {view.registry}.
            </p>
          )}
          {!view.manifest ? (
            <p className="muted">No packages to install.</p>
          ) : (
            <TableWrap>
              <table aria-label="Packages">
                <thead>
                  <tr>
                    <th>Package</th>
                    <th>Version</th>
                    <th>From</th>
                  </tr>
                </thead>
                <tbody>
                  {view.manifest.deps.map((d) => (
                    <tr key={d.name}>
                      <td>
                        <code>{d.name}</code>
                      </td>
                      <td>{d.version || <span className="muted">any</span>}</td>
                      <td>
                        {d.from === "script"
                          ? "Import"
                          : d.from === "declared"
                            ? "Requirements block"
                            : `Set ${d.from}`}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
          {view.manifest && (
            <div className="dependency-lock" aria-label="Lock">
              {view.lock ? (
                <>
                  <p>
                    <Badge tone="good">locked</Badge>{" "}
                    {view.lock.packages.length}{" "}
                    {view.lock.packages.length === 1 ? "package" : "packages"}{" "}
                    pinned, {formatDateTime(view.lock.resolvedAt)}. Runs install
                    exactly these.
                  </p>
                  <details>
                    <summary>Pinned Packages</summary>
                    <ul className="pinned">
                      {view.lock.packages.map((p) => (
                        <li key={p.name}>
                          <code>
                            {p.name} {p.version}
                          </code>
                        </li>
                      ))}
                    </ul>
                  </details>
                  {Object.entries(view.lock.files).map(([name, body]) => (
                    <details key={name}>
                      <summary>{name}</summary>
                      <pre className="lockfile">{body}</pre>
                    </details>
                  ))}
                </>
              ) : (
                <p>
                  <Badge tone="warn">not locked</Badge> Deploying resolves the
                  lock; the first run does otherwise.
                </p>
              )}
              <div className="form-actions">
                <button
                  type="button"
                  disabled={container && !settings.environmentId}
                  onClick={() => void resolve(!!view.lock)}
                >
                  <RefreshCw size={16} />
                  {view.lock ? "Update Lock" : "Resolve Now"}
                </button>
              </div>
              {container && !settings.environmentId && (
                <p className="muted small">
                  Choose the Server first: packages resolve there.
                </p>
              )}
            </div>
          )}
        </>
      )}
      {view && view.shared.length > 0 && (
        <p>
          Imports from this workspace:{" "}
          {view.shared.map((s, i) => (
            <span key={s}>
              <code>{s}</code>
              {i < view.shared.length - 1 ? ", " : ""}
            </span>
          ))}
          . Runs get their deployed scripts next to this one.
        </p>
      )}
      {runtime !== "sql" && (
        <div className="codebase" aria-label="Codebase">
          <h4>Codebase</h4>
          <HelpTip doc="actions" className="muted small">
            A .tar.gz of files unpacked next to the script, for code it imports
            or data it reads. <code>wmi actions push --codebase DIR</code>{" "}
            uploads a directory.
          </HelpTip>
          {info ? (
            <>
              <p>
                <PackageOpen size={16} /> {info.files} files, {size(info.size)}{" "}
                ({size(info.unpacked)} unpacked), uploaded by {info.uploadedBy}
              </p>
              {info.list && (
                <ul className="codebase-files">
                  {info.list.slice(0, 20).map((f) => (
                    <li key={f}>
                      <code>{f}</code>
                    </li>
                  ))}
                  {info.list.length > 20 && (
                    <li className="muted">and {info.files - 20} more</li>
                  )}
                </ul>
              )}
            </>
          ) : (
            <p className="muted">No codebase.</p>
          )}
          <div className="form-actions">
            <input
              ref={file}
              type="file"
              accept=".tar.gz,.tgz,application/gzip"
              aria-label="Codebase archive"
              hidden
              onChange={(e) => {
                const f = e.target.files?.[0];
                if (f) void upload(f);
              }}
            />
            <button
              type="button"
              disabled={uploading}
              onClick={() => file.current?.click()}
            >
              <Upload size={16} />
              {uploading
                ? "Uploading…"
                : codebase
                  ? "Replace Codebase"
                  : "Upload Codebase"}
            </button>
            {codebase && (
              <button type="button" onClick={() => onCodebase("")}>
                <Trash2 size={16} />
                Remove Codebase
              </button>
            )}
          </div>
        </div>
      )}
    </section>
  );
}
