import { LoadingPlaceholder } from "../../components/Skeleton";
import { PageStar } from "../../components/QuickAccessStar";
import { useEffect, useRef, useState } from "react";
import {
  CheckCircle2,
  Circle,
  ExternalLink,
  LoaderCircle,
  CircleStop,
  XCircle,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, TableWrap } from "../../components/ui";
import { Ago, Status, type Tone } from "../../components/workspace";
import type { Site } from "./Sites";
import type { Draft, SiteContent } from "./Content";
import Compare from "./Compare";
import { formatTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

export type Preview = {
  id: string;
  source: "live" | "draft";
  commit: string;
  draftVersion: number;
  state: "building" | "starting" | "ready" | "failed" | "expired";
  step: string;
  log: string;
  error: string;
  url: string;
  environment: string;
  createdBy: string;
  createdAt: string;
  readyAt: string | null;
  expiresAt: string;
};

export const previewStates: Record<Preview["state"], [string, Tone]> = {
  building: ["Building", "warn"],
  starting: ["Starting", "warn"],
  ready: ["Ready", "good"],
  failed: ["Failed", "bad"],
  expired: ["Stopped", "neutral"],
};

export const previewActive = (p: Preview) =>
  p.state === "building" || p.state === "starting";

// The steps a preview goes through, in the words the server reports.
const steps = [
  ["Fetch the source", ["Queued", "Fetching the source"]],
  ["Build the image", ["Building the image"]],
  ["Start the container", ["Starting the container"]],
  ["Wait for the site to answer", ["Waiting for the site to answer"]],
] as const;

function stepIndex(p: Preview) {
  if (p.state === "ready") return steps.length;
  const i = steps.findIndex(([, names]) =>
    (names as readonly string[]).includes(p.step),
  );
  return i < 0 ? 0 : i;
}

// Steps lists what a preview build has done and is doing. A failed build
// marks the step it stopped at; nothing after it is claimed.
function Steps({ preview, failedAt }: { preview: Preview; failedAt: number }) {
  const current = preview.state === "failed" ? failedAt : stepIndex(preview);
  return (
    <ol className="pv-steps">
      {steps.map(([label], i) => {
        const done = i < current;
        const now = i === current && previewActive(preview);
        const failed = preview.state === "failed" && i === current;
        const Icon = failed
          ? XCircle
          : done
            ? CheckCircle2
            : now
              ? LoaderCircle
              : Circle;
        return (
          <li
            key={label}
            className={
              failed ? "failed" : done ? "done" : now ? "current" : undefined
            }
            aria-current={now ? "step" : undefined}
          >
            <Icon size={16} aria-hidden="true" className={now ? "spin" : ""} />
            <span>{label}</span>
            <span className="sr-only">
              {failed
                ? " (failed)"
                : done
                  ? " (done)"
                  : now
                    ? " (in progress)"
                    : " (not started)"}
            </span>
          </li>
        );
      })}
    </ol>
  );
}

// failedStep infers where a failed build stopped from its log, so the
// steps never show work as done that did not happen.
function failedStep(p: Preview) {
  if (p.log.includes("The site answered")) return 3;
  if (p.log.includes("Could not start the preview")) return 2;
  if (
    p.error.startsWith("The site did not answer") ||
    p.log.includes("stopped before the site answered")
  )
    return 3;
  if (p.log.includes("Building ") || p.error.startsWith("The build failed"))
    return 1;
  return 0;
}

function Lane({
  title,
  source,
  preview,
  primary,
  stale,
  busy,
  disabled,
  disabledReason,
  onBuild,
  onStop,
}: {
  title: string;
  source: Preview["source"];
  preview?: Preview;
  primary: boolean;
  stale: boolean;
  busy: boolean;
  disabled: boolean;
  disabledReason: string;
  onBuild: () => void;
  onStop: (p: Preview) => void;
}) {
  const active = preview && previewActive(preview);
  const ready = preview?.state === "ready";
  const [label, tone] = preview
    ? previewStates[preview.state]
    : (["Not built", "neutral"] as [string, Tone]);
  const id = "pv-" + source;
  return (
    <section className="rpanel pv-lane" aria-labelledby={id}>
      <header>
        <h2 id={id}>{title}</h2>
        <div className="rpanel-aside">
          <Status tone={tone}>{label}</Status>
        </div>
      </header>
      <div className="rpanel-body">
        {preview && preview.state !== "expired" ? (
          <>
            <p className="pv-meta">
              {source === "draft"
                ? `Draft version ${preview.draftVersion} on `
                : "Commit "}
              <code>{preview.commit.slice(0, 7)}</code>
              {preview.environment && <> · built on {preview.environment}</>}
              {" · started by "}
              {preview.createdBy} <Ago at={preview.createdAt} />
            </p>
            {ready ? (
              <div className="pv-ready">
                <a
                  className="pv-url mono-inline"
                  title={preview.url}
                  href={preview.url}
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  {preview.url.replace(/^https?:\/\//, "").replace(/\/$/, "")}
                </a>
                <p className="muted small">
                  Runs until{" "}
                  <time dateTime={preview.expiresAt}>
                    {formatTime(preview.expiresAt, {
                      hour: "numeric",
                      minute: "2-digit",
                    })}
                  </time>{" "}
                  (<Ago at={preview.expiresAt} />
                  ). The live site is not touched.
                </p>
              </div>
            ) : (
              <Steps preview={preview} failedAt={failedStep(preview)} />
            )}
            {preview.state === "failed" && (
              <p className="error" role="alert">
                {preview.error}
              </p>
            )}
            {stale && ready && (
              <p className="notice">
                The draft changed after this preview was built. Build it again
                to see the latest changes.
              </p>
            )}
            {preview.log && (
              <details
                className="pv-log"
                open={active || preview.state === "failed"}
              >
                <summary>
                  {active ? "Build Output, Live" : "What the Build Did"}
                </summary>
                <pre
                  className="release-log"
                  aria-live={active ? "polite" : "off"}
                >
                  {preview.log}
                </pre>
              </details>
            )}
          </>
        ) : (
          <HelpTip doc="websites" className="muted pv-empty">
            {source === "draft"
              ? "Build the draft to see your unpublished changes."
              : "Build what is live now to compare against the draft."}
          </HelpTip>
        )}
        <div className="button-row pv-actions">
          {ready && (
            <a
              className={primary ? "button primary" : "button"}
              href={preview!.url}
              target="_blank"
              rel="noopener noreferrer"
            >
              <ExternalLink size={18} aria-hidden="true" />
              Open preview
            </a>
          )}
          {!active && (!ready || stale) && (
            <button
              className={primary && !ready ? "primary" : undefined}
              disabled={busy || disabled}
              onClick={onBuild}
            >
              {preview && preview.state !== "expired"
                ? "Build Again"
                : `Build ${source} Preview`}
            </button>
          )}
          {(ready || active) && (
            <button onClick={() => onStop(preview!)}>
              <CircleStop size={16} aria-hidden="true" />
              Stop
            </button>
          )}
          {disabled && !active && (
            <span className="muted small">{disabledReason}</span>
          )}
        </div>
      </div>
    </section>
  );
}

// PreviewPage builds the live site and the draft from the site's own
// source on a server's agent and opens them at their own preview address.
export default function PreviewPage({
  site,
  onContent,
}: {
  site: Site;
  onContent?: (file: string) => void;
}) {
  const [previews, setPreviews] = useState<Preview[] | null>(null),
    [draftVersion, setDraftVersion] = useState(0),
    [draftDoc, setDraftDoc] = useState<Draft | null>(null),
    [content, setContent] = useState<SiteContent | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const timer = useRef<number>(undefined);
  async function load() {
    try {
      const list = await api<Preview[]>(`/websites/sites/${site.id}/previews`);
      setPreviews(list);
      window.clearTimeout(timer.current);
      if (list.some(previewActive))
        timer.current = window.setTimeout(load, 1500);
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    api<Draft>(`/websites/sites/${site.id}/draft`)
      .then((d) => {
        setDraftDoc(d);
        setDraftVersion(d.version);
      })
      // -1: the draft could not be read; building is still offered and
      // the server says whether there is a draft.
      .catch(() => setDraftVersion(-1));
    api<SiteContent>(`/websites/sites/${site.id}/content`)
      .then(setContent)
      .catch(() => setContent(null));
    return () => window.clearTimeout(timer.current);
  }, [site.id]);
  async function build(source: Preview["source"]) {
    setBusy(true);
    setError("");
    try {
      await api(`/websites/sites/${site.id}/previews`, "POST", { source });
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function stop(p: Preview) {
    setError("");
    try {
      await api(`/websites/sites/${site.id}/previews/${p.id}`, "DELETE");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  const latest = (source: Preview["source"]) =>
    previews?.find((p) => p.source === source);
  const draft = latest("draft"),
    live = latest("live");
  const earlier = (previews ?? []).filter((p) => p !== draft && p !== live);
  return (
    <>
      <div className="section-title">
        <div>
          <div className="title-with-star">
            <h1>Preview</h1>
            <PageStar />
          </div>
          <HelpTip doc="websites">
            Previews are built from the site's source, with no production
            settings or secrets, and stop by themselves.
          </HelpTip>
        </div>
      </div>
      <ErrorBox error={error} />
      {previews === null && !error && <LoadingPlaceholder label="Loading…" />}
      {previews && (
        <div className="pv-lanes">
          <Lane
            title="Draft"
            source="draft"
            preview={draft}
            primary
            stale={Boolean(
              draft && draftVersion > 0 && draft.draftVersion !== draftVersion,
            )}
            busy={busy}
            disabled={draftVersion === 0}
            disabledReason="There is no draft yet. Change something in Content first."
            onBuild={() => void build("draft")}
            onStop={(p) => void stop(p)}
          />
          <Lane
            title="Live"
            source="live"
            preview={live}
            primary={false}
            stale={false}
            busy={busy}
            disabled={false}
            disabledReason=""
            onBuild={() => void build("live")}
            onStop={(p) => void stop(p)}
          />
        </div>
      )}
      {previews && previews.filter((p) => p.state === "ready").length >= 2 && (
        <Compare
          key={previews
            .filter((p) => p.state === "ready")
            .map((p) => p.id)
            .join()}
          previews={previews}
          draft={draftDoc}
          content={content}
          onContent={onContent}
        />
      )}
      {previews && earlier.length > 0 && (
        <section className="rpanel pv-history" aria-labelledby="pv-history">
          <header>
            <h2 id="pv-history">Earlier Previews</h2>
          </header>
          <TableWrap className="rpanel-body flush">
            <table>
              <thead>
                <tr>
                  <th scope="col">Preview</th>
                  <th scope="col">Started By</th>
                  <th scope="col">When</th>
                  <th scope="col">State</th>
                </tr>
              </thead>
              <tbody>
                {earlier.map((p) => {
                  const [label, tone] = previewStates[p.state];
                  return (
                    <tr key={p.id}>
                      <th scope="row">
                        {p.source === "draft"
                          ? `Draft version ${p.draftVersion}`
                          : "Live"}
                        <small className="block muted mono-inline">
                          {p.commit.slice(0, 7)}
                        </small>
                      </th>
                      <td>{p.createdBy}</td>
                      <td>
                        <Ago at={p.createdAt} />
                      </td>
                      <td>
                        <Status tone={tone}>{label}</Status>
                        {p.state === "failed" && (
                          <small className="block muted">{p.error}</small>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        </section>
      )}
    </>
  );
}
