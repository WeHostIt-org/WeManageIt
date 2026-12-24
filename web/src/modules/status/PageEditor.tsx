import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type ChangeEvent,
  type DragEvent,
  type FormEvent,
  type ReactNode,
} from "react";
import {
  ArrowDown,
  ArrowUp,
  Copy,
  ExternalLink,
  Code2,
  GripVertical,
  Plus,
  Search,
  Trash2,
  Upload,
} from "lucide-react";
import RowMenu from "../../components/RowMenu";
import PageDomains from "./PageDomains";
import { confirmAction } from "../../components/ConfirmDialog";
import { ErrorBox, Field } from "../../components/ui";
import {
  ResourceHeader,
  bytes,
  reduceMotion,
} from "../../components/workspace";
import { allows, api, message, type Role } from "../../lib/api";
import {
  newId,
  pageHash,
  publicPath,
  target,
  type Asset,
  type Monitor,
  type PageGroup,
  type PageInput,
  type PageOptions,
  type StatusPage,
} from "./model";
import { currentEdition, serves } from "../../lib/edition";
import { PageSLOs } from "./PageSLOs";
import { HelpTip } from "../../components/HelpTip";

const MiB = 1 << 20;
const accept =
  "image/png,image/jpeg,image/gif,image/webp,image/svg+xml,image/x-icon,.ico,.woff,.woff2,font/woff,font/woff2";
const markdownHint =
  "Markdown: **bold**, *italic*, `code`, links and lists; HTML shows as text.";

const defaultOptions = (): PageOptions => ({
  showTags: false,
  showPoweredBy: true,
  showCertExpiry: false,
  refreshSeconds: 300,
  noindex: false,
  externalImages: false,
  incidentDays: 14,
  embed: false,
  analytics: null,
  showDetails: false,
});

const blank = (): PageInput => ({
  name: "",
  slug: "",
  title: "",
  description: "",
  footer: "",
  logo: null,
  theme: "auto",
  published: false,
  options: defaultOptions(),
  css: "",
  groups: [{ id: newId(), name: "Services", monitors: [] }],
  version: 0,
});

const toInput = (p: StatusPage): PageInput => ({
  name: p.name,
  slug: p.slug,
  title: p.title,
  description: p.description,
  footer: p.footer,
  logo: p.logo,
  theme: p.theme,
  published: p.published,
  options: { ...defaultOptions(), ...p.options },
  css: p.css,
  groups: p.groups,
  version: p.version,
});

// slugify suggests an address from a title.
const slugify = (s: string) =>
  s
    .toLowerCase()
    .normalize("NFKD")
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 64)
    .replace(/-+$/, "");

const sections: [string, string][] = [
  ["pg-general", "General"],
  ["pg-monitors", "Monitors"],
  ["pg-appearance", "Appearance"],
  ["pg-domains", "Domains"],
  ["pg-design", "Design"],
  ["pg-css", "Custom CSS"],
  ["pg-options", "Options"],
];

const providers: [string, string][] = [
  ["", "None"],
  ["plausible", "Plausible"],
  ["umami", "Umami"],
  ["matomo", "Matomo"],
  ["google", "Google Analytics"],
];

function move<T>(list: T[], from: number, to: number) {
  if (to < 0 || to >= list.length || from === to) return list;
  const out = [...list];
  const [item] = out.splice(from, 1);
  out.splice(to, 0, item);
  return out;
}

function readBase64(file: File) {
  return new Promise<string>((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => resolve(String(r.result).split(",", 2)[1] ?? "");
    r.onerror = () => reject(new Error(`Could not read ${file.name}`));
    r.readAsDataURL(file);
  });
}

// PageEditor creates or changes a status page in a sectioned editor.
export default function PageEditor({
  id,
  role,
  monitors,
  onOpen,
  onClose,
  onChanged,
  onDesign,
  hidden = false,
}: {
  id: string;
  role: Role;
  monitors: Monitor[];
  onOpen: (id: string) => void;
  onClose: () => void;
  onChanged: () => void;
  onDesign: () => void;
  hidden?: boolean;
}) {
  const creating = id === "new";
  const admin = allows(role, "admin");
  const [page, setPage] = useState<StatusPage | null>(null);
  const [draft, setDraft] = useState<PageInput | null>(creating ? blank : null);
  const [snapshot, setSnapshot] = useState("");
  const [assets, setAssets] = useState<Asset[]>([]);
  const [slugTouched, setSlugTouched] = useState(!creating);
  const [error, setError] = useState("");
  const [loadError, setLoadError] = useState("");
  const [cssError, setCssError] = useState("");
  const [fileError, setFileError] = useState("");
  const [uploading, setUploading] = useState(false);
  const [copied, setCopied] = useState("");
  const [busy, setBusy] = useState(false);
  const [saved, setSaved] = useState(false);
  const formError = useRef<HTMLDivElement>(null);
  const fileInput = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (creating) return;
    api<StatusPage>("/uptime/pages/" + id)
      .then((p) => {
        setPage(p);
        const input = toInput(p);
        setDraft(input);
        setSnapshot(JSON.stringify(input));
        setAssets(p.assets);
      })
      .catch((e) => setLoadError(message(e)));
  }, [id, creating]);

  const crumbs = [
    { label: "Status" },
    { label: "Status pages", onClick: onClose },
    { label: creating ? "New status page" : (page?.title ?? "Status page") },
  ];
  if (!draft)
    return (
      <div className="workspace-page st-page" hidden={hidden}>
        <ResourceHeader crumbs={crumbs} title="Status Page" />
        {loadError ? (
          <ErrorBox error={loadError} />
        ) : (
          <LoadingPlaceholder label="Loading…" />
        )}
      </div>
    );

  const d = draft;
  const dirty = creating || JSON.stringify(d) !== snapshot;
  const set = (patch: Partial<PageInput>) => {
    setSaved(false);
    setDraft((x) => (x ? { ...x, ...patch } : x));
  };
  const setOpt = (patch: Partial<PageOptions>) =>
    set({ options: { ...d.options, ...patch } });
  const images = assets.filter((a) => a.contentType.startsWith("image/"));

  async function save(e: FormEvent) {
    e.preventDefault();
    if (!admin) return;
    setBusy(true);
    setError("");
    setCssError("");
    try {
      const body = { ...d, version: page?.version ?? 0 };
      const out = creating
        ? await api<StatusPage>("/uptime/pages", "POST", body)
        : await api<StatusPage>("/uptime/pages/" + id, "PUT", body);
      onChanged();
      if (creating) return onOpen(out.id);
      setPage(out);
      const input = toInput(out);
      setDraft(input);
      setSnapshot(JSON.stringify(input));
      setAssets(out.assets);
      setSaved(true);
    } catch (err) {
      const text = message(err);
      // The server's CSS sanitizer explains itself; show that beside the
      // CSS rather than at the top of the form.
      if (text.startsWith("The CSS")) {
        setCssError(text);
        document.getElementById("pg-css")?.scrollIntoView({
          block: "start",
          behavior: reduceMotion() ? "auto" : "smooth",
        });
      } else {
        setError(text);
        requestAnimationFrame(() =>
          formError.current?.scrollIntoView({ block: "center" }),
        );
      }
    } finally {
      setBusy(false);
    }
  }

  async function remove() {
    if (
      !page ||
      !(await confirmAction({
        title: `Delete Status Page “${page.title}”?`,
        body: "Its address stops working and its files are deleted; this cannot be undone.",
        confirmLabel: "Delete Page",
        danger: true,
      }))
    )
      return;
    try {
      await api("/uptime/pages/" + id, "DELETE");
      onChanged();
      onClose();
    } catch (e) {
      setError(message(e));
    }
  }

  async function upload(e: ChangeEvent<HTMLInputElement>) {
    const files = [...(e.target.files ?? [])];
    e.target.value = "";
    if (!files.length || creating) return;
    setFileError("");
    setUploading(true);
    const problems: string[] = [];
    for (const f of files) {
      if (f.size > MiB) {
        problems.push(`${f.name} is larger than 1 MiB.`);
        continue;
      }
      try {
        const data = await readBase64(f);
        const a = await api<Asset>(`/uptime/pages/${id}/assets`, "POST", {
          name: f.name,
          data,
        });
        setAssets((list) => [...list, a]);
      } catch (err) {
        problems.push(`${f.name}: ${message(err)}`);
      }
    }
    setUploading(false);
    setFileError(problems.join(" "));
  }

  async function removeAsset(a: Asset) {
    if (
      !(await confirmAction({
        title: a.name ? `Delete File “${a.name}”?` : "Delete This File?",
        body: `CSS that uses assets/${a.id} stops finding it.`,
        confirmLabel: "Delete File",
        danger: true,
      }))
    )
      return;
    try {
      await api(`/uptime/pages/${id}/assets/${a.id}`, "DELETE");
      setAssets((list) => list.filter((x) => x.id !== a.id));
      // The server drops a deleted logo; keep the draft in step.
      if (d.logo === a.id) set({ logo: null });
    } catch (err) {
      setFileError(message(err));
    }
  }

  async function copyPath(a: Asset) {
    try {
      await navigator.clipboard.writeText(`assets/${a.id}`);
      setCopied(a.id);
      setTimeout(() => setCopied((c) => (c === a.id ? "" : c)), 2500);
    } catch {
      setFileError(`Copy assets/${a.id} by hand; the clipboard is blocked.`);
    }
  }

  const address = d.slug || "…";
  const analytics = d.options.analytics;
  return (
    <div className="workspace-page st-page" hidden={hidden}>
      <ResourceHeader
        crumbs={crumbs}
        title={creating ? "New Status Page" : (page?.title ?? "")}
        kind="Status page"
        meta={
          creating ? (
            "Not saved yet"
          ) : (
            <>
              <code>{publicPath(page!.slug)}</code>
              {" · "}
              {page!.published ? "Published" : "Draft: not public yet"}
            </>
          )
        }
        actions={
          <>
            {page?.published && (
              <a
                className="button"
                href={publicPath(page.slug)}
                target="_blank"
                rel="noopener"
              >
                <ExternalLink size={16} aria-hidden="true" /> Open page
              </a>
            )}
            {admin && page && (
              <RowMenu
                label={"More for " + page.title}
                actions={[{ label: "Delete", danger: true, onSelect: remove }]}
              />
            )}
          </>
        }
      />
      {!admin && (
        <p className="st-quiet">
          Only administrators change status pages; this is a read-only view.
        </p>
      )}
      <div className="sectioned">
        <nav className="section-index" aria-label="Status page sections">
          <ol>
            {sections
              .filter(([sid]) => !creating || sid !== "pg-domains")
              .map(([sid, label]) => (
                <li key={sid}>
                  <a
                    href={"#" + sid}
                    onClick={(e) => {
                      e.preventDefault();
                      const el = document.getElementById(sid);
                      el?.scrollIntoView({ block: "start" });
                      (
                        el?.querySelector(
                          "input, select, textarea, button",
                        ) as HTMLElement | null
                      )?.focus({ preventScroll: true });
                    }}
                  >
                    {label}
                  </a>
                </li>
              ))}
          </ol>
        </nav>
        <form
          className="sectioned-form st-editor"
          onSubmit={save}
          aria-label="Status page"
        >
          <div ref={formError}>
            <ErrorBox error={error} />
          </div>
          <fieldset disabled={!admin} className="st-fieldset">
            <Section id="pg-general" title="General">
              <div className="form-grid">
                <Field label="Title" hint="What visitors see.">
                  <input
                    value={d.title}
                    maxLength={150}
                    required
                    placeholder="Example status"
                    onChange={(e) =>
                      set({
                        title: e.target.value,
                        ...(slugTouched
                          ? {}
                          : { slug: slugify(e.target.value) }),
                      })
                    }
                  />
                </Field>
                <Field
                  label="Internal name"
                  hint="Shown only here; empty uses the title."
                >
                  <input
                    value={d.name}
                    maxLength={150}
                    onChange={(e) => set({ name: e.target.value })}
                  />
                </Field>
                <Field
                  label="Address"
                  hint="1–64 lower-case letters, digits and dashes."
                >
                  <input
                    value={d.slug}
                    maxLength={64}
                    required
                    pattern="[a-z0-9](?:[a-z0-9\-]{0,62}[a-z0-9])?"
                    spellCheck={false}
                    autoCapitalize="off"
                    onChange={(e) => {
                      setSlugTouched(true);
                      set({ slug: e.target.value.toLowerCase() });
                    }}
                  />
                </Field>
              </div>
              <p className="st-preview" aria-live="polite">
                <span className="sr-only">The page's address: </span>
                {location.origin}
                <strong>{publicPath(address)}</strong>
              </p>
              <div className="form-grid st-one">
                <Field
                  helpDoc="status.pages"
                  label="Description"
                  hint={markdownHint}
                >
                  <textarea
                    rows={4}
                    maxLength={5000}
                    value={d.description}
                    onChange={(e) => set({ description: e.target.value })}
                  />
                </Field>
                <Field
                  helpDoc="status.pages"
                  label="Footer"
                  hint={markdownHint}
                >
                  <textarea
                    rows={2}
                    maxLength={2000}
                    value={d.footer}
                    onChange={(e) => set({ footer: e.target.value })}
                  />
                </Field>
              </div>
              <label className="check st-switch">
                <input
                  type="checkbox"
                  role="switch"
                  checked={d.published}
                  onChange={(e) => set({ published: e.target.checked })}
                />
                <span>
                  Published
                  <small>
                    {d.published
                      ? "Anyone with the address can see the page."
                      : "A draft: the address answers Not found."}
                  </small>
                </span>
              </label>
            </Section>
            <Section id="pg-monitors" title="Monitors">
              <GroupsEditor
                groups={d.groups}
                monitors={monitors}
                readOnly={!admin}
                onChange={(groups) => set({ groups })}
              />
            </Section>
            <Section id="pg-appearance" title="Appearance">
              <div className="st-field-row">
                <span className="st-label" id="pg-theme-label">
                  Theme
                </span>
                <div
                  className="st-range"
                  role="group"
                  aria-labelledby="pg-theme-label"
                >
                  {(
                    [
                      ["auto", "Follow the visitor"],
                      ["light", "Light"],
                      ["dark", "Dark"],
                    ] as const
                  ).map(([t, label]) => (
                    <button
                      key={t}
                      type="button"
                      aria-pressed={d.theme === t}
                      onClick={() => set({ theme: t })}
                    >
                      {label}
                    </button>
                  ))}
                </div>
              </div>
              <div className="form-grid">
                <Field
                  helpDoc="status.pages"
                  label="Logo"
                  hint={
                    images.length
                      ? "One of the page's images."
                      : "Upload an image below to use it as the logo."
                  }
                >
                  <select
                    value={d.logo ?? ""}
                    onChange={(e) => set({ logo: e.target.value || null })}
                  >
                    <option value="">No logo</option>
                    {images.map((a) => (
                      <option key={a.id} value={a.id}>
                        {a.name || a.id}
                      </option>
                    ))}
                  </select>
                </Field>
              </div>
              <h3 className="st-subhead">Files</h3>
              {creating ? (
                <p className="st-quiet">
                  Create the page first, then add images and fonts here.
                </p>
              ) : (
                <>
                  <p className="st-quiet">
                    PNG, JPEG, GIF, WebP, SVG or ICO images and WOFF or WOFF2
                    fonts, up to 1 MiB each and 50 per page.{" "}
                    <HelpTip as="span" doc="status.pages">
                      Refer to a file from your CSS by its path, such as{" "}
                      <code>url(assets/…)</code>.
                    </HelpTip>
                  </p>
                  <div className="button-row st-upload">
                    <input
                      ref={fileInput}
                      type="file"
                      accept={accept}
                      multiple
                      hidden
                      onChange={upload}
                    />
                    <button
                      type="button"
                      disabled={uploading || !admin}
                      onClick={() => fileInput.current?.click()}
                    >
                      <Upload size={16} aria-hidden="true" />
                      {uploading ? "Uploading…" : "Upload Files"}
                    </button>
                  </div>
                  <ErrorBox error={fileError} />
                  {assets.length > 0 ? (
                    <div className="table-scroll st-files">
                      <table className="st-table">
                        <thead>
                          <tr>
                            <th scope="col">File</th>
                            <th scope="col">Type</th>
                            <th scope="col" className="num">
                              Size
                            </th>
                            <th scope="col">Path for CSS</th>
                            {admin && (
                              <th scope="col">
                                <span className="sr-only">Actions</span>
                              </th>
                            )}
                          </tr>
                        </thead>
                        <tbody>
                          {assets.map((a) => (
                            <tr key={a.id}>
                              <th scope="row">
                                {a.name || "Unnamed"}
                                {d.logo === a.id && (
                                  <span className="kind-tag">Logo</span>
                                )}
                              </th>
                              <td>{a.contentType}</td>
                              <td className="num">{bytes(a.size)}</td>
                              <td>
                                <span className="st-address">
                                  <code>assets/{a.id}</code>
                                  <button
                                    type="button"
                                    onClick={() => copyPath(a)}
                                  >
                                    <Copy size={14} aria-hidden="true" />
                                    {copied === a.id ? "Copied" : "Copy"}
                                    <span className="sr-only">
                                      {" "}
                                      the Path of {a.name}
                                    </span>
                                  </button>
                                </span>
                              </td>
                              {admin && (
                                <td className="st-actions">
                                  <button
                                    type="button"
                                    className="icon-button"
                                    aria-label={"Delete " + (a.name || a.id)}
                                    title="Delete"
                                    onClick={() => removeAsset(a)}
                                  >
                                    <Trash2 size={16} aria-hidden="true" />
                                  </button>
                                </td>
                              )}
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  ) : (
                    <p className="st-quiet">No files yet.</p>
                  )}
                </>
              )}
            </Section>
            {!creating && (
              <Section id="pg-domains" title="Domains">
                <PageDomains pageId={id} admin={admin} />
              </Section>
            )}
            <Section id="pg-design" title="Design">
              {creating ? (
                <p className="st-quiet">
                  Create the page first, then design its own layout here.
                </p>
              ) : (
                <div className="st-design-entry">
                  <HelpTip doc="status.pages">
                    Write the page's own template and CSS beside a live preview.
                    Changes stay in a draft until you publish them.
                  </HelpTip>
                  {/* A link, so it stays usable in the read-only view. */}
                  <a
                    className="button"
                    href={pageHash(id, "design")}
                    onClick={(e) => {
                      e.preventDefault();
                      onDesign();
                    }}
                  >
                    <Code2 size={16} aria-hidden="true" />
                    {admin ? "Open the design editor" : "View the design"}
                  </a>
                </div>
              )}
            </Section>
            <Section id="pg-css" title="Custom CSS">
              <Field
                helpDoc="status.pages"
                label="CSS"
                hint="Applied after the page's own styles. Core removes anything that could run code or load from other sites."
              >
                <textarea
                  className="mono"
                  rows={14}
                  spellCheck={false}
                  value={d.css}
                  aria-invalid={cssError ? true : undefined}
                  onChange={(e) => {
                    setCssError("");
                    set({ css: e.target.value });
                  }}
                  placeholder={".st-header {\n  background: #102030;\n}"}
                />
              </Field>
              <ErrorBox error={cssError} />
            </Section>
            <Section id="pg-options" title="Options">
              <div className="st-checks">
                <Check
                  checked={d.options.showTags}
                  onChange={(v) => setOpt({ showTags: v })}
                  label="Show monitors' tags"
                />
                <Check
                  checked={d.options.showCertExpiry}
                  onChange={(v) => setOpt({ showCertExpiry: v })}
                  label="Show when certificates expire"
                />
                <Check
                  checked={d.options.showPoweredBy}
                  onChange={(v) => setOpt({ showPoweredBy: v })}
                  label={`Show “Powered by ${currentEdition().product}”`}
                />
                <Check
                  checked={d.options.noindex}
                  onChange={(v) => setOpt({ noindex: v })}
                  label="Ask search engines not to index the page"
                />
                <Check
                  checked={d.options.embed}
                  onChange={(v) => setOpt({ embed: v })}
                  label="Allow other sites to embed the page"
                  hint="Otherwise browsers refuse to show it in a frame."
                />
                <Check
                  checked={d.options.externalImages}
                  onChange={(v) => setOpt({ externalImages: v })}
                  label="Allow images from other sites"
                  hint="Every visitor's browser then tells those sites that it viewed this page."
                />
                <Check
                  checked={d.options.showDetails}
                  onChange={(v) => setOpt({ showDetails: v })}
                  label="Show check details"
                  hint="Failed checks' own messages can name internal addresses, users and agents."
                />
              </div>
              <div className="form-grid">
                <Field
                  helpDoc="status.pages"
                  label="Reload every (seconds)"
                  hint="0 never reloads; otherwise 20 seconds to 24 hours."
                >
                  <input
                    type="number"
                    min={0}
                    max={86400}
                    value={d.options.refreshSeconds}
                    onChange={(e) =>
                      setOpt({ refreshSeconds: Number(e.target.value) })
                    }
                  />
                </Field>
                <Field label="Keep resolved incidents (days)" hint="1 to 365.">
                  <input
                    type="number"
                    min={1}
                    max={365}
                    value={d.options.incidentDays}
                    onChange={(e) =>
                      setOpt({ incidentDays: Number(e.target.value) })
                    }
                  />
                </Field>
              </div>
              {serves(currentEdition(), "observability") && (
                <PageSLOs
                  value={d.options.slos ?? []}
                  onChange={(slos) => setOpt({ slos })}
                />
              )}
              <h3 className="st-subhead">Analytics</h3>
              <HelpTip doc="status.pages" className="st-quiet">
                Core writes the provider's snippet from its site ID; pasted code
                is never accepted.
              </HelpTip>
              <div className="form-grid">
                <Field label="Provider">
                  <select
                    value={analytics?.provider ?? ""}
                    onChange={(e) =>
                      setOpt({
                        analytics: e.target.value
                          ? {
                              provider: e.target.value,
                              id: analytics?.id ?? "",
                              url: analytics?.url ?? "",
                            }
                          : null,
                      })
                    }
                  >
                    {providers.map(([v, l]) => (
                      <option key={v} value={v}>
                        {l}
                      </option>
                    ))}
                  </select>
                </Field>
                {analytics && (
                  <Field
                    label={
                      analytics.provider === "google"
                        ? "Measurement ID"
                        : "Site ID"
                    }
                  >
                    <input
                      value={analytics.id}
                      required
                      maxLength={100}
                      spellCheck={false}
                      placeholder={
                        analytics.provider === "google"
                          ? "G-XXXXXXXXXX"
                          : analytics.provider === "plausible"
                            ? "status.example.org"
                            : ""
                      }
                      onChange={(e) =>
                        setOpt({
                          analytics: { ...analytics, id: e.target.value },
                        })
                      }
                    />
                  </Field>
                )}
                {analytics && analytics.provider !== "google" && (
                  <Field
                    helpDoc="status.pages"
                    label="Server address"
                    hint={
                      analytics.provider === "plausible"
                        ? "Optional; empty uses plausible.io."
                        : "Your server's https address."
                    }
                  >
                    <input
                      type="url"
                      value={analytics.url}
                      required={analytics.provider !== "plausible"}
                      placeholder="https://analytics.example.org"
                      spellCheck={false}
                      onChange={(e) =>
                        setOpt({
                          analytics: { ...analytics, url: e.target.value },
                        })
                      }
                    />
                  </Field>
                )}
                {analytics &&
                  analytics.provider !== "google" &&
                  !(analytics.provider === "plausible" && !analytics.url) && (
                    <Field
                      label="Script integrity"
                      keepHint
                      hint="The script's SRI hash (sha384-…). Required unless the script comes from the provider's own servers."
                    >
                      <input
                        value={analytics.integrity ?? ""}
                        placeholder="sha384-…"
                        spellCheck={false}
                        maxLength={100}
                        onChange={(e) =>
                          setOpt({
                            analytics: {
                              ...analytics,
                              integrity: e.target.value,
                            },
                          })
                        }
                      />
                    </Field>
                  )}
              </div>
            </Section>
          </fieldset>
          <div className="sticky-actions form-actions">
            <span className="st-dirty" aria-live="polite">
              {saved && !dirty
                ? "Saved"
                : dirty && !creating
                  ? "Unsaved changes"
                  : ""}
            </span>
            <button type="button" onClick={onClose}>
              {admin ? "Cancel" : "Back"}
            </button>
            {admin && (
              <button type="submit" className="primary" disabled={busy}>
                {busy
                  ? "Saving…"
                  : creating
                    ? "Create Status Page"
                    : "Save Status Page"}
              </button>
            )}
          </div>
        </form>
      </div>
    </div>
  );
}

function Section({
  id,
  title,
  children,
}: {
  id: string;
  title: string;
  children: ReactNode;
}) {
  return (
    <section
      className="rpanel form-section"
      id={id}
      aria-labelledby={id + "-title"}
    >
      <header>
        <h2 id={id + "-title"}>{title}</h2>
      </header>
      <div className="rpanel-body">{children}</div>
    </section>
  );
}

function Check({
  checked,
  onChange,
  label,
  hint,
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
  label: string;
  hint?: string;
}) {
  return (
    <label className="check st-alerter">
      <input
        type="checkbox"
        checked={checked}
        onChange={(e) => onChange(e.target.checked)}
      />
      <span>
        {label}
        {hint && <small>{hint}</small>}
      </span>
    </label>
  );
}

type Drag = { group: number; monitor: number | null };

// GroupsEditor arranges a page's monitors in groups. Move up and Move down
// reorder from the keyboard; the grips also drag.
function GroupsEditor({
  groups,
  monitors,
  readOnly,
  onChange,
}: {
  groups: PageGroup[];
  monitors: Monitor[];
  readOnly: boolean;
  onChange: (groups: PageGroup[]) => void;
}) {
  const [adding, setAdding] = useState<string | null>(null);
  const [announce, setAnnounce] = useState("");
  const drag = useRef<Drag | null>(null);
  const [over, setOver] = useState("");
  const byId = useMemo(
    () => new Map(monitors.map((m) => [m.id, m])),
    [monitors],
  );
  const nameOf = (id: string) => byId.get(id)?.name ?? "A deleted monitor";
  const setGroup = (gi: number, patch: Partial<PageGroup>) =>
    onChange(groups.map((g, i) => (i === gi ? { ...g, ...patch } : g)));

  function moveGroup(gi: number, to: number) {
    if (to < 0 || to >= groups.length) return;
    onChange(move(groups, gi, to));
    setAnnounce(
      `${groups[gi].name || "Untitled group"} moved to position ${to + 1} of ${groups.length}.`,
    );
  }
  function moveMonitor(gi: number, mi: number, to: number) {
    const list = groups[gi].monitors;
    if (to < 0 || to >= list.length) return;
    setGroup(gi, { monitors: move(list, mi, to) });
    setAnnounce(
      `${nameOf(list[mi].monitorId)} moved to position ${to + 1} of ${list.length}.`,
    );
  }
  function drop(e: DragEvent, gi: number, mi: number | null) {
    e.preventDefault();
    setOver("");
    const from = drag.current;
    drag.current = null;
    if (!from) return;
    if (from.monitor === null) return moveGroup(from.group, gi);
    if (mi === null) mi = groups[gi].monitors.length;
    const item = groups[from.group].monitors[from.monitor];
    if (from.group === gi) {
      const to = Math.min(mi, groups[gi].monitors.length - 1);
      return moveMonitor(gi, from.monitor, to);
    }
    if (groups[gi].monitors.some((m) => m.monitorId === item.monitorId)) {
      setAnnounce(`${nameOf(item.monitorId)} is already in that group.`);
      return;
    }
    onChange(
      groups.map((g, i) => {
        if (i === from.group)
          return {
            ...g,
            monitors: g.monitors.filter((_, j) => j !== from.monitor),
          };
        if (i === gi) {
          const next = [...g.monitors];
          next.splice(mi!, 0, item);
          return { ...g, monitors: next };
        }
        return g;
      }),
    );
    setAnnounce(
      `${nameOf(item.monitorId)} moved to ${groups[gi].name || "the group"}.`,
    );
  }
  const dragProps = (d: Drag, key: string) =>
    readOnly
      ? {}
      : {
          onDragOver: (e: DragEvent) => {
            if (!drag.current) return;
            e.preventDefault();
            e.stopPropagation();
            setOver(key);
          },
          onDragLeave: () => setOver((o) => (o === key ? "" : o)),
          onDrop: (e: DragEvent) => {
            e.stopPropagation();
            drop(e, d.group, d.monitor);
          },
        };
  const grip = (d: Drag, label: string) =>
    !readOnly && (
      <span
        className="st-grip"
        draggable
        title={"Drag " + label}
        aria-hidden="true"
        onDragStart={(e) => {
          drag.current = d;
          e.dataTransfer.effectAllowed = "move";
          e.dataTransfer.setData("text/plain", label);
          const row = (e.currentTarget as HTMLElement).closest(
            ".st-group, .st-group-monitor",
          );
          if (row) e.dataTransfer.setDragImage(row, 16, 16);
        }}
        onDragEnd={() => {
          drag.current = null;
          setOver("");
        }}
      >
        <GripVertical size={16} />
      </span>
    );

  return (
    <div className="st-groups">
      <HelpTip doc="status.pages" className="st-quiet">
        Visitors see each group as a titled list, in this order.
      </HelpTip>
      <p className="sr-only" aria-live="polite">
        {announce}
      </p>
      {groups.length === 0 && (
        <p className="st-quiet">No groups: the page shows no monitors.</p>
      )}
      <ol className="st-group-list">
        {groups.map((g, gi) => {
          const label = g.name || `Group ${gi + 1}`;
          return (
            <li
              key={g.id}
              className={
                "st-group" + (over === "g" + g.id ? " st-drop-target" : "")
              }
              {...dragProps({ group: gi, monitor: null }, "g" + g.id)}
            >
              <div className="st-group-head">
                {grip({ group: gi, monitor: null }, label)}
                <label className="st-group-name">
                  <span className="sr-only">Name of group {gi + 1}</span>
                  <input
                    value={g.name}
                    maxLength={150}
                    placeholder="Group name"
                    onChange={(e) => setGroup(gi, { name: e.target.value })}
                  />
                </label>
                <span className="st-quiet">
                  {g.monitors.length} monitor
                  {g.monitors.length === 1 ? "" : "s"}
                </span>
                {!readOnly && (
                  <span className="st-order">
                    <OrderButton
                      dir="up"
                      label={label}
                      edge={gi === 0}
                      onClick={() => moveGroup(gi, gi - 1)}
                    />
                    <OrderButton
                      dir="down"
                      label={label}
                      edge={gi === groups.length - 1}
                      onClick={() => moveGroup(gi, gi + 1)}
                    />
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={"Remove " + label}
                      title="Remove group"
                      onClick={async () => {
                        if (
                          g.monitors.length &&
                          !(await confirmAction({
                            title: `Remove “${label}” and Its ${g.monitors.length} Monitors From the Page?`,
                            confirmLabel: "Remove Group",
                            danger: true,
                          }))
                        )
                          return;
                        onChange(groups.filter((_, i) => i !== gi));
                        setAnnounce(`${label} removed.`);
                      }}
                    >
                      <Trash2 size={16} aria-hidden="true" />
                    </button>
                  </span>
                )}
              </div>
              {g.monitors.length > 0 && (
                <ol className="st-group-monitors">
                  {g.monitors.map((pm, mi) => {
                    const m = byId.get(pm.monitorId);
                    const name = nameOf(pm.monitorId);
                    const key = "m" + g.id + pm.monitorId;
                    return (
                      <li
                        key={pm.monitorId}
                        className={
                          "st-group-monitor" +
                          (over === key ? " st-drop-target" : "")
                        }
                        {...dragProps({ group: gi, monitor: mi }, key)}
                      >
                        {grip({ group: gi, monitor: mi }, name)}
                        <div className="st-group-monitor-name">
                          <strong>{name}</strong>
                          {m && target(m) && (
                            <small className="st-target">{target(m)}</small>
                          )}
                        </div>
                        <label className="st-display-name">
                          <span className="sr-only">Name shown for {name}</span>
                          <input
                            value={pm.displayName}
                            maxLength={150}
                            placeholder={name}
                            onChange={(e) =>
                              setGroup(gi, {
                                monitors: g.monitors.map((x, j) =>
                                  j === mi
                                    ? { ...x, displayName: e.target.value }
                                    : x,
                                ),
                              })
                            }
                          />
                        </label>
                        <label className="check">
                          <input
                            type="checkbox"
                            checked={pm.showUrl}
                            onChange={(e) =>
                              setGroup(gi, {
                                monitors: g.monitors.map((x, j) =>
                                  j === mi
                                    ? { ...x, showUrl: e.target.checked }
                                    : x,
                                ),
                              })
                            }
                          />
                          Link its address
                          <span className="sr-only"> for {name}</span>
                        </label>
                        {!readOnly && (
                          <span className="st-order">
                            <OrderButton
                              dir="up"
                              label={name}
                              edge={mi === 0}
                              onClick={() => moveMonitor(gi, mi, mi - 1)}
                            />
                            <OrderButton
                              dir="down"
                              label={name}
                              edge={mi === g.monitors.length - 1}
                              onClick={() => moveMonitor(gi, mi, mi + 1)}
                            />
                            <button
                              type="button"
                              className="icon-button"
                              aria-label={`Remove ${name} from ${label}`}
                              title="Remove from the group"
                              onClick={() => {
                                setGroup(gi, {
                                  monitors: g.monitors.filter(
                                    (_, j) => j !== mi,
                                  ),
                                });
                                setAnnounce(`${name} removed from ${label}.`);
                              }}
                            >
                              <Trash2 size={16} aria-hidden="true" />
                            </button>
                          </span>
                        )}
                      </li>
                    );
                  })}
                </ol>
              )}
              {!readOnly &&
                (adding === g.id ? (
                  <AddMonitors
                    monitors={monitors}
                    taken={new Set(g.monitors.map((m) => m.monitorId))}
                    group={label}
                    onAdd={(m) => {
                      setGroup(gi, {
                        monitors: [
                          ...g.monitors,
                          { monitorId: m.id, displayName: "", showUrl: false },
                        ],
                      });
                      setAnnounce(`${m.name} added to ${label}.`);
                    }}
                    onDone={() => setAdding(null)}
                  />
                ) : (
                  <button
                    type="button"
                    className="text-button st-add"
                    onClick={() => setAdding(g.id)}
                  >
                    <Plus size={16} aria-hidden="true" /> Add Monitors
                    <span className="sr-only"> to {label}</span>
                  </button>
                ))}
            </li>
          );
        })}
      </ol>
      {!readOnly && (
        <button
          type="button"
          disabled={groups.length >= 50}
          onClick={() => {
            const id = newId();
            onChange([...groups, { id, name: "", monitors: [] }]);
            setAdding(id);
            requestAnimationFrame(() =>
              (
                document.querySelector(
                  ".st-group:last-child .st-group-name input",
                ) as HTMLInputElement | null
              )?.focus(),
            );
          }}
        >
          <Plus size={16} aria-hidden="true" /> Add a Group
        </button>
      )}
    </div>
  );
}

function OrderButton({
  dir,
  label,
  edge,
  onClick,
}: {
  dir: "up" | "down";
  label: string;
  edge: boolean;
  onClick: () => void;
}) {
  const Icon = dir === "up" ? ArrowUp : ArrowDown;
  // aria-disabled keeps focus on the button when it reaches an end.
  return (
    <button
      type="button"
      className="icon-button"
      aria-label={`Move ${label} ${dir}`}
      title={dir === "up" ? "Move up" : "Move down"}
      aria-disabled={edge || undefined}
      onClick={() => !edge && onClick()}
    >
      <Icon size={16} aria-hidden="true" />
    </button>
  );
}

// AddMonitors is a searchable list of monitors to add to a group.
function AddMonitors({
  monitors,
  taken,
  group,
  onAdd,
  onDone,
}: {
  monitors: Monitor[];
  taken: Set<string>;
  group: string;
  onAdd: (m: Monitor) => void;
  onDone: () => void;
}) {
  const [q, setQ] = useState("");
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => input.current?.focus(), []);
  const text = q.trim().toLowerCase();
  const shown = monitors.filter(
    (m) =>
      !taken.has(m.id) &&
      (!text ||
        m.name.toLowerCase().includes(text) ||
        target(m).toLowerCase().includes(text)),
  );
  return (
    <div
      className="st-add-monitors"
      role="group"
      aria-label={"Add monitors to " + group}
      onKeyDown={(e) => {
        if (e.key === "Escape") {
          e.preventDefault();
          onDone();
        }
      }}
    >
      <label className="st-search">
        <Search size={16} aria-hidden="true" />
        <span className="sr-only">Search monitors</span>
        <input
          ref={input}
          type="search"
          placeholder="Search by name or address"
          value={q}
          onChange={(e) => setQ(e.target.value)}
        />
      </label>
      <ul className="st-add-list">
        {shown.map((m) => (
          <li key={m.id}>
            <button
              type="button"
              className="st-add-option"
              onClick={() => onAdd(m)}
            >
              <Plus size={14} aria-hidden="true" />
              <span>
                {m.name}
                {target(m) && <small>{target(m)}</small>}
              </span>
            </button>
          </li>
        ))}
        {shown.length === 0 && (
          <li className="st-quiet">
            {monitors.length === 0
              ? "No monitors yet."
              : text
                ? "No monitor matches."
                : "Every monitor is in this group."}
          </li>
        )}
      </ul>
      <button type="button" onClick={onDone}>
        Done Adding
      </button>
    </div>
  );
}
