import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  lazy,
  Suspense,
  useState,
  useEffect,
  type ComponentProps,
  type FormEvent,
  type ReactNode,
} from "react";
import { ArrowDown, ArrowUp, Copy, Plus, Trash2 } from "lucide-react";
import { Field, ErrorBox, Modal } from "../../components/ui";
import { reduceMotion } from "../../components/workspace";
import {
  api,
  message,
  type Stack,
  type StackConfiguration,
  type StackGitSource,
} from "../../lib/api";
import { useLive } from "../../lib/live";
import { ReferenceButton, TestReference } from "../connections/SecretReference";
import { appendReference } from "../connections/references";
import { cleanCommands } from "./commands";
import { StackCommands } from "./StackCommands";
import { HelpTip } from "../../components/HelpTip";
import { BindingDeliveries } from "./BindingDeliveries";
import { keptDeliveries } from "./deliveries";
const EnvEditor = lazy(() => import("./EnvEditor"));
// EnvFile is the .env box, in the script editor.
function EnvFile(props: ComponentProps<typeof EnvEditor>) {
  return (
    <Suspense
      fallback={
        <div className="stack-env-editor">
          <div className="code-editor-host loading">Loading editor…</div>
        </div>
      }
    >
      <EnvEditor {...props} />
    </Suspense>
  );
}
export const emptyConfiguration = (): StackConfiguration => ({
  source: "editor",
  files: [],
  hostFiles: [],
  envFile: "",
  bindings: {},
  arguments: {},
  ignoredServices: [],
});
export const emptyGit = (): StackGitSource => ({
  repositoryId: "",
  branch: "",
  commit: "",
  runDirectory: "",
  filePaths: ["compose.yaml"],
  reclone: false,
});
export const normalizeConfiguration = (
  c?: Partial<StackConfiguration>,
): StackConfiguration => ({
  ...c,
  source: c?.source || "editor",
  files: c?.files || [],
  hostFiles: c?.hostFiles || [],
  envFile: c?.envFile || "",
  bindings: c?.bindings || {},
  arguments: c?.arguments || {},
  ignoredServices: c?.ignoredServices || [],
  links: c?.links || [],
  additionalEnvFiles: c?.additionalEnvFiles || [],
});
// cleanConfiguration trims list entries and drops settings the source does
// not use, as the server expects.
export function cleanConfiguration(c: StackConfiguration): StackConfiguration {
  const trimmed = (list: string[]) => list.map((s) => s.trim()).filter(Boolean);
  const out: StackConfiguration = {
    ...c,
    ...keptDeliveries(c),
    hostFiles: trimmed(c.hostFiles),
    ignoredServices: trimmed(c.ignoredServices),
    arguments: Object.fromEntries(
      Object.entries(c.arguments).map(([key, args]) => [key, trimmed(args)]),
    ),
    links: (c.links || [])
      .map((l) => ({ label: l.label.trim(), url: l.url.trim() }))
      .filter((l) => l.url),
  };
  if (c.source === "git") {
    out.git = {
      ...(c.git || emptyGit()),
      branch: (c.git?.branch || "").trim(),
      commit: (c.git?.commit || "").trim(),
      runDirectory: (c.git?.runDirectory || "")
        .trim()
        .replace(/^\.?\/+|\/+$/g, ""),
      filePaths: trimmed(c.git?.filePaths || []),
    };
    out.envFilePath = (c.envFilePath || "").trim();
    out.workingDirectory = (c.workingDirectory || "")
      .trim()
      .replace(/\/+$/, "");
    out.additionalEnvFiles = (c.additionalEnvFiles || [])
      .map((f) => ({ ...f, path: f.path.trim() }))
      .filter((f) => f.path);
  } else {
    delete out.git;
    delete out.envFilePath;
    delete out.additionalEnvFiles;
    delete out.webhook;
    if (c.source === "host") {
      out.workingDirectory = (c.workingDirectory || "")
        .trim()
        .replace(/\/+$/, "");
      out.hostEnvFiles = trimmed(c.hostEnvFiles || []);
      const commands = cleanCommands(c.commands);
      if (commands) out.commands = commands;
      else delete out.commands;
    } else {
      delete out.workingDirectory;
      out.preBuild = false;
    }
  }
  if (c.source !== "host") {
    delete out.hostEnvFiles;
    delete out.commands;
  }
  return out;
}

export type Repository = { id: string; name: string; branch: string };

// SettingRow is one setting: its title and description, then its controls.
function SettingRow({
  id,
  title,
  description,
  keep,
  children,
}: {
  id: string;
  title: string;
  description: ReactNode;
  keep?: boolean;
  children: ReactNode;
}) {
  return (
    <div className="stack-setting" id={id}>
      <div className="stack-setting-text">
        <h4>{title}</h4>
        <HelpTip doc="stacks" keep={keep}>
          {description}
        </HelpTip>
      </div>
      <div className="stack-setting-control">{children}</div>
    </div>
  );
}

function Check({
  label,
  checked,
  onChange,
}: {
  label: string;
  checked: boolean;
  onChange: (v: boolean) => void;
}) {
  return (
    <label className="git-check">
      <input
        type="checkbox"
        checked={checked}
        onChange={(e) => onChange(e.target.checked)}
      />
      {label}
    </label>
  );
}

function OverrideFiles({
  value,
  onChange,
}: {
  value: StackConfiguration;
  onChange: (c: StackConfiguration) => void;
}) {
  function move(i: number, d: number) {
    const files = [...value.files];
    [files[i], files[i + d]] = [files[i + d], files[i]];
    onChange({ ...value, files });
  }
  return (
    <>
      <div className="stack-subheading">
        <h3>Override Files</h3>
        <button
          type="button"
          disabled={value.files.length >= 7}
          onClick={() =>
            onChange({
              ...value,
              files: [
                ...value.files,
                {
                  name: `override-${value.files.length + 1}.yaml`,
                  content: "services: {}\n",
                },
              ],
            })
          }
        >
          <Plus size={15} />
          Add File
        </button>
      </div>
      <HelpTip doc="stacks" className="muted small">
        Files merge after compose.yaml in the order below.
      </HelpTip>
      {value.files.map((file, i) => (
        <div className="stack-override" key={i}>
          <div className="stack-file-heading">
            <Field label={`Override ${i + 1} filename`}>
              <input
                value={file.name}
                onChange={(e) =>
                  onChange({
                    ...value,
                    files: value.files.map((f, n) =>
                      n === i ? { ...f, name: e.target.value } : f,
                    ),
                  })
                }
              />
            </Field>
            <div className="stack-file-tools">
              <button
                type="button"
                aria-label={`Move override ${i + 1} up`}
                disabled={i === 0}
                onClick={() => move(i, -1)}
              >
                <ArrowUp size={15} />
              </button>
              <button
                type="button"
                aria-label={`Move override ${i + 1} down`}
                disabled={i === value.files.length - 1}
                onClick={() => move(i, 1)}
              >
                <ArrowDown size={15} />
              </button>
              <button
                type="button"
                aria-label={`Remove override ${i + 1}`}
                onClick={() =>
                  onChange({
                    ...value,
                    files: value.files.filter((_, n) => n !== i),
                  })
                }
              >
                <Trash2 size={15} />
              </button>
            </div>
          </div>
          <textarea
            className="code-editor stack-override-editor"
            aria-label={`Override ${i + 1} YAML`}
            value={file.content}
            onChange={(e) =>
              onChange({
                ...value,
                files: value.files.map((f, n) =>
                  n === i ? { ...f, content: e.target.value } : f,
                ),
              })
            }
          />
        </div>
      ))}
    </>
  );
}

// ImageUpdates turns automatic image updates on or off for a saved Stack.
function ImageUpdates({ stack }: { stack: Stack }) {
  type Policy = {
    id: string;
    kind: string;
    target: string;
    excluded: string[];
    fullStack: boolean;
  };
  const [policy, setPolicy] = useState<Policy | null>(null),
    [checks, setChecks] = useState<{
      enabled: boolean;
      intervalMinutes: number;
    } | null>(null),
    [on, setOn] = useState(false),
    [fullStack, setFullStack] = useState(false),
    [excluded, setExcluded] = useState(""),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(""),
    [busy, setBusy] = useState(false);
  async function load() {
    const o = await api<{
      settings: { enabled: boolean; intervalMinutes: number };
      policies: Policy[];
    }>("/image-updates");
    const p =
      o.policies.find((p) => p.kind === "stack" && p.target === stack.id) ??
      null;
    setChecks(o.settings);
    setPolicy(p);
    setOn(!!p);
    setFullStack(!!p?.fullStack);
    setExcluded((p?.excluded || []).join(", "));
  }
  useEffect(() => {
    void load().catch((e) => setError(message(e)));
  }, [stack.id]);
  async function save() {
    setBusy(true);
    setError("");
    setSaved("");
    try {
      if (on)
        await api("/image-updates/policies", "PUT", {
          kind: "stack",
          target: stack.id,
          excluded: excluded
            .split(",")
            .map((s) => s.trim())
            .filter(Boolean),
          fullStack,
        });
      else if (policy)
        await api(`/image-updates/policies/${policy.id}`, "DELETE");
      await load();
      setSaved(
        on ? "Automatic updates saved." : "Automatic updates turned off.",
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="stack-setting-panel">
      <ErrorBox error={error} />
      <p className="muted small">
        {checks
          ? checks.enabled
            ? `Image update checks run every ${checks.intervalMinutes} minutes.`
            : "Image update checks are off. Turn them on under Image Updates."
          : "Loading image update checks…"}
      </p>
      <Check
        label="Auto update: redeploy when images update"
        checked={on}
        onChange={setOn}
      />
      {on && (
        <>
          <Check
            label="Full stack: redeploy every service, not only those with new images"
            checked={fullStack}
            onChange={setFullStack}
          />
          <Field
            label="Ignore services during auto update"
            hint="Comma-separated service names that keep their images."
          >
            <input
              value={excluded}
              onChange={(e) => setExcluded(e.target.value)}
            />
          </Field>
        </>
      )}
      <div className="button-row">
        <Button
          busyLabel="Saving…"
          type="button"
          disabled={busy}
          onClick={() => save()}
        >
          Save Image Updates
        </Button>
        {saved && (
          <span className="muted small" role="status">
            {saved}
          </span>
        )}
      </div>
    </div>
  );
}

// GitPolling polls a Git Stack's branch for new commits.
function GitPolling({ stack, pinned }: { stack: Stack; pinned: boolean }) {
  type Automation = {
    targetKind: string;
    targetId: string;
    enabled: boolean;
    pollMinutes: number;
    autoApply: boolean;
    version: number;
    status: string;
    message: string;
  };
  const [current, setCurrent] = useState<Automation | null>(null),
    [poll, setPoll] = useState(false),
    [minutes, setMinutes] = useState(5),
    [deploy, setDeploy] = useState(false),
    [saved, setSaved] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function load() {
    const list = await api<Automation[]>("/gitops/automations");
    const a =
      list.find((a) => a.targetKind === "stack" && a.targetId === stack.id) ??
      null;
    setCurrent(a);
    setPoll(!!a?.enabled && (a?.pollMinutes || 0) > 0);
    setMinutes(a?.pollMinutes || 5);
    setDeploy(!!a?.autoApply);
  }
  useEffect(() => {
    void load().catch((e) => setError(message(e)));
  }, [stack.id]);
  async function save() {
    setBusy(true);
    setError("");
    try {
      if (poll)
        await api(`/gitops/automations/stack/${stack.id}`, "PUT", {
          enabled: true,
          pollMinutes: minutes,
          reconcileMinutes: 0,
          autoApply: deploy,
          gitOnly: false,
          windows: [],
          timezone: "UTC",
          version: current?.version || 0,
        });
      else if (current)
        await api(`/gitops/automations/stack/${stack.id}`, "DELETE", {
          version: current.version,
        });
      await load();
      setSaved(poll ? "Polling saved." : "Polling turned off.");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (pinned)
    return (
      <p className="muted small">
        This Stack is pinned to a commit, so polling would never find changes.
      </p>
    );
  return (
    <div className="stack-setting-panel">
      <ErrorBox error={error} />
      <Check
        label="Poll the branch for new commits"
        checked={poll}
        onChange={setPoll}
      />
      {poll && (
        <>
          <Field label="Poll every (minutes)">
            <input
              type="number"
              min={1}
              max={1440}
              value={minutes}
              onChange={(e) => setMinutes(Number(e.target.value))}
            />
          </Field>
          <Check
            label="Deploy new commits automatically"
            checked={deploy}
            onChange={setDeploy}
          />
        </>
      )}
      {current?.message && (
        <p className="muted small" role="status">
          {current.message}
        </p>
      )}
      <div className="button-row">
        <Button
          busyLabel="Saving…"
          type="button"
          disabled={busy}
          onClick={() => save()}
        >
          Save Polling
        </Button>
        {saved && (
          <span className="muted small" role="status">
            {saved}
          </span>
        )}
      </div>
    </div>
  );
}

// WebhookSecret sets a saved Git Stack's webhook secret and shows its
// addresses.
function WebhookSecret({
  stack,
  onChanged,
}: {
  stack: Stack;
  onChanged: () => void;
}) {
  const [custom, setCustom] = useState(""),
    [shown, setShown] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const origin = window.location.origin;
  async function set(secret?: string) {
    setBusy(true);
    setError("");
    setShown("");
    try {
      const r = await api<{ secret?: string }>(
        `/stacks/${stack.id}/webhook/secret`,
        "POST",
        secret ? { secret } : {},
      );
      setShown(r.secret || "");
      setCustom("");
      onChanged();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="stack-setting-panel">
      <ErrorBox error={error} />
      {["deploy", "refresh"].map((action) => {
        const address = `${origin}/hooks/stack/${stack.id}/${action}`;
        return (
          <div className="stack-webhook-url" key={action}>
            <span>{action === "deploy" ? "Deploy" : "Refresh"}</span>
            <code>{address}</code>
            <button
              type="button"
              className="icon-button"
              aria-label={`Copy the ${action} webhook address`}
              onClick={() => void navigator.clipboard?.writeText(address)}
            >
              <Copy size={15} />
            </button>
          </div>
        );
      })}
      <p className="muted small">
        {stack.webhookSecret
          ? "A secret is set. Setting another replaces it; update it at the Git provider too."
          : "Set a secret before the Git provider can call these addresses."}
      </p>
      {shown && (
        <p className="notice" role="status">
          Secret, shown once: <code>{shown}</code>
        </p>
      )}
      <div className="button-row">
        <button type="button" disabled={busy} onClick={() => void set()}>
          {stack.webhookSecret ? "Generate New Secret" : "Generate Secret"}
        </button>
      </div>
      <Field
        label="Custom secret"
        keepHint
        hint="24 to 256 characters. It is not shown again."
      >
        <input
          type="password"
          autoComplete="off"
          value={custom}
          onChange={(e) => setCustom(e.target.value)}
        />
      </Field>
      <div className="button-row">
        <button
          type="button"
          disabled={busy || custom.length < 24}
          onClick={() => void set(custom)}
        >
          Use Custom Secret
        </button>
      </div>
    </div>
  );
}

const general = [
  ["stack-server", "Server"],
  ["stack-source", "Source"],
  ["stack-files", "Compose Files"],
  ["stack-environment", "Environment"],
  ["stack-updates", "Image Updates"],
  ["stack-polling", "Git Polling"],
  ["stack-links", "Links"],
  ["stack-webhooks", "Webhooks"],
] as const;
const advanced = [
  ["stack-project", "Project Name"],
  ["stack-workdir", "Working Directory"],
  ["stack-arguments", "Extra Args"],
  ["stack-health", "Ignore Services"],
  ["stack-registry", "Image Registry"],
  ["stack-steps", "Deploy Steps"],
] as const;

// WorkingDirectory edits an adopted Git Stack's working directory and
// offers the one its containers run from.
function WorkingDirectory({
  value,
  onChange,
  stack,
}: {
  value: string;
  onChange: (v: string) => void;
  stack?: Stack;
}) {
  const [running, setRunning] = useState("");
  useEffect(() => {
    if (!stack) return;
    void api<{
      services: { containers: { Labels: Record<string, string> }[] }[];
    }>(`/stacks/${stack.id}/services`)
      .then((r) =>
        setRunning(
          r.services
            .flatMap((s) => s.containers)
            .map((c) => c.Labels["com.docker.compose.project.working_dir"])
            .find(Boolean) ?? "",
        ),
      )
      .catch(() => setRunning(""));
  }, [stack?.id]);
  return (
    <>
      <Field
        label="Working directory"
        keepHint
        hint="An absolute path on the Server. The agent must allow it with WMI_STACK_DIRS."
      >
        <input
          value={value}
          spellCheck={false}
          placeholder="/etc/komodo/stacks/blog"
          onChange={(e) => onChange(e.target.value)}
        />
      </Field>
      {running &&
        running !== value &&
        !running.includes("/wemanageit-agent/projects/") && (
          <p className="notice">
            Its containers run from <code>{running}</code>.{" "}
            <button type="button" onClick={() => onChange(running)}>
              Use This Directory
            </button>
          </p>
        )}
    </>
  );
}

// StackSettings lays a Stack's settings out in General and Advanced
// sections with an index; server holds the name and Server fields, editor
// the Compose editor for editor Stacks.
export function StackSettings({
  value,
  onChange,
  disabled,
  server,
  editor,
  project,
  stack,
  repositories,
  onReload,
  onRelocate,
  blocked,
}: {
  value: StackConfiguration;
  onChange: (c: StackConfiguration) => void;
  disabled: boolean;
  server: ReactNode;
  editor: ReactNode;
  project: ReactNode;
  stack?: Stack;
  repositories: Repository[];
  onReload: () => void;
  // onRelocate opens Relocate Stack, where it applies.
  onRelocate?: () => void;
  // blocked says why the Stack's Server cannot be used now.
  blocked?: string;
}) {
  const [bindingText, setBindingText] = useState(
    Object.entries(value.bindings)
      .map(([k, v]) => `${k}=${v}`)
      .join("\n"),
  );
  const git = value.source === "git";
  const g = value.git || emptyGit();
  const setGit = (next: Partial<StackGitSource>) =>
    onChange({ ...value, git: { ...g, ...next } });
  const repository = repositories.find((r) => r.id === g.repositoryId);
  const hidden = new Set<string>([
    ...(stack ? [] : ["stack-updates", "stack-polling"]),
    ...(git ? [] : ["stack-polling", "stack-webhooks", "stack-workdir"]),
  ]);
  const jump = (id: string) =>
    document.getElementById(id)?.scrollIntoView({
      behavior: reduceMotion() ? "auto" : "smooth",
      block: "start",
    });
  const index = (
    title: string,
    items: readonly (readonly [string, string])[],
  ) => (
    <>
      <strong>{title}</strong>
      {items
        .filter(([id]) => !hidden.has(id))
        .map(([id, label]) => (
          <button type="button" key={id} onClick={() => jump(id)}>
            {label}
          </button>
        ))}
    </>
  );
  const links = value.links || [];
  const envFiles = value.additionalEnvFiles || [];
  return (
    <div className="stack-settings-layout">
      <div className="stack-settings-grid">
        <nav className="stack-settings-index" aria-label="Stack settings">
          {index("General", general)}
          {index("Advanced", advanced)}
        </nav>
        <fieldset className="stack-configuration" disabled={disabled}>
          <section className="stack-card" aria-labelledby="stack-general-title">
            <h3 id="stack-general-title">General</h3>
            <SettingRow
              id="stack-server"
              title="Server"
              keep
              description="It cannot change once saved; Move takes a Stack to another Server."
            >
              {server}
            </SettingRow>
            <SettingRow
              id="stack-source"
              title="Source"
              description="Where the Compose files come from: edited here, files on the Server, or a Git repository."
            >
              <Field label="Compose source">
                <select
                  value={value.source}
                  onChange={(e) =>
                    onChange({
                      ...value,
                      source: e.target.value,
                      files: [],
                      hostFiles: [],
                      git:
                        e.target.value === "git"
                          ? value.git || emptyGit()
                          : undefined,
                    })
                  }
                >
                  <option value="editor">Editor / uploaded files</option>
                  <option value="host">Files on the host</option>
                  <option value="git">Git repository</option>
                </select>
              </Field>
              {git && (
                <>
                  <Field
                    helpDoc="stacks"
                    label="Repository"
                    hint="A repository saved under Git. Its account's credentials fetch it; they never leave Core."
                  >
                    <select
                      value={g.repositoryId}
                      onChange={(e) => setGit({ repositoryId: e.target.value })}
                    >
                      <option value="">Choose a repository</option>
                      {repositories.map((r) => (
                        <option key={r.id} value={r.id}>
                          {r.name}
                        </option>
                      ))}
                    </select>
                  </Field>
                  <div className="form-grid">
                    <Field
                      helpDoc="stacks"
                      label="Branch"
                      hint={`Empty follows the repository's branch${repository ? ` (${repository.branch})` : ""}.`}
                    >
                      <input
                        value={g.branch}
                        spellCheck={false}
                        placeholder={repository?.branch || "main"}
                        onChange={(e) => setGit({ branch: e.target.value })}
                      />
                    </Field>
                    <Field
                      label="Commit"
                      keepHint
                      hint="A full 40-character SHA pins the Stack to it."
                    >
                      <input
                        value={g.commit}
                        spellCheck={false}
                        maxLength={40}
                        onChange={(e) => setGit({ commit: e.target.value })}
                      />
                    </Field>
                  </div>
                  <Check
                    label="Reclone: remove the project directory and write the commit's files again on every deploy"
                    checked={g.reclone}
                    onChange={(reclone) => setGit({ reclone })}
                  />
                  {stack?.gitCommit && (
                    <p className="muted small">
                      Deployed at <code>{stack.gitCommit.slice(0, 12)}</code>
                      {stack.gitLatest &&
                        stack.gitLatest !== stack.gitCommit && (
                          <>
                            ; latest fetched{" "}
                            <code>{stack.gitLatest.slice(0, 12)}</code>
                          </>
                        )}
                      .
                    </p>
                  )}
                </>
              )}
            </SettingRow>
            <SettingRow
              id="stack-files"
              title="Compose Files"
              description={
                git
                  ? "Compose runs in the run directory, so relative paths resolve. Files stay on the Server between deploys."
                  : value.source === "host"
                    ? "Files on the Server, merged in order. The first file's directory is the project directory."
                    : "compose.yaml and its override files, merged in order."
              }
            >
              {git ? (
                <>
                  <Field
                    helpDoc="stacks"
                    label="Run directory"
                    hint="A directory in the repository; empty is its root."
                  >
                    <input
                      value={g.runDirectory}
                      spellCheck={false}
                      placeholder="deploy"
                      onChange={(e) => setGit({ runDirectory: e.target.value })}
                    />
                  </Field>
                  <Field
                    label="File paths"
                    keepHint
                    hint="One Compose file per line, relative to the run directory (up to 8)."
                  >
                    <textarea
                      rows={3}
                      className="stack-code"
                      value={g.filePaths.join("\n")}
                      onChange={(e) =>
                        setGit({ filePaths: e.target.value.split("\n") })
                      }
                      placeholder={"compose.yaml\ncompose.production.yaml"}
                    />
                  </Field>
                </>
              ) : value.source === "host" ? (
                <>
                  <Field
                    label="Host Compose files"
                    keepHint
                    hint="One absolute Linux path per line, in merge order."
                  >
                    <textarea
                      rows={3}
                      value={value.hostFiles.join("\n")}
                      onChange={(e) =>
                        onChange({
                          ...value,
                          hostFiles: e.target.value.split("\n"),
                        })
                      }
                      placeholder={
                        "/opt/my-app/compose.yaml\n/opt/my-app/compose.production.yaml"
                      }
                    />
                  </Field>
                  <Field
                    helpDoc="stacks"
                    label="Host env files"
                    hint="Optional. One absolute path per line, such as the project's .env, passed with --env-file before the environment below. A missing file is skipped."
                  >
                    <textarea
                      rows={2}
                      value={(value.hostEnvFiles ?? []).join("\n")}
                      onChange={(e) =>
                        onChange({
                          ...value,
                          hostEnvFiles: e.target.value.split("\n"),
                        })
                      }
                      placeholder="/opt/my-app/.env"
                    />
                  </Field>
                </>
              ) : (
                <>
                  {editor}
                  <OverrideFiles value={value} onChange={onChange} />
                </>
              )}
            </SettingRow>
            <SettingRow
              id="stack-environment"
              title="Environment"
              description={
                git
                  ? "Written to the env file path in the run directory before each deploy, and passed with --env-file after any additional env files."
                  : "Compose interpolation values, encrypted in storage."
              }
            >
              <Field
                label="Stack .env contents"
                keepHint
                hint="One KEY=value per line. Compose and Docker control variables are reserved."
              >
                <EnvFile
                  label="Stack .env contents"
                  value={value.envFile}
                  disabled={disabled}
                  onChange={(envFile) => onChange({ ...value, envFile })}
                />
              </Field>
              <div className="sr-field">
                <ReferenceButton
                  label="Insert OpenBao Reference"
                  onPick={(ref) =>
                    onChange({
                      ...value,
                      envFile: appendReference(value.envFile, ref),
                    })
                  }
                />
                <HelpTip as="small" doc="stacks" className="muted">
                  A KEY=bao://… line is read from OpenBao at each deploy and
                  never stored with the Stack.
                </HelpTip>
              </div>
              {git && (
                <>
                  <Field
                    label="Env file path"
                    keepHint
                    hint="Relative to the run directory; .env when empty. A repository file at this path is replaced."
                  >
                    <input
                      value={value.envFilePath || ""}
                      spellCheck={false}
                      placeholder=".env"
                      onChange={(e) =>
                        onChange({ ...value, envFilePath: e.target.value })
                      }
                    />
                  </Field>
                  <div className="stack-subheading">
                    <h4>Additional Env Files</h4>
                    <button
                      type="button"
                      disabled={envFiles.length >= 8}
                      onClick={() =>
                        onChange({
                          ...value,
                          additionalEnvFiles: [
                            ...envFiles,
                            { path: "", track: true },
                          ],
                        })
                      }
                    >
                      <Plus size={15} />
                      Add Env File
                    </button>
                  </div>
                  <HelpTip doc="stacks" className="muted small">
                    Repository files passed with --env-file, in order, before
                    the environment above.
                  </HelpTip>
                  {envFiles.map((f, i) => (
                    <div className="stack-env-file" key={i}>
                      <Field label={`Env file ${i + 1}`}>
                        <input
                          value={f.path}
                          spellCheck={false}
                          placeholder="config/app.env"
                          onChange={(e) =>
                            onChange({
                              ...value,
                              additionalEnvFiles: envFiles.map((x, n) =>
                                n === i ? { ...x, path: e.target.value } : x,
                              ),
                            })
                          }
                        />
                      </Field>
                      <Check
                        label="Track"
                        checked={f.track}
                        onChange={(track) =>
                          onChange({
                            ...value,
                            additionalEnvFiles: envFiles.map((x, n) =>
                              n === i ? { ...x, track } : x,
                            ),
                          })
                        }
                      />
                      <button
                        type="button"
                        className="icon-button"
                        aria-label={`Remove env file ${i + 1}`}
                        onClick={() =>
                          onChange({
                            ...value,
                            additionalEnvFiles: envFiles.filter(
                              (_, n) => n !== i,
                            ),
                          })
                        }
                      >
                        <Trash2 size={15} />
                      </button>
                    </div>
                  ))}
                </>
              )}
              <Field
                label="Shared value bindings"
                keepHint
                hint="One ENV_NAME=SHARED_NAME per line. Use ${ENV_NAME} in Compose YAML."
              >
                <textarea
                  rows={3}
                  className="stack-code"
                  value={bindingText}
                  onChange={(e) => {
                    setBindingText(e.target.value);
                    const bindings: Record<string, string> = {};
                    for (const line of e.target.value
                      .split("\n")
                      .filter((v) => v.trim())) {
                      const index = line.indexOf("=");
                      bindings[
                        index < 0 ? line.trim() : line.slice(0, index).trim()
                      ] = index < 0 ? "" : line.slice(index + 1).trim();
                    }
                    onChange({ ...value, bindings });
                  }}
                  placeholder="DATABASE_PASSWORD=PRODUCTION_DB_PASSWORD"
                />
              </Field>
              <BindingDeliveries value={value} onChange={onChange} />
            </SettingRow>
            {stack && (
              <SettingRow
                id="stack-updates"
                title="Image Updates"
                description="Redeploy this Stack when its images have new versions. Saved separately from the Stack."
              >
                <ImageUpdates stack={stack} />
              </SettingRow>
            )}
            {stack && git && (
              <SettingRow
                id="stack-polling"
                title="Git Polling"
                description="Check the branch for new commits, and deploy them or show that one is available. Saved separately from the Stack."
              >
                <GitPolling
                  stack={stack}
                  pinned={!!stack.configuration.git?.commit}
                />
              </SettingRow>
            )}
            <SettingRow
              id="stack-links"
              title="Links"
              description="Addresses shown on the Stack's page, such as the application it serves."
            >
              {links.map((l, i) => (
                <div className="stack-link-row" key={i}>
                  <Field label={`Link ${i + 1} label`}>
                    <input
                      value={l.label}
                      maxLength={80}
                      onChange={(e) =>
                        onChange({
                          ...value,
                          links: links.map((x, n) =>
                            n === i ? { ...x, label: e.target.value } : x,
                          ),
                        })
                      }
                    />
                  </Field>
                  <Field label={`Link ${i + 1} address`}>
                    <input
                      value={l.url}
                      type="url"
                      placeholder="https://app.example.org"
                      onChange={(e) =>
                        onChange({
                          ...value,
                          links: links.map((x, n) =>
                            n === i ? { ...x, url: e.target.value } : x,
                          ),
                        })
                      }
                    />
                  </Field>
                  <button
                    type="button"
                    className="icon-button"
                    aria-label={`Remove link ${i + 1}`}
                    onClick={() =>
                      onChange({
                        ...value,
                        links: links.filter((_, n) => n !== i),
                      })
                    }
                  >
                    <Trash2 size={15} />
                  </button>
                </div>
              ))}
              <button
                type="button"
                disabled={links.length >= 16}
                onClick={() =>
                  onChange({
                    ...value,
                    links: [...links, { label: "", url: "" }],
                  })
                }
              >
                <Plus size={15} />
                Add Link
              </button>
            </SettingRow>
            {git && (
              <SettingRow
                id="stack-webhooks"
                title="Webhooks"
                description="Let the Git provider deploy this Stack on a push to its branch."
              >
                <Check
                  label="Webhook enabled"
                  checked={!!value.webhook?.enabled}
                  onChange={(enabled) =>
                    onChange({
                      ...value,
                      webhook: {
                        auth: "",
                        forceDeploy: false,
                        ...value.webhook,
                        enabled,
                      },
                    })
                  }
                />
                <Field label="Authentication">
                  <select
                    value={value.webhook?.auth || ""}
                    onChange={(e) =>
                      onChange({
                        ...value,
                        webhook: {
                          enabled: false,
                          forceDeploy: false,
                          ...value.webhook,
                          auth: e.target.value,
                        },
                      })
                    }
                  >
                    <option value="">As the repository's provider</option>
                    <option value="github">GitHub (signature)</option>
                    <option value="gitlab">GitLab (token)</option>
                  </select>
                </Field>
                <Check
                  label="Force deploy: deploy pushes of the commit already deployed"
                  checked={!!value.webhook?.forceDeploy}
                  onChange={(forceDeploy) =>
                    onChange({
                      ...value,
                      webhook: {
                        enabled: false,
                        auth: "",
                        ...value.webhook,
                        forceDeploy,
                      },
                    })
                  }
                />
                {stack && stack.configuration.source === "git" ? (
                  <WebhookSecret stack={stack} onChanged={onReload} />
                ) : (
                  <p className="muted small">
                    Save the Git Stack to see its webhook addresses and set a
                    secret.
                  </p>
                )}
              </SettingRow>
            )}
          </section>
          <section
            className="stack-card"
            aria-labelledby="stack-advanced-title"
          >
            <h3 id="stack-advanced-title">Advanced</h3>
            <SettingRow
              id="stack-project"
              title="Project Name"
              keep
              description="The Stack's name. It cannot change once saved."
            >
              {project}
            </SettingRow>
            {(git || value.source === "host") && (
              <SettingRow
                id="stack-workdir"
                title="Working Directory"
                description={
                  git
                    ? "For a Stack adopted from another tool: the directory its containers already run from. Deploys write the repository's files there and keep files it does not track. Empty uses the projects directory."
                    : "For a project taken over in place, the directory its containers already run from. Compose runs there, so relative paths keep working. Empty uses the first file's directory."
                }
              >
                <WorkingDirectory
                  value={value.workingDirectory || ""}
                  onChange={(workingDirectory) =>
                    onChange({ ...value, workingDirectory })
                  }
                  stack={stack}
                />
                {onRelocate && (
                  <>
                    <button
                      type="button"
                      disabled={!!blocked}
                      aria-describedby={blocked ? "workdir-blocked" : undefined}
                      onClick={onRelocate}
                    >
                      Relocate…
                    </button>
                    {blocked && <small id="workdir-blocked">{blocked}</small>}
                  </>
                )}
              </SettingRow>
            )}
            {value.source === "host" && (
              <SettingRow
                id="stack-commands"
                title="Commands"
                description={
                  <HelpTip as="span" doc="stacks">
                    Each action uses Compose, or the project&apos;s own script
                    in the working directory, such as mailcow&apos;s update.sh.
                    Only instance administrators may change them.
                  </HelpTip>
                }
              >
                <StackCommands
                  value={value}
                  onChange={onChange}
                  stack={stack}
                />
              </SettingRow>
            )}
            <SettingRow
              id="stack-arguments"
              title="Extra Args"
              keep
              description={
                <>
                  One option per line.
                  <HelpTip
                    as="span"
                    doc="stacks"
                  >{` Global: --profile=name, --parallel=4, --compatibility. Deploy: --pull=always, --force-recreate, --no-recreate, --no-deps, --wait, --wait-timeout=120, --no-build, --quiet-pull, --always-recreate-deps, --renew-anon-volumes${value.source === "editor" ? "" : ", --build"}. Deploy, stop and down accept --timeout=30; down accepts --remove-orphans.`}</HelpTip>
                </>
              }
            >
              {["global", "deploy", "stop", "down"].map((action) => (
                <Field
                  key={action}
                  label={`${action[0].toUpperCase() + action.slice(1)} arguments`}
                >
                  <textarea
                    rows={2}
                    className="stack-code"
                    value={(value.arguments[action] || []).join("\n")}
                    onChange={(e) =>
                      onChange({
                        ...value,
                        arguments: {
                          ...value.arguments,
                          [action]: e.target.value.split("\n"),
                        },
                      })
                    }
                  />
                </Field>
              ))}
            </SettingRow>
            <SettingRow
              id="stack-health"
              title="Ignore Services"
              description="Services left out of the Stack's health, such as one-off jobs. They remain visible and manageable."
            >
              <Field
                label="Ignore services in health"
                hint="Comma-separated service names."
              >
                <input
                  value={value.ignoredServices.join(",")}
                  onChange={(e) =>
                    onChange({
                      ...value,
                      ignoredServices: e.target.value.split(","),
                    })
                  }
                />
              </Field>
            </SettingRow>
            <SettingRow
              id="stack-registry"
              title="Image Registry"
              description="Pulls and builds log in with the registry credentials saved for this Stack's Server under Registries."
            >
              <p className="muted small">
                No setting here: add or change credentials under Registries.
              </p>
            </SettingRow>
            <SettingRow
              id="stack-steps"
              title="Deploy Steps"
              description="Compose commands a deploy runs before up, in this order."
            >
              <Check
                label="Pre pull images: compose pull before up"
                checked={!!value.prePull}
                onChange={(prePull) => onChange({ ...value, prePull })}
              />
              {value.source !== "editor" && (
                <Check
                  label="Pre build images: compose build before up"
                  checked={!!value.preBuild}
                  onChange={(preBuild) => onChange({ ...value, preBuild })}
                />
              )}
              <Check
                label="Destroy before deploy: compose down before up (whole-Stack deploys only)"
                checked={!!value.destroyBeforeDeploy}
                onChange={(destroyBeforeDeploy) =>
                  onChange({ ...value, destroyBeforeDeploy })
                }
              />
            </SettingRow>
          </section>
        </fieldset>
      </div>
    </div>
  );
}
type SharedValue = {
  name: string;
  value?: string;
  secret: boolean;
  // reference values are bao:// references, read from OpenBao each time
  // they are used; the reference itself is shown.
  reference?: boolean;
  version: number;
};
type ValueType = "secret" | "variable" | "reference";
const typeOf = (v?: SharedValue): ValueType =>
  v?.reference ? "reference" : (v?.secret ?? true) ? "secret" : "variable";
export function SharedValues({ close }: { close?: () => void }) {
  const [items, setItems] = useState<SharedValue[]>([]),
    [loaded, setLoaded] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const [name, setName] = useState(""),
    [value, setValue] = useState(""),
    [type, setType] = useState<ValueType>("secret"),
    [stored, setStored] = useState<ValueType>("secret"),
    [version, setVersion] = useState(0),
    [remove, setRemove] = useState<SharedValue | null>(null);
  const secret = type !== "variable";
  async function load() {
    setItems(await api<SharedValue[]>("/shared-values"));
    setLoaded(true);
  }
  useEffect(() => {
    void load().catch((e) => setError(message(e)));
  }, []);
  useLive(["api:/shared-values"], () =>
    load().catch((e) => setError(message(e))),
  );
  function edit(v?: SharedValue) {
    setName(v?.name || "");
    setValue(v?.value || "");
    setType(typeOf(v));
    setStored(typeOf(v));
    setVersion(v?.version || 0);
    setError("");
  }
  async function save(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api(`/shared-values/${encodeURIComponent(name)}`, "PUT", {
        // A blank secret keeps the stored one, unless the type changes.
        value:
          version && type === "secret" && stored === "secret" && value === ""
            ? undefined
            : value,
        secret,
        reference: type === "reference",
        version,
      });
      await load();
      edit();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function deleteValue() {
    if (!remove) return;
    setBusy(true);
    try {
      await api(`/shared-values/${encodeURIComponent(remove.name)}`, "DELETE", {
        version: remove.version,
      });
      setRemove(null);
      await load();
      if (name === remove.name) edit();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const content = (
    <>
      <ErrorBox error={error} />
      <HelpTip doc="stacks">
        Values for container environments, Compose interpolation and builds.
        Changes affect future submissions only.
      </HelpTip>
      {!loaded ? (
        <LoadingPlaceholder label="Loading values…" />
      ) : items.length === 0 ? (
        <p>No shared values yet.</p>
      ) : (
        <div className="stack-value-list">
          {items.map((v) => (
            <div key={v.name}>
              <div>
                <strong>{v.name}</strong>
                <p>
                  {v.reference ? (
                    <>
                      OpenBao reference · <code>{v.value}</code>
                    </>
                  ) : v.secret ? (
                    "Secret · value hidden"
                  ) : (
                    v.value
                  )}
                </p>
              </div>
              <button
                disabled={busy}
                aria-label={`Edit ${v.name}`}
                onClick={() => edit(v)}
              >
                Edit
              </button>
              <button
                disabled={busy}
                aria-label={`Delete ${v.name}`}
                onClick={() => setRemove(v)}
              >
                Delete
              </button>
            </div>
          ))}
        </div>
      )}
      {remove && (
        <div className="notice">
          <p>
            Delete {remove.name}? Future runs referencing it will fail until the
            binding is replaced.
          </p>
          <button
            disabled={busy}
            className="danger"
            onClick={() => void deleteValue()}
          >
            Confirm Delete Value
          </button>
          <button onClick={() => setRemove(null)}>Keep Value</button>
        </div>
      )}
      <form onSubmit={save}>
        <h3>{version ? "Update Value" : "New Shared Value"}</h3>
        <Field label="Shared value name">
          <input
            required
            disabled={!!version || busy}
            value={name}
            onChange={(e) => setName(e.target.value)}
            pattern="[A-Za-z_][A-Za-z0-9_]*"
            maxLength={128}
          />
        </Field>
        <Field label="Value type">
          <select
            value={type}
            onChange={(e) => {
              const next = e.target.value as ValueType;
              // A reference is shown and a secret is not, so switching
              // between them starts from an empty value.
              if (next === "reference" || type === "reference") setValue("");
              setType(next);
            }}
          >
            <option value="secret">Secret (hidden after saving)</option>
            <option value="variable">
              Variable (visible to administrators)
            </option>
            <option value="reference">
              Reference (read from a secret backend when used)
            </option>
          </select>
        </Field>
        {type === "reference" ? (
          <Field
            label="Reference"
            hint="bao://<mount>/<path>#<key> in the default backend, azurekv://<backend>/<name> or awssm://<backend>/<name>#<field>."
          >
            <div className="sr-field">
              <input
                required
                spellCheck={false}
                placeholder="bao://secret/web/db#password"
                pattern="\s*(bao|azurekv|awssm)://.+"
                value={value}
                onChange={(e) => setValue(e.target.value)}
              />
              <ReferenceButton value={value} onPick={setValue} />
              <TestReference reference={value} />
            </div>
          </Field>
        ) : (
          <Field
            helpDoc="stacks"
            label="Shared value"
            hint={
              version && type === "secret" && stored === "secret"
                ? "Leave blank to retain the stored secret."
                : undefined
            }
          >
            <textarea
              rows={3}
              maxLength={16384}
              value={value}
              onChange={(e) => setValue(e.target.value)}
              autoComplete="off"
            />
          </Field>
        )}
        <div className="form-actions">
          {version > 0 && (
            <button type="button" onClick={() => edit()}>
              New Value
            </button>
          )}
          <button className="primary" disabled={busy}>
            {busy ? "Saving…" : "Save Shared Value"}
          </button>
        </div>
      </form>
    </>
  );
  return close ? (
    <Modal wide title="Shared Variables and Secrets" onClose={close}>
      {content}
    </Modal>
  ) : (
    <section className="shared-configuration">{content}</section>
  );
}
