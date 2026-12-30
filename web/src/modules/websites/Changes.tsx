import { Enlargeable } from "../../components/DiagramViewer";
import { Button } from "../../components/Button";
import { PageStar } from "../../components/QuickAccessStar";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useMemo, useRef, useState } from "react";
import { CheckCircle2, GitCommitHorizontal, XCircle } from "lucide-react";
import { api, message } from "../../lib/api";
import { Badge, Empty, ErrorBox, Field } from "../../components/ui";
import type { Site } from "./Sites";
import { imageSource, sizeLabel } from "./Assets";
import {
  getAt,
  type Change,
  type Draft,
  type FieldSchema,
  type SiteContent,
} from "./Content";
import { HelpTip } from "../../components/HelpTip";

export type ReviewState = "editing" | "review" | "approved" | "publishing";
export type ReviewedDraft = Draft & {
  reviewState: ReviewState;
  requestedBy: string;
  approvedBy: string;
  reviewNote: string;
};
export type Release = {
  id: string;
  state:
    | "publishing"
    | "committed"
    | "waiting"
    | "deploying"
    | "live"
    | "replaced"
    | "failed";
  commit: string;
  message: string;
  author: string;
  approvedBy: string;
  changes: Change[];
  error: string;
  log: string;
  image: string;
  digest: string;
  deployedAt: string | null;
  createdAt: string;
  updatedAt: string;
};

// describe names a change by its field labels and record titles, such as
// Games › ARK: Survival Evolved › Name.
export function describe(
  schema: FieldSchema | undefined,
  value: unknown,
  pointer: string,
): string {
  const parts = pointer
    .split("/")
    .slice(1)
    .map((t) => t.replaceAll("~1", "/").replaceAll("~0", "~"));
  const out: string[] = [];
  let field = schema,
    cur = value,
    path = "";
  for (const t of parts) {
    path += "/" + t.replaceAll("~", "~0").replaceAll("/", "~1");
    if (field?.type === "list") {
      const record = getAt(value, path) as Record<string, unknown> | undefined;
      const title = field.title && record?.[field.title];
      out.push(
        typeof title === "string" && title
          ? title
          : t === "-"
            ? "New " + (field.item?.label ?? "item").toLowerCase()
            : `${field.item?.label ?? "Item"} ${Number(t) + 1}`,
      );
      field = field.item;
    } else {
      const next = field?.fields?.find((f) => f.key === t);
      out.push(next?.label ?? t);
      field = next;
    }
    cur = (cur as Record<string, unknown>)?.[t];
  }
  return out.join(" › ") || "Whole file";
}

export const show = (v: unknown) =>
  v === null || v === undefined
    ? "empty"
    : typeof v === "string"
      ? v || "empty"
      : JSON.stringify(v, null, 1);

const opLabels = {
  set: "Changed",
  insert: "Added",
  remove: "Removed",
  image: "Image",
  code: "File",
};

export function ChangeList({
  changes,
  content,
  values,
}: {
  changes: Change[];
  content: SiteContent | null;
  values?: Record<string, unknown>;
}) {
  const whole = (op: string) => changes.filter((c) => c.op === op);
  const files = [
    ...new Set(
      changes
        .filter((c) => c.op !== "image" && c.op !== "code")
        .map((c) => c.path),
    ),
  ];
  return (
    <>
      {(
        [
          ["image", "Images"],
          ["code", "Files"],
        ] as const
      ).map(
        ([op, title]) =>
          whole(op).length > 0 && (
            <div className="change-file" key={op}>
              <h3>{title}</h3>
              <ul>
                {whole(op).map((c) => (
                  <li key={c.path}>
                    <div className="change-head">
                      <strong className="mono-inline">{c.path}</strong>
                      <span className="tag-changed">
                        {c.before === null
                          ? "Added"
                          : op === "image"
                            ? "Replaced"
                            : "Changed"}
                      </span>
                    </div>
                  </li>
                ))}
              </ul>
            </div>
          ),
      )}
      {files.map((path) => {
        const file = content?.files.find((f) => f.path === path);
        return (
          <div className="change-file" key={path}>
            <h3>
              {file?.label ?? path} <code className="muted">{path}</code>
            </h3>
            <ul>
              {changes
                .filter((c) => c.path === path)
                .map((c, i) => (
                  <li key={i}>
                    <div className="change-head">
                      <strong>
                        {describe(
                          file?.schema,
                          values?.[path] ?? file?.value,
                          c.pointer,
                        )}
                      </strong>
                      <span className="tag-changed">{opLabels[c.op]}</span>
                    </div>
                    <div className="change-diff">
                      {c.op !== "insert" && (
                        <div className="was">
                          <span className="sr-only">Before: </span>
                          {show(c.before)}
                        </div>
                      )}
                      {c.op !== "remove" && (
                        <div className="now">
                          <span className="sr-only">After: </span>
                          {show(c.after)}
                        </div>
                      )}
                    </div>
                  </li>
                ))}
            </ul>
          </div>
        );
      })}
    </>
  );
}

// Changes reviews the draft field by field and publishes it as one commit.
export default function Changes({
  site,
  onEdit,
  onReleases,
  onCode,
}: {
  site: Site;
  onEdit: () => void;
  onReleases: () => void;
  onCode?: () => void;
}) {
  const [content, setContent] = useState<SiteContent | null>(null),
    [draft, setDraft] = useState<ReviewedDraft | null>(null),
    [release, setRelease] = useState<Release | null>(null),
    [note, setNote] = useState(""),
    [commitMessage, setCommitMessage] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const poll = useRef<number>(undefined);
  const publisher = site.role !== "editor";
  async function load() {
    try {
      const [c, d, r] = await Promise.all([
        api<SiteContent>(`/websites/sites/${site.id}/content`),
        api<ReviewedDraft>(`/websites/sites/${site.id}/draft`),
        api<Release[]>(`/websites/sites/${site.id}/releases`),
      ]);
      setContent(c);
      setDraft(d);
      const running = r.find((x) => x.state === "publishing");
      if (running) watch(running.id);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    return () => window.clearTimeout(poll.current);
  }, [site.id]);
  function watch(id: string) {
    window.clearTimeout(poll.current);
    const tick = async () => {
      try {
        const list = await api<Release[]>(
          `/websites/sites/${site.id}/releases`,
        );
        const r = list.find((x) => x.id === id) ?? null;
        setRelease(r);
        if (
          r?.state === "publishing" ||
          r?.state === "waiting" ||
          r?.state === "deploying"
        )
          poll.current = window.setTimeout(tick, 1000);
        else
          setDraft(
            await api<ReviewedDraft>(`/websites/sites/${site.id}/draft`),
          );
      } catch (e) {
        setError(message(e));
      }
    };
    void tick();
  }
  const values = useMemo(() => {
    const out: Record<string, unknown> = {};
    for (const f of draft?.files ?? []) out[f.path] = f.value;
    return out;
  }, [draft]);
  const changes = draft?.changes ?? [];
  const images = draft?.assets ?? [];
  const code = draft?.code ?? [];
  const total = changes.length + images.length + code.length;
  const suggested = useMemo(() => {
    if (!content || !changes.length) return "";
    const names = [
      ...new Set(
        changes.map((c) => {
          const f = content.files.find((x) => x.path === c.path);
          return describe(f?.schema, values[c.path] ?? f?.value, c.pointer)
            .split(" › ")
            .slice(0, 2)
            .join(" › ");
        }),
      ),
    ];
    return names.length <= 3
      ? "Update " + names.join(", ")
      : `Update ${names.length} items of website content`;
  }, [content, changes, values]);
  async function act(path: string, body: unknown) {
    setBusy(true);
    try {
      const result = await api<ReviewedDraft | { release: string }>(
        path,
        "POST",
        body,
      );
      if ("release" in result) {
        setDraft(await api<ReviewedDraft>(`/websites/sites/${site.id}/draft`));
        watch(result.release);
      } else setDraft(result);
      setNote("");
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const review = (action: string) =>
    act(`/websites/sites/${site.id}/draft/review`, {
      version: draft!.version,
      action,
      note,
    });
  const publish = () =>
    act(`/websites/sites/${site.id}/publish`, {
      version: draft!.version,
      message: commitMessage.trim() || suggested,
    });

  const header = (
    <div className="section-title">
      <div>
        <div className="title-with-star">
          <h1>Changes</h1>
          <PageStar />
        </div>
        <HelpTip doc="websites">
          Review the draft field by field. Publishing makes one commit to{" "}
          <code>{content?.branch ?? site.branch ?? "the site's branch"}</code>.
        </HelpTip>
      </div>
    </div>
  );
  if (!draft || !content)
    return (
      <>
        {header}
        <ErrorBox error={error} />
        {!error && (
          <LoadingPlaceholder label="Reading the draft…" kind="detail" />
        )}
      </>
    );
  const state = draft.reviewState;
  return (
    <>
      {header}
      <ErrorBox error={error} />
      {release && <ReleaseResult release={release} onReleases={onReleases} />}
      {total === 0 ? (
        !release && (
          <Empty
            title="No Changes in the Draft"
            action={<button onClick={onEdit}>Edit Content</button>}
          >
            <HelpTip as="span" doc="websites">
              Changes made in Content wait here for review.
            </HelpTip>
          </Empty>
        )
      ) : (
        <div className="changes-layout">
          <section className="panel" aria-labelledby="draft-changes">
            <div className="panel-heading">
              <h2 id="draft-changes">
                {total} Change{total === 1 ? "" : "s"}
              </h2>
              <button onClick={onEdit}>Edit in Content</button>
            </div>
            {images.length > 0 && (
              <div className="change-file">
                <h3>Images</h3>
                <ul>
                  {images.map((a) => (
                    <li key={a.path}>
                      <div className="change-head">
                        <strong className="mono-inline">{a.path}</strong>
                        <span className="tag-changed">
                          {a.new ? "Added" : "Replaced"}
                        </span>
                      </div>
                      <div className="change-images">
                        {!a.new && (
                          <figure>
                            <Enlargeable
                              src={imageSource(site, a.path)}
                              alt=""
                              name={`${a.path}, live`}
                              width={176}
                              height={110}
                            />
                            <figcaption>Live</figcaption>
                          </figure>
                        )}
                        <figure>
                          <Enlargeable
                            src={imageSource(site, a.path, true, a.sha256)}
                            alt=""
                            name={`${a.path}, draft`}
                            width={176}
                            height={110}
                          />
                          <figcaption>Draft · {sizeLabel(a.size)}</figcaption>
                        </figure>
                      </div>
                    </li>
                  ))}
                </ul>
              </div>
            )}
            {code.length > 0 && (
              <div className="change-file">
                <h3>Files</h3>
                <ul>
                  {code.map((a) => (
                    <li key={a.path}>
                      <div className="change-head">
                        <strong className="mono-inline">{a.path}</strong>
                        <span className="tag-changed">
                          {a.new ? "Added" : "Changed"}
                        </span>
                      </div>
                      <p className="muted small">
                        Changed in Code · {sizeLabel(a.size)}
                        {onCode && (
                          <>
                            {" · "}
                            <button
                              className="text-button"
                              onClick={() => onCode()}
                            >
                              Compare in Code
                            </button>
                          </>
                        )}
                      </p>
                    </li>
                  ))}
                </ul>
              </div>
            )}
            <ChangeList changes={changes} content={content} values={values} />
          </section>
          <aside className="panel publish-panel" aria-labelledby="publish">
            <h2 id="publish">Review and Publish</h2>
            <p className="review-state">
              <Badge
                tone={
                  state === "approved"
                    ? "good"
                    : state === "review"
                      ? "warn"
                      : "neutral"
                }
              >
                {
                  {
                    editing: "Draft",
                    review: "Waiting for review",
                    approved: "Approved",
                    publishing: "Publishing",
                  }[state]
                }
              </Badge>
              <span className="muted">
                {state === "review" && `Requested by ${draft.requestedBy}`}
                {state === "approved" && `Approved by ${draft.approvedBy}`}
                {state === "editing" &&
                  draft.updatedBy &&
                  `Last edit by ${draft.updatedBy}`}
              </span>
            </p>
            {draft.reviewNote && (
              <blockquote className="review-note">
                {draft.reviewNote}
              </blockquote>
            )}
            {draft.headCommit !== draft.baseCommit && (
              <p className="notice">
                The site changed since this draft started. Publishing applies
                these changes to the latest version and stops if someone else
                changed the same values.
              </p>
            )}
            {(state === "editing" || state === "review") && (
              <Field
                helpDoc="websites"
                label={
                  state === "review" && publisher
                    ? "Note to the editor"
                    : "Note for the reviewer"
                }
                hint={
                  state === "review" && publisher
                    ? "Required when sending changes back."
                    : "Optional."
                }
              >
                <textarea
                  rows={2}
                  value={note}
                  onChange={(e) => setNote(e.target.value)}
                />
              </Field>
            )}
            {publisher && state !== "publishing" && (
              <Field
                label="Commit message"
                hint="Describes the change in the site's history."
              >
                <input
                  value={commitMessage}
                  placeholder={suggested}
                  maxLength={500}
                  onChange={(e) => setCommitMessage(e.target.value)}
                />
              </Field>
            )}
            <div className="publish-actions">
              {state === "editing" && (
                <button
                  className={publisher ? "" : "primary"}
                  disabled={busy}
                  onClick={() => void review("request")}
                >
                  Request Review
                </button>
              )}
              {state === "review" && publisher && (
                <>
                  <Button
                    busyLabel="Approving…"
                    className="primary"
                    disabled={busy}
                    onClick={() => review("approve")}
                  >
                    <CheckCircle2 size={18} />
                    Approve
                  </Button>
                  <Button
                    busyLabel="Sending…"
                    disabled={busy || !note.trim()}
                    onClick={() => review("reject")}
                  >
                    Send Back
                  </Button>
                </>
              )}
              {(state === "review" || state === "approved") && (
                <button disabled={busy} onClick={() => void review("withdraw")}>
                  Withdraw {state === "approved" ? "Approval" : "Request"}
                </button>
              )}
              {publisher && (state === "editing" || state === "approved") && (
                <Button
                  busyLabel="Publishing…"
                  className="primary"
                  disabled={busy}
                  onClick={() => publish()}
                >
                  <GitCommitHorizontal size={18} />
                  Publish
                </Button>
              )}
            </div>
            <p className="muted small">
              {publisher
                ? state === "approved"
                  ? "Publishing commits these changes with the approval recorded."
                  : "Publishing changes nobody approved records you as the approver."
                : state === "approved"
                  ? "A publisher can now publish these changes."
                  : "A publisher approves and publishes your changes."}
            </p>
          </aside>
        </div>
      )}
    </>
  );
}

function ReleaseResult({
  release,
  onReleases,
}: {
  release: Release;
  onReleases: () => void;
}) {
  const short = release.commit.slice(0, 7);
  const progress: Partial<Record<Release["state"], string>> = {
    publishing: `Publishing “${release.message}”: applying the changes to the latest version and committing them…`,
    waiting: `Committed ${short}. Waiting for the site's CI to build the image of this commit…`,
    deploying: `Deploying ${release.image.split("/").pop()} to the site's container…`,
  };
  if (progress[release.state])
    return (
      <div className="notice notice-row release-progress" role="status">
        <span>{progress[release.state]}</span>
        <button onClick={onReleases}>Follow in Releases</button>
      </div>
    );
  const ok = release.state === "committed" || release.state === "live";
  const title =
    release.state === "live"
      ? `Live: ${short} runs on the site`
      : ok
        ? `Committed ${short}`
        : release.commit
          ? `Committed ${short}, but not deployed`
          : "Nothing was published";
  const detail =
    release.state === "live"
      ? `“${release.message}” is committed and its image ${release.image.split("/").pop()} is running.`
      : ok
        ? `“${release.message}” is on the site's branch. The site has no container to deploy to, so it updates when its image is deployed.`
        : release.error;
  return (
    <section
      className={"panel release-result " + (ok ? "good" : "bad")}
      role="status"
    >
      <div className="release-result-head">
        {ok ? <CheckCircle2 size={22} /> : <XCircle size={22} />}
        <div>
          <h2>{title}</h2>
          <p>{detail}</p>
        </div>
        <button onClick={onReleases}>See Releases</button>
      </div>
      {release.log && (
        <details>
          <summary>What Publishing and Deploying Did</summary>
          <pre className="release-log">{release.log}</pre>
        </details>
      )}
    </section>
  );
}
