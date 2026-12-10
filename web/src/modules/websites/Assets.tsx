import { LoadingPlaceholder } from "../../components/Skeleton";
import { PageStar } from "../../components/QuickAccessStar";
import { useEffect, useMemo, useRef, useState } from "react";
import { ImagePlus, RotateCcw, Search, Upload } from "lucide-react";
import { api, message } from "../../lib/api";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import type { Site } from "./Sites";
import type { SiteContent } from "./Content";
import { describe } from "./Changes";

export type Asset = {
  path: string;
  url: string;
  size: number;
  draft: boolean;
  references: { file: string; pointer: string }[];
};
export type SiteAssets = { commit: string; assets: Asset[] };
export type DraftAsset = {
  path: string;
  size: number;
  sha256: string;
  new: boolean;
};

export const imageSource = (
  site: Site,
  path: string,
  draft = false,
  version = "",
) =>
  `/api/websites/sites/${site.id}/assets/file?path=${encodeURIComponent(path)}${
    draft ? "&draft=1&v=" + version : ""
  }`;

export const sizeLabel = (n: number) =>
  n >= 1 << 20
    ? (n / (1 << 20)).toFixed(1) + " MiB"
    : n >= 1024
      ? Math.round(n / 1024) + " KiB"
      : n + " bytes";

// upload adds or replaces an image in the site's draft.
export async function upload(site: Site, path: string, file: File) {
  const res = await fetch(
    `/api/websites/sites/${site.id}/assets/file?path=${encodeURIComponent(path)}`,
    {
      method: "PUT",
      credentials: "same-origin",
      headers: {
        "X-WMI-Request": "1",
        "Content-Type": file.type || "application/octet-stream",
      },
      body: file,
    },
  );
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || "Could not upload the image");
  return data as { assets: DraftAsset[] };
}

const accept = ".png,.jpg,.jpeg,.gif,.webp,.avif,.ico,.svg";

// Assets lists the site's images and replaces them through the draft.
export default function Assets({ site }: { site: Site }) {
  const [assets, setAssets] = useState<SiteAssets | null>(null),
    [content, setContent] = useState<SiteContent | null>(null),
    [selected, setSelected] = useState(""),
    [query, setQuery] = useState(""),
    [adding, setAdding] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [stamp, setStamp] = useState(String(Date.now()));
  const replace = useRef<HTMLInputElement>(null);
  async function load() {
    try {
      const [a, c] = await Promise.all([
        api<SiteAssets>(`/websites/sites/${site.id}/assets`),
        api<SiteContent>(`/websites/sites/${site.id}/content`).catch(
          () => null,
        ),
      ]);
      setAssets(a);
      setContent(c);
      setSelected((old) =>
        a.assets.some((x) => x.path === old) ? old : (a.assets[0]?.path ?? ""),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [site.id]);
  async function act(work: () => Promise<unknown>) {
    setBusy(true);
    try {
      await work();
      setStamp(String(Date.now()));
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const shown = useMemo(
    () =>
      (assets?.assets ?? []).filter((a) =>
        a.path.toLowerCase().includes(query.toLowerCase()),
      ),
    [assets, query],
  );
  const asset = assets?.assets.find((a) => a.path === selected);
  const changed = assets?.assets.filter((a) => a.draft).length ?? 0;
  return (
    <>
      <div className="section-title">
        <div>
          <div className="title-with-star">
            <h1>Assets</h1>
            <PageStar />
          </div>
          <p>
            Images in {site.assetDirs.join(", ") || "no asset directory"}.
            Replacing one changes it everywhere it appears once published.
            {changed > 0 &&
              ` ${changed} image${changed === 1 ? "" : "s"} changed in the draft.`}
          </p>
        </div>
        <button
          className="primary"
          disabled={!site.assetDirs.length}
          onClick={() => setAdding(true)}
        >
          <ImagePlus size={18} />
          Add Image
        </button>
      </div>
      <ErrorBox error={error} />
      {!assets && !error && (
        <LoadingPlaceholder label="Reading the site's images…" kind="detail" />
      )}
      {assets && assets.assets.length === 0 && (
        <Empty
          title="No Images Yet"
          action={
            site.assetDirs.length ? (
              <button type="button" onClick={() => setAdding(true)}>
                Add Image
              </button>
            ) : undefined
          }
        >
          {site.assetDirs.length
            ? `No images in ${site.assetDirs.join(", ")} on the site's branch.`
            : "The site's connection names no asset directory."}
        </Empty>
      )}
      {assets && assets.assets.length > 0 && (
        <div className="assets-layout">
          <section className="panel" aria-label="Images">
            <label className="content-search assets-search">
              <Search size={16} />
              <span className="sr-only">Find images</span>
              <input
                type="search"
                placeholder="Find images by name or folder"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
              />
            </label>
            <div className="asset-grid">
              {shown.map((a) => (
                <button
                  key={a.path}
                  className="asset-card"
                  aria-pressed={a.path === selected}
                  onClick={() => setSelected(a.path)}
                >
                  <img
                    src={imageSource(site, a.path, a.draft, stamp)}
                    alt=""
                    width={160}
                    height={100}
                    loading="lazy"
                  />
                  <span>
                    <strong>{a.path.split("/").pop()}</strong>
                    <small>
                      {a.references.length
                        ? `Used ${a.references.length} time${a.references.length === 1 ? "" : "s"}`
                        : "Not used in content"}
                    </small>
                  </span>
                  {a.draft && <span className="tag-changed">Changed</span>}
                </button>
              ))}
              {shown.length === 0 && (
                <p className="muted">Nothing matches “{query}”.</p>
              )}
            </div>
          </section>
          {asset && (
            <aside className="panel asset-detail" aria-labelledby="asset-name">
              <img
                className="asset-preview"
                decoding="async"
                src={imageSource(site, asset.path, asset.draft, stamp)}
                alt={`${asset.path.split("/").pop()} as the draft has it`}
              />
              <h2 id="asset-name">{asset.path.split("/").pop()}</h2>
              <dl className="facts">
                <dt>File</dt>
                <dd className="mono-inline">{asset.path}</dd>
                <dt>Served at</dt>
                <dd className="mono-inline">{asset.url}</dd>
                <dt>Size</dt>
                <dd>{sizeLabel(asset.size)}</dd>
              </dl>
              <h3 className="insp-sub">Used By</h3>
              {asset.references.length ? (
                <ul className="asset-uses">
                  {asset.references.map((r) => {
                    const f = content?.files.find((x) => x.path === r.file);
                    return (
                      <li key={r.file + r.pointer}>
                        {describe(f?.schema, f?.value, r.pointer)}
                        <small className="block muted">{r.file}</small>
                      </li>
                    );
                  })}
                </ul>
              ) : (
                <p className="muted">
                  No content file names this image. Pages may still use it
                  directly.
                </p>
              )}
              <input
                ref={replace}
                type="file"
                accept={accept}
                hidden
                onChange={(e) => {
                  const file = e.target.files?.[0];
                  e.target.value = "";
                  if (file) void act(() => upload(site, asset.path, file));
                }}
              />
              <div className="button-row asset-actions">
                <button
                  className="primary"
                  disabled={busy}
                  onClick={() => replace.current?.click()}
                >
                  <Upload size={18} />
                  Replace Image
                </button>
                {asset.draft && (
                  <button
                    disabled={busy}
                    onClick={() =>
                      void act(() =>
                        api(
                          `/websites/sites/${site.id}/assets/file?path=${encodeURIComponent(asset.path)}`,
                          "DELETE",
                        ),
                      )
                    }
                  >
                    <RotateCcw size={18} />
                    Keep the Original
                  </button>
                )}
              </div>
              <p className="muted small">
                The new image keeps this file name, so everything using it shows
                the new one once published. It must be the same kind of image (
                {asset.path.split(".").pop()}).
              </p>
            </aside>
          )}
        </div>
      )}
      {adding && (
        <AddImage
          site={site}
          folders={[
            ...new Set(
              (assets?.assets ?? [])
                .map((a) => a.path.split("/").slice(0, -1).join("/"))
                .concat(site.assetDirs),
            ),
          ].sort()}
          onClose={() => setAdding(false)}
          onAdded={(path) => {
            setAdding(false);
            setSelected(path);
            setStamp(String(Date.now()));
            void load();
          }}
        />
      )}
    </>
  );
}

function AddImage({
  site,
  folders,
  onClose,
  onAdded,
}: {
  site: Site;
  folders: string[];
  onClose: () => void;
  onAdded: (path: string) => void;
}) {
  const [folder, setFolder] = useState(folders[0] ?? ""),
    [file, setFile] = useState<File | null>(null),
    [name, setName] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function add() {
    if (!file) return;
    setBusy(true);
    try {
      const path = folder + "/" + name.trim();
      await upload(site, path, file);
      onAdded(path);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Add an Image" onClose={onClose}>
      <ErrorBox error={error} />
      <Field
        helpDoc="websites"
        label="Image"
        hint="PNG, JPEG, GIF, WebP, AVIF, ICO or SVG, up to 8 MiB."
      >
        <input
          type="file"
          accept={accept}
          onChange={(e) => {
            const f = e.target.files?.[0] ?? null;
            setFile(f);
            if (f)
              setName(f.name.toLowerCase().replaceAll(/[^a-z0-9._-]+/g, "-"));
          }}
        />
      </Field>
      <Field label="Folder">
        <select value={folder} onChange={(e) => setFolder(e.target.value)}>
          {folders.map((f) => (
            <option key={f} value={f}>
              {f}
            </option>
          ))}
        </select>
      </Field>
      <Field
        helpDoc="websites"
        label="File name"
        hint={`Served at /${(folder + "/" + name).split("/").slice(1).join("/")}`}
      >
        <input
          className="mono"
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
      </Field>
      <div className="form-actions">
        <button onClick={onClose}>Cancel</button>
        <button
          className="primary"
          disabled={busy || !file || !name.trim()}
          onClick={() => void add()}
        >
          Add to Draft
        </button>
      </div>
    </Modal>
  );
}
