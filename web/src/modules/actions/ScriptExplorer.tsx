import { useMemo, useState } from "react";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  ChevronDown,
  ChevronRight,
  CircleAlert,
  CircleCheck,
  CircleDashed,
  CircleX,
  Folder,
  FolderOpen,
  Import,
  Plus,
  Search,
} from "lucide-react";

export type ExplorerScript = {
  id: string;
  name: string;
  description: string;
  runtime: string;
  folderId: string | null;
  lastRun: { state: string } | null;
};
export type ExplorerFolder = { id: string; name: string };
/** ListedState is how far reading the list got. */
export type ListedState = "loading" | "failed" | "ready";

// Short language marks for the file list, by runtime.
const marks: Record<string, string> = {
  deno: "TS",
  bun: "TS",
  node: "TS",
  python: "PY",
  browser: "PY",
  go: "GO",
  rust: "RS",
  php: "PHP",
  csharp: "C#",
  java: "JV",
  ruby: "RB",
  r: "R",
  bash: "SH",
  sh: "SH",
  perl: "PL",
  lua: "LUA",
  powershell: "PS",
  nushell: "NU",
  ssh: "SSH",
  sql: "SQL",
  duckdb: "SQL",
  ansible: "YML",
  container: "IMG",
};
export const languageMark = (runtime: string) =>
  marks[runtime || "deno"] ?? runtime.slice(0, 3).toUpperCase();

function RunState({ state }: { state?: string }) {
  if (!state) return null;
  const [Icon, label, tone] =
    state === "succeeded"
      ? [CircleCheck, "Last run succeeded", "good"]
      : state === "failed"
        ? [CircleX, "Last run failed", "bad"]
        : state === "running" || state === "pending"
          ? [CircleDashed, "Running", "warn"]
          : [CircleAlert, "Last run " + state, "neutral"];
  return (
    <span className={"explorer-run " + tone} title={label}>
      <Icon size={14} aria-hidden />
      <span className="sr-only">{label}</span>
    </span>
  );
}

const storageKey = "wmi.scripts.closedFolders";
function readClosed(): string[] {
  try {
    const v = JSON.parse(localStorage.getItem(storageKey) ?? "[]");
    return Array.isArray(v) ? v : [];
  } catch {
    return [];
  }
}

// ScriptExplorer lists a workspace's scripts by folder, like a file tree.
export default function ScriptExplorer({
  scripts,
  folders,
  selected,
  listed = "ready",
  onRetry,
  onOpen,
  onNew,
  onImport,
}: {
  scripts: ExplorerScript[];
  folders: ExplorerFolder[] | null;
  selected?: string;
  onOpen: (id: string) => void;
  /** listed says whether scripts is an answer yet; onRetry reads again. */
  listed?: ListedState;
  onRetry?: () => void;
  /** onNew and onImport are left out where the page offers them itself. */
  onNew?: () => void;
  onImport?: () => void;
}) {
  const [query, setQuery] = useState(""),
    [closed, setClosed] = useState<string[]>(readClosed);
  function toggle(key: string) {
    const next = closed.includes(key)
      ? closed.filter((k) => k !== key)
      : [...closed, key];
    setClosed(next);
    try {
      localStorage.setItem(storageKey, JSON.stringify(next));
    } catch {
      /* Remembering open folders is a convenience. */
    }
  }
  const groups = useMemo(() => {
    const q = query.trim().toLowerCase();
    const visible = scripts
      .filter(
        (s) =>
          !q ||
          s.name.toLowerCase().includes(q) ||
          s.description.toLowerCase().includes(q),
      )
      .sort((a, b) => a.name.localeCompare(b.name));
    if (!folders) return [{ key: "", name: "", scripts: visible }];
    const out = [...folders]
      .sort((a, b) => a.name.localeCompare(b.name))
      .map((f) => ({
        key: f.id,
        name: f.name,
        scripts: visible.filter((s) => s.folderId === f.id),
      }))
      .filter((g) => g.scripts.length > 0 || !q);
    const loose = visible.filter(
      (s) => !s.folderId || !folders.some((f) => f.id === s.folderId),
    );
    return [...out, { key: "", name: "", scripts: loose }];
  }, [scripts, folders, query]);
  const item = (s: ExplorerScript) => (
    <li key={s.id}>
      <button
        type="button"
        className={"explorer-item" + (selected === s.id ? " active" : "")}
        aria-current={selected === s.id ? "true" : undefined}
        title={s.description || undefined}
        onClick={() => onOpen(s.id)}
      >
        <span className="explorer-mark" aria-hidden>
          {languageMark(s.runtime)}
        </span>
        <span className="explorer-name">{s.name}</span>
        <RunState state={s.lastRun?.state} />
      </button>
    </li>
  );
  return (
    <div className="studio-explorer" role="navigation" aria-label="Scripts">
      <div className="explorer-head">
        <h2>Scripts</h2>
        <span className="explorer-count">
          {listed === "ready"
            ? scripts.length
            : listed === "failed"
              ? "Unknown"
              : "…"}
        </span>
        {onImport && (
          <button
            type="button"
            className="icon-button"
            aria-label="Import from Windmill"
            title="Import from Windmill"
            onClick={onImport}
          >
            <Import size={17} />
          </button>
        )}
        {onNew && (
          <button
            type="button"
            className="icon-button"
            aria-label="New script"
            title="New script"
            onClick={onNew}
          >
            <Plus size={18} />
          </button>
        )}
      </div>
      <label className="explorer-search">
        <Search size={15} aria-hidden />
        <span className="sr-only">Filter scripts</span>
        <input
          type="search"
          placeholder="Filter scripts"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
      </label>
      <div className="explorer-tree">
        {scripts.length === 0 ? (
          listed === "loading" ? (
            <LoadingPlaceholder label="Loading scripts…" rows={3} columns={1} />
          ) : listed === "failed" ? (
            <div className="explorer-empty">
              <p>The scripts could not be loaded.</p>
              <button type="button" onClick={onRetry}>
                Retry
              </button>
            </div>
          ) : (
            <p className="explorer-empty">No scripts in this workspace yet.</p>
          )
        ) : groups.every((g) => g.scripts.length === 0) ? (
          <p className="explorer-empty">No scripts match “{query}”.</p>
        ) : (
          <ul>
            {groups.map((g) =>
              g.key ? (
                <li key={g.key} className="explorer-folder">
                  <button
                    type="button"
                    className="explorer-folder-toggle"
                    aria-expanded={!closed.includes(g.key) || !!query}
                    onClick={() => toggle(g.key)}
                  >
                    {!closed.includes(g.key) || query ? (
                      <ChevronDown size={14} aria-hidden />
                    ) : (
                      <ChevronRight size={14} aria-hidden />
                    )}
                    {!closed.includes(g.key) || query ? (
                      <FolderOpen size={15} aria-hidden />
                    ) : (
                      <Folder size={15} aria-hidden />
                    )}
                    <span className="explorer-name">{g.name}</span>
                    <span className="explorer-count">{g.scripts.length}</span>
                  </button>
                  {(!closed.includes(g.key) || !!query) &&
                    (g.scripts.length ? (
                      <ul>{g.scripts.map(item)}</ul>
                    ) : (
                      <p className="explorer-hint">Empty folder</p>
                    ))}
                </li>
              ) : (
                g.scripts.map(item)
              ),
            )}
          </ul>
        )}
      </div>
    </div>
  );
}
