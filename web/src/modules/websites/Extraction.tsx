import { Suspense, lazy, useEffect, useState, type FormEvent } from "react";
import { FileJson, Sparkles } from "lucide-react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Field } from "../../components/ui";
import type { Site } from "./Sites";
import { languageOf } from "./Code";
import { poll } from "../../lib/poll";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import { differs, SettingScope } from "../../components/SettingsSection";

const DiffView = lazy(() => import("../actions/DiffView"));

type ProposedFile = {
  path: string;
  content: string;
  reason: string;
  new: boolean;
};
type Extraction = {
  id: string;
  commit: string;
  state: "running" | "ready" | "failed" | "applied";
  summary: string;
  files: ProposedFile[];
  sent: string[];
  omitted: string[];
  rejected: { path: string; reason: string }[];
  model: string;
  error: string;
  createdBy: string;
  createdAt: string;
  appliedBy: string;
  appliedAt: string | null;
};
type AISettings = {
  enabled: boolean;
  model: string;
  baseUrl: string;
  hasKey: boolean;
  apiKey?: string;
  clearKey?: boolean;
};

// ExtractionPanel asks Claude to move a site's hardcoded content into
// content files and shows the proposal for an administrator to add to the
// draft, where it is reviewed and published like any other change.
export function ExtractionPanel({
  site,
  onChanges,
}: {
  site: Site;
  onChanges: () => void;
}) {
  const [list, setList] = useState<Extraction[] | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [open, setOpen] = useState("");
  const latest = list?.[0];
  async function load() {
    try {
      setList(
        await api<Extraction[]>(`/websites/sites/${site.id}/extractions`),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [site.id]);
  // A proposal takes minutes; check on it while it is written.
  useEffect(() => {
    if (latest?.state !== "running") return;
    return poll(() => void load(), 3000);
  }, [latest?.id, latest?.state]);
  async function propose() {
    setBusy(true);
    try {
      await api(`/websites/sites/${site.id}/extractions`, "POST");
      setError("");
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function apply(e: Extraction) {
    setBusy(true);
    try {
      await api(`/websites/sites/${site.id}/extractions/${e.id}/apply`, "POST");
      setError("");
      onChanges();
    } catch (err) {
      setError(message(err));
      void load();
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="panel extraction" aria-labelledby="extraction-title">
      <div className="panel-heading">
        <div>
          <h2 id="extraction-title">Content Extraction</h2>
          <HelpTip doc="websites" className="muted small">
            Claude proposes content files in{" "}
            <span className="mono-inline">{site.contentDir}</span>. Nothing
            changes until you add the proposal to the draft.
          </HelpTip>
        </div>
        <button
          disabled={busy || latest?.state === "running"}
          onClick={() => void propose()}
        >
          <Sparkles size={18} />
          {latest ? "Propose Again" : "Propose Content Files"}
        </button>
      </div>
      <ErrorBox error={error} />
      {list && !latest && (
        <p className="muted">
          No proposals yet. Proposals use the Claude API, which an administrator
          turns on under Sites.
        </p>
      )}
      {latest?.state === "running" && (
        <p className="extraction-running" role="status">
          <span className="spinner" aria-hidden="true" />
          {latest.model} is reading{" "}
          {latest.sent.length ? `${latest.sent.length} files` : "the source"}.
          This usually takes a few minutes.
        </p>
      )}
      {latest?.state === "failed" && (
        <div className="error" role="alert">
          {latest.error}
        </div>
      )}
      {latest && (latest.state === "ready" || latest.state === "applied") && (
        <>
          <div className="extraction-meta">
            <Badge tone={latest.state === "applied" ? "good" : undefined}>
              {latest.state === "applied"
                ? `Added by ${latest.appliedBy}`
                : "Ready to review"}
            </Badge>
            <span className="muted small">
              {latest.model} · {latest.commit.slice(0, 7)} · asked by{" "}
              {latest.createdBy} {formatDateTime(latest.createdAt)}
            </span>
          </div>
          <div className="extraction-summary">
            {latest.summary.split(/\n{2,}/).map((p, i) => (
              <p key={i}>{p}</p>
            ))}
          </div>
          <p className="muted small">
            Check that the site still looks the same once it is built: the
            proposal has not been rendered.
          </p>
          <ul className="extraction-files">
            {latest.files.map((f) => (
              <li key={f.path}>
                <div className="extraction-file">
                  <FileJson size={18} aria-hidden="true" />
                  <span>
                    <span className="mono-inline">{f.path}</span>
                    {f.new && <Badge>New</Badge>}
                    <small className="block muted">{f.reason}</small>
                  </span>
                  <button
                    aria-expanded={open === f.path}
                    onClick={() => setOpen(open === f.path ? "" : f.path)}
                  >
                    {open === f.path ? "Hide Changes" : "Show Changes"}
                  </button>
                </div>
                {open === f.path && <ProposedDiff site={site} file={f} />}
              </li>
            ))}
          </ul>
          {latest.rejected.length > 0 && (
            <details className="finding-list">
              <summary>
                {latest.rejected.length} proposed file
                {latest.rejected.length === 1 ? " was" : "s were"} left out
              </summary>
              <ul>
                {latest.rejected.map((r) => (
                  <li key={r.path}>
                    <strong className="mono-inline">{r.path}</strong>
                    <span className="muted"> {r.reason}</span>
                  </li>
                ))}
              </ul>
            </details>
          )}
          <details className="finding-list">
            <summary>
              Read {latest.sent.length} file
              {latest.sent.length === 1 ? "" : "s"}
              {latest.omitted.length > 0 &&
                `; ${latest.omitted.length} left out to keep the request small`}
            </summary>
            <ul>
              {latest.sent.map((p) => (
                <li key={p} className="mono-inline">
                  {p}
                </li>
              ))}
              {latest.omitted.map((p) => (
                <li key={p} className="mono-inline muted">
                  {p} (not read)
                </li>
              ))}
            </ul>
          </details>
          {latest.state === "ready" && latest.files.length > 0 && (
            <div className="form-actions">
              <button
                className="primary"
                disabled={busy}
                onClick={() => void apply(latest)}
              >
                Add to Draft
              </button>
            </div>
          )}
        </>
      )}
    </section>
  );
}

function ProposedDiff({ site, file }: { site: Site; file: ProposedFile }) {
  const [live, setLive] = useState<string | null>(file.new ? "" : null),
    [error, setError] = useState("");
  useEffect(() => {
    if (file.new) return;
    api<{ live: string }>(
      `/websites/sites/${site.id}/code/file?path=${encodeURIComponent(file.path)}`,
    )
      .then((s) => setLive(s.live))
      .catch((e) => setError(message(e)));
  }, [site.id, file.path, file.new]);
  if (error) return <ErrorBox error={error} />;
  if (live === null) return <p className="muted small">Loading…</p>;
  return (
    <div className="extraction-diff">
      <Suspense fallback={<p className="muted small">Loading…</p>}>
        <DiffView
          original={live}
          modified={file.content}
          language={languageOf(file.path)}
          label={`Proposed changes to ${file.path}`}
        />
      </Suspense>
    </div>
  );
}

// AISettingsPanel turns content extraction on and holds the Claude API
// key, which is write-only.
export function AISettingsPanel() {
  const [ai, setAI] = useState<AISettings | null>(null),
    [stored, setStored] = useState<AISettings | null>(null),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(false),
    [busy, setBusy] = useState(false);
  const show = (x: AISettings) => {
    setAI(x);
    setStored(x);
  };
  useEffect(() => {
    api<AISettings>("/websites/settings")
      .then(show)
      .catch((e) => setError(message(e)));
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!ai) return;
    setBusy(true);
    try {
      show(await api<AISettings>("/websites/settings", "PUT", ai));
      setError("");
      setSaved(true);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  if (!ai) return <ErrorBox error={error} />;
  const change = (next: Partial<AISettings>) => {
    setAI({ ...ai, ...next });
    setSaved(false);
  };
  return (
    <section className="panel ai-settings" aria-labelledby="ai-settings">
      <form onSubmit={save}>
        <div className="panel-heading">
          <h2 id="ai-settings">Content Extraction</h2>
          {saved && <span className="muted small">Saved</span>}
        </div>
        <SettingScope scope="instance" changed={differs(ai, stored)} />

        <HelpTip doc="websites" className="muted small">
          Administrators can ask Claude to propose content files for a site.
        </HelpTip>
        <p className="muted small">
          The site's source is sent to the Claude API; images, dependencies and
          build output are not.
        </p>
        <ErrorBox error={error} />
        <label className="check">
          <input
            type="checkbox"
            checked={ai.enabled}
            onChange={(e) => change({ enabled: e.target.checked })}
          />
          Turn on content extraction
        </label>
        <div className="form-grid">
          <Field label="Model">
            <input
              value={ai.model}
              onChange={(e) => change({ model: e.target.value })}
            />
          </Field>
          <Field label="API address">
            <input
              value={ai.baseUrl}
              onChange={(e) => change({ baseUrl: e.target.value })}
            />
          </Field>
          <Field label="Claude API key">
            <input
              type="password"
              autoComplete="off"
              placeholder={ai.hasKey ? "Saved · leave empty to keep" : ""}
              value={ai.apiKey ?? ""}
              onChange={(e) => change({ apiKey: e.target.value })}
            />
          </Field>
        </div>
        {ai.hasKey && (
          <label className="check">
            <input
              type="checkbox"
              checked={!!ai.clearKey}
              onChange={(e) => change({ clearKey: e.target.checked })}
            />
            Remove the saved key
          </label>
        )}
        <div className="form-actions">
          <button className="primary" disabled={busy}>
            Save
          </button>
        </div>
      </form>
    </section>
  );
}
