import { Enlargeable } from "../../components/DiagramViewer";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { PageStar } from "../../components/QuickAccessStar";
import { useMemo, useRef, useState } from "react";
import { ImagePlus, RotateCcw, Search, Upload } from "lucide-react";
import { api, apiRead, message } from "../../lib/api";
import { useRead } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { LoadedImage, useImageLoad } from "../../components/LoadedImage";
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

// AssetCard is one image in the grid. Retry sits beside the card, which is a
// button itself.
function AssetCard({
  asset: a,
  src,
  selected,
  onSelect,
}: {
  asset: Asset;
  src: string;
  selected: boolean;
  onSelect: () => void;
}) {
  const image = useImageLoad(src);
  return (
    <div className="asset-cell">
      <button className="asset-card" aria-pressed={selected} onClick={onSelect}>
        <LoadedImage
          image={image}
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
      {image.state === "failed" && (
        <button
          type="button"
          aria-label={`Retry the image ${a.path.split("/").pop()}`}
          onClick={image.retry}
        >
          Retry
        </button>
      )}
    </div>
  );
}

// AssetPreview is the selected image, larger.
function AssetPreview({ src, name }: { src: string; name: string }) {
  const image = useImageLoad(src);
  return (
    <>
      {image.state === "loaded" ? (
        <Enlargeable
          className="asset-preview"
          src={image.src}
          alt={`${name} as the draft has it`}
        />
      ) : (
        <LoadedImage
          image={image}
          className="asset-preview"
          decoding="async"
          alt={`${name} as the draft has it`}
        />
      )}
      {image.state === "failed" && (
        <p className="button-row">
          <button type="button" onClick={image.retry}>
            Retry Image
          </button>
        </p>
      )}
    </>
  );
}

type AssetsRead = { list: SiteAssets; content: SiteContent | null };

// Assets lists the site's images and replaces them through the draft.
export default function Assets({ site }: { site: Site }) {
  const [chosen, setSelected] = useState(""),
    [query, setQuery] = useState(""),
    [adding, setAdding] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [stamp, setStamp] = useState(String(Date.now()));
  const replace = useRef<HTMLInputElement>(null);
  const base = `/websites/sites/${site.id}`;
  const read = useRead<AssetsRead>(
    base,
    async (signal) => {
      const [a, c] = await Promise.all([
        apiRead<SiteAssets>(base + "/assets", signal),
        apiRead<SiteContent>(base + "/content", signal).catch(() => null),
      ]);
      return { list: a.data, content: c?.data ?? null };
    },
    { isEmpty: (d) => d.list.assets.length === 0 },
  );
  // Another site's images are not shown under this one's name.
  const shownRead = read.kept
    ? { ...read, data: undefined, phase: "loading" as const, refreshing: false }
    : read;
  const assets = shownRead.data?.list,
    content = read.data?.content ?? null;
  const selected = assets?.assets.some((x) => x.path === chosen)
    ? chosen
    : (assets?.assets[0]?.path ?? "");
  async function act(work: () => Promise<unknown>) {
    setBusy(true);
    try {
      await work();
      setStamp(String(Date.now()));
      await read.reload();
      setError("");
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
      <ListState
        read={shownRead}
        loading={
          <LoadingPlaceholder
            label="Reading the site's images…"
            kind="detail"
          />
        }
        empty={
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
        }
      >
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
                <AssetCard
                  key={a.path}
                  asset={a}
                  src={imageSource(site, a.path, a.draft, stamp)}
                  selected={a.path === selected}
                  onSelect={() => setSelected(a.path)}
                />
              ))}
              {shown.length === 0 && (
                <p className="muted">Nothing matches “{query}”.</p>
              )}
            </div>
          </section>
          {asset && (
            <aside className="panel asset-detail" aria-labelledby="asset-name">
              <AssetPreview
                src={imageSource(site, asset.path, asset.draft, stamp)}
                name={asset.path.split("/").pop() ?? ""}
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
      </ListState>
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
            void read.reload();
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
