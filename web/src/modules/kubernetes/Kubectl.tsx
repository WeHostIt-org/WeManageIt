// kubectl access: commands in the browser, and a kubeconfig for kubectl on
// the person's own computer. Both go through Core's API proxy and reach the
// cluster as the person.
import { useEffect, useRef, useState, type FormEvent } from "react";
import { Copy, Download, Play, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { Panel, Status } from "../../components/workspace";
import type { ClusterSettings, Me } from "./Access";
import { HelpTip } from "../../components/HelpTip";

type Result = {
  output: string;
  exitCode: number;
  truncated: boolean;
  seconds: number;
};
type Run = {
  id: number;
  command: string;
  input: boolean;
  result?: Result;
  error?: string;
};

export function KubectlTab({
  cluster,
  name,
  me,
  settings,
  direct,
  onAccess,
}: {
  cluster: string;
  name: string;
  me: Me | undefined;
  settings: ClusterSettings | undefined;
  direct: boolean;
  onAccess: () => void;
}) {
  if (!direct)
    return (
      <Panel title="kubectl">
        <p className="muted">
          Clusters connected through an agent are read-only. Connect this
          cluster with credentials to use kubectl.
        </p>
      </Panel>
    );
  if (settings && !settings.bindings)
    return (
      <Panel title="kubectl">
        <p>
          <HelpTip as="span" doc="kubernetes">
            kubectl reaches the cluster as you, so the cluster must know your
            role through role bindings.{" "}
          </HelpTip>
          Role bindings are switched off for {name}.
        </p>
        {me?.admin ? (
          <button className="primary" onClick={onAccess}>
            Set Up Role Bindings in Access
          </button>
        ) : (
          <p className="muted">
            Ask a cluster administrator to switch on role bindings in Access.
          </p>
        )}
      </Panel>
    );
  return (
    <>
      <Shell cluster={cluster} />
      <Kubeconfig cluster={cluster} name={name} />
    </>
  );
}

function Shell({ cluster }: { cluster: string }) {
  const [runs, setRuns] = useState<Run[]>([]),
    [command, setCommand] = useState(""),
    [input, setInput] = useState(""),
    [withInput, setWithInput] = useState(false),
    [busy, setBusy] = useState(false),
    [recall, setRecall] = useState(-1),
    end = useRef<HTMLDivElement>(null),
    field = useRef<HTMLInputElement>(null);
  useEffect(() => {
    end.current?.scrollIntoView({ block: "nearest" });
  }, [runs]);
  const run = async (e: FormEvent) => {
    e.preventDefault();
    const text = command.trim();
    if (!text || busy) return;
    const id = Date.now(),
      sent = withInput ? input : "";
    setRuns((r) => [...r, { id, command: text, input: !!sent }]);
    setBusy(true);
    setRecall(-1);
    setCommand("");
    try {
      const result = await api<Result>(
        `/environments/${cluster}/kubernetes/kubectl`,
        "POST",
        { command: text, input: sent },
      );
      setRuns((r) => r.map((x) => (x.id === id ? { ...x, result } : x)));
    } catch (err) {
      setRuns((r) =>
        r.map((x) => (x.id === id ? { ...x, error: message(err) } : x)),
      );
    } finally {
      setBusy(false);
      field.current?.focus();
    }
  };
  const history = runs.map((r) => r.command);
  const step = (dir: 1 | -1) => {
    if (!history.length) return;
    const next =
      recall === -1
        ? dir === -1
          ? history.length - 1
          : -1
        : Math.min(history.length, Math.max(0, recall + dir));
    if (next === -1 || next >= history.length) {
      setRecall(-1);
      setCommand("");
    } else {
      setRecall(next);
      setCommand(history[next]);
    }
  };
  return (
    <Panel
      title="kubectl"
      meta="Runs as you in the cluster · 2 minute limit"
      action={
        runs.length > 0 && (
          <button onClick={() => setRuns([])} disabled={busy}>
            <Trash2 size={16} />
            Clear
          </button>
        )
      }
      flush
    >
      <div className="kube-shell" aria-live="polite">
        {runs.length === 0 && (
          <p className="kube-shell-hint">
            <HelpTip as="span" doc="kubernetes">
              Try <code>get pods -n default</code> or{" "}
              <code>auth can-i --list</code>.{" "}
            </HelpTip>
            Commands cannot be interactive or follow output. For a manifest,
            pass it as input and use <code>-f -</code>.
          </p>
        )}
        {runs.map((r) => (
          <div className="kube-shell-run" key={r.id}>
            <div className="kube-shell-command">
              <span aria-hidden="true">$</span> kubectl {r.command}
              {r.input && <small> · with input</small>}
            </div>
            {r.error && (
              <p className="inline-error" role="alert">
                {r.error}
              </p>
            )}
            {r.result && (
              <>
                {r.result.output && <pre>{r.result.output}</pre>}
                <div className="kube-shell-exit">
                  <Status tone={r.result.exitCode === 0 ? "good" : "bad"}>
                    {r.result.exitCode === 0
                      ? "Done"
                      : r.result.exitCode === -1
                        ? "Stopped"
                        : `Exit code ${r.result.exitCode}`}
                  </Status>
                  {r.result.truncated && (
                    <span className="muted">Output cut at 1 MiB</span>
                  )}
                </div>
              </>
            )}
            {!r.result && !r.error && (
              <div className="kube-shell-exit muted">Running…</div>
            )}
          </div>
        ))}
        <div ref={end} />
      </div>
      <form className="kube-shell-form" onSubmit={run}>
        <label className="kube-shell-line">
          <span>kubectl</span>
          <input
            ref={field}
            value={command}
            onChange={(e) => setCommand(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "ArrowUp") {
                e.preventDefault();
                step(-1);
              } else if (e.key === "ArrowDown") {
                e.preventDefault();
                step(1);
              }
            }}
            placeholder="get pods -n default"
            aria-label="kubectl command"
            autoComplete="off"
            spellCheck={false}
          />
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={withInput}
            onChange={(e) => setWithInput(e.target.checked)}
          />
          Input for -f -
        </label>
        <button className="primary" disabled={busy || !command.trim()}>
          <Play size={16} />
          {busy ? "Running…" : "Run"}
        </button>
        {withInput && (
          <textarea
            className="mono"
            rows={8}
            value={input}
            onChange={(e) => setInput(e.target.value)}
            placeholder={"apiVersion: v1\nkind: ConfigMap\n…"}
            aria-label="Input"
            spellCheck={false}
          />
        )}
      </form>
    </Panel>
  );
}

function Kubeconfig({ cluster, name }: { cluster: string; name: string }) {
  const [copied, setCopied] = useState(false);
  const context = name.toLowerCase().replace(/[^a-z0-9-]+/g, "-");
  const config = `apiVersion: v1
kind: Config
clusters:
- name: ${context}
  cluster:
    server: ${location.origin}/api/environments/${cluster}/kubernetes/proxy
users:
- name: ${context}-wemanageit
  user:
    token: PASTE_YOUR_WEMANAGEIT_API_KEY
contexts:
- name: ${context}
  context:
    cluster: ${context}
    user: ${context}-wemanageit
current-context: ${context}
`;
  const download = () => {
    const url = URL.createObjectURL(new Blob([config], { type: "text/yaml" }));
    const a = document.createElement("a");
    a.href = url;
    a.download = `${context}.kubeconfig`;
    a.click();
    URL.revokeObjectURL(url);
  };
  return (
    <Panel
      title="kubectl on Your Computer"
      action={
        <>
          <button
            onClick={() =>
              void navigator.clipboard?.writeText(config).then(() => {
                setCopied(true);
                setTimeout(() => setCopied(false), 2000);
              })
            }
          >
            <Copy size={16} />
            {copied ? "Copied" : "Copy"}
          </button>
          <button onClick={download}>
            <Download size={16} />
            Download
          </button>
        </>
      }
    >
      <ol className="kube-steps">
        <li>
          Create an API key under Security, with the role you want kubectl to
          have. Requests run with your role in this cluster, never more.
        </li>
        <li>
          Save this kubeconfig and replace{" "}
          <code>PASTE_YOUR_WEMANAGEIT_API_KEY</code> with the key.
        </li>
        <li>
          Run <code>kubectl --kubeconfig {context}.kubeconfig get pods</code>.
          Writes are checked against this cluster&apos;s rules and policies and
          recorded in the audit trail.
        </li>
      </ol>
      <pre className="kube-config">{config}</pre>
    </Panel>
  );
}
