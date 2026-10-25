import { useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import { Crosshair, Link2, MonitorSmartphone, Play } from "lucide-react";
import { Status } from "../../components/workspace";
import { describe, show } from "./Changes";
import type { Draft, SiteContent } from "./Content";
import type { Preview } from "./Preview";

// The bridge in each preview frame posts these; they come from the site's
// own page, so every value is checked and rendered as text.
type Region = { field: string; text: string };
type PageInfo = { path: string; title: string; regions: Region[] };
type Snapshot = {
  id: string;
  path: string;
  title: string;
  text: string[];
  images: string[];
  links: string[];
};

const devices = {
  desktop: ["Desktop", 1280],
  tablet: ["Tablet", 820],
  phone: ["Phone", 390],
} as const;
type Device = keyof typeof devices;
const zooms = ["fit", "1", "0.75", "0.5"] as const;
type Zoom = (typeof zooms)[number];

const str = (v: unknown, n: number) =>
  typeof v === "string" ? v.slice(0, n) : "";
const strs = (v: unknown, n: number, each: number) =>
  Array.isArray(v) ? v.slice(0, n).map((x) => str(x, each)) : [];

// short shows a value on one line for an outline tag.
const short = (v: unknown) => {
  const s = show(v).replace(/\s+/g, " ");
  return s.length > 40 ? s.slice(0, 39) + "…" : s;
};

// frameSrc is a preview page's address: always on the preview's own host.
function frameSrc(p: Preview, path: string) {
  const base = new URL(p.url);
  const target = new URL(path.startsWith("/") ? path : "/" + path, base);
  return target.origin === base.origin ? target.href : base.href;
}

export const previewLabel = (p: Preview) =>
  p.source === "draft"
    ? `Draft version ${p.draftVersion} · ${p.commit.slice(0, 7)}`
    : `Live · ${p.commit.slice(0, 7)}`;

// diffLines lists the lines only one side has, in order (longest common
// subsequence); very long pages fall back to comparing as sets.
export function diffLines(a: string[], b: string[]) {
  const out: { side: "-" | "+"; line: string }[] = [];
  if (a.length * b.length > 4_000_000) {
    const inB = new Set(b),
      inA = new Set(a);
    a.filter((l) => !inB.has(l)).forEach((line) =>
      out.push({ side: "-", line }),
    );
    b.filter((l) => !inA.has(l)).forEach((line) =>
      out.push({ side: "+", line }),
    );
    return out;
  }
  const n = a.length,
    m = b.length;
  const dp = Array.from({ length: n + 1 }, () => new Uint16Array(m + 1));
  for (let i = n - 1; i >= 0; i--)
    for (let j = m - 1; j >= 0; j--)
      dp[i][j] =
        a[i] === b[j]
          ? dp[i + 1][j + 1] + 1
          : Math.max(dp[i + 1][j], dp[i][j + 1]);
  let i = 0,
    j = 0;
  while (i < n && j < m) {
    if (a[i] === b[j]) {
      i++;
      j++;
    } else if (dp[i + 1][j] >= dp[i][j + 1])
      out.push({ side: "-", line: a[i++] });
    else out.push({ side: "+", line: b[j++] });
  }
  while (i < n) out.push({ side: "-", line: a[i++] });
  while (j < m) out.push({ side: "+", line: b[j++] });
  return out;
}

const snapshotLines = (s: Snapshot) => [
  ...(s.title ? ["Title: " + s.title] : []),
  ...s.text,
  ...s.images.map((x) => "Image: " + x),
  ...s.links.map((x) => "Link: " + x),
];

type RouteResult = {
  path: string;
  state: "same" | "different" | "error";
  detail: string;
  lines: { side: "-" | "+"; line: string }[];
};

// Frame is one sandboxed preview: an opaque origin with scripts but no
// cookies, storage, forms or same-origin access, scaled to the device.
function Frame({
  preview,
  path,
  device,
  zoom,
  label,
  frameRef,
  hidden,
}: {
  preview: Preview;
  path: string;
  device: Device;
  zoom: Zoom;
  label: string;
  frameRef: (el: HTMLIFrameElement | null) => void;
  hidden: boolean;
}) {
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);
  useEffect(() => {
    if (!box.current) return;
    const ro = new ResizeObserver(([e]) => setWidth(e.contentRect.width));
    ro.observe(box.current);
    return () => ro.disconnect();
  }, []);
  const deviceWidth = devices[device][1];
  const scale =
    zoom === "fit"
      ? Math.min(1, width ? width / deviceWidth : 1)
      : Number(zoom);
  const height = 640;
  return (
    <figure className="cmp-frame" hidden={hidden}>
      <figcaption>
        <span className="cmp-frame-label">{label}</span>
        <span className="muted small">{Math.round(scale * 100)}%</span>
      </figcaption>
      <div className="cmp-viewport" ref={box} style={{ height }}>
        <iframe
          ref={frameRef}
          title={label}
          src={frameSrc(preview, path)}
          sandbox="allow-scripts allow-popups allow-popups-to-escape-sandbox"
          referrerPolicy="no-referrer"
          allow=""
          style={{
            width: deviceWidth,
            height: height / scale,
            transform: `scale(${scale})`,
          }}
        />
      </div>
    </figure>
  );
}

// Compare shows two builds side by side, Live and Draft by default: they
// scroll together, changed regions are outlined with their old and new
// values, and pages can be compared to prove a change shows nothing else.
export default function Compare({
  previews,
  draft,
  content,
  onContent,
}: {
  previews: Preview[];
  draft: Draft | null;
  content: SiteContent | null;
  onContent?: (file: string) => void;
}) {
  const ready = previews.filter((p) => p.state === "ready");
  const firstOf = (s: Preview["source"]) => ready.find((p) => p.source === s);
  const [leftId, setLeftId] = useState(
    () => (firstOf("live") ?? ready[1] ?? ready[0])?.id ?? "",
  );
  const [rightId, setRightId] = useState(
    () => (firstOf("draft") ?? ready[0])?.id ?? "",
  );
  const left = ready.find((p) => p.id === leftId),
    right = ready.find((p) => p.id === rightId);
  const [path, setPath] = useState("/"),
    [typed, setTyped] = useState("/"),
    [device, setDevice] = useState<Device>("desktop"),
    [zoom, setZoom] = useState<Zoom>("fit"),
    [sync, setSync] = useState(true),
    [outlines, setOutlines] = useState(true),
    [picking, setPicking] = useState(false),
    [picked, setPicked] = useState<string | null>(null),
    [shown, setShown] = useState<"left" | "right">("right"),
    [narrow, setNarrow] = useState(
      () => window.matchMedia("(max-width: 900px)").matches,
    ),
    [connected, setConnected] = useState({ left: false, right: false }),
    [pages, setPages] = useState<{ left?: PageInfo; right?: PageInfo }>({}),
    [found, setFound] = useState<string[] | null>(null),
    [routes, setRoutes] = useState("/"),
    [results, setResults] = useState<RouteResult[] | null>(null),
    [running, setRunning] = useState(false),
    [openResult, setOpenResult] = useState("");
  const frames = useRef<{
    left: HTMLIFrameElement | null;
    right: HTMLIFrameElement | null;
  }>({ left: null, right: null });
  const waiters = useRef<
    ((side: "left" | "right", d: Record<string, unknown>) => void)[]
  >([]);
  const lastSnapshot = useRef<{ left?: Snapshot; right?: Snapshot }>({});

  useEffect(() => {
    const mq = window.matchMedia("(max-width: 900px)");
    const on = () => setNarrow(mq.matches);
    mq.addEventListener("change", on);
    return () => mq.removeEventListener("change", on);
  }, []);

  // Changes to outline: content fields the draft changes, named by their
  // labels, with the value before and after.
  const outlineItems = useMemo(() => {
    if (!draft) return [];
    const values: Record<string, unknown> = {};
    draft.files.forEach((f) => (values[f.path] = f.value));
    return draft.changes
      .filter((c) => c.op === "set" || c.op === "insert" || c.op === "remove")
      .map((c) => {
        const file = content?.files.find((f) => f.path === c.path);
        const name = describe(
          file?.schema,
          values[c.path] ?? file?.value,
          c.pointer,
        );
        const label =
          c.op === "insert"
            ? `${name}: added`
            : c.op === "remove"
              ? `${name}: removed`
              : `${short(c.before)} → ${short(c.after)}`;
        return { field: c.path + "#" + c.pointer, label, name, file: c.path };
      });
  }, [draft, content]);

  const send = (side: "left" | "right", message: Record<string, unknown>) =>
    // The frame's origin is opaque, so it cannot be named as the target.
    frames.current[side]?.contentWindow?.postMessage(
      { wmi: 1, ...message },
      "*",
    );
  const sideOf = (side: "left" | "right") => (side === "left" ? left : right);
  const other = (side: "left" | "right") =>
    side === "left" ? "right" : "left";

  function drawOutlines(side: "left" | "right") {
    const p = sideOf(side);
    const kind = p?.source === "draft" ? "changed" : "live";
    send(side, {
      type: "outline",
      items: outlines
        ? outlineItems.map((i) => ({ field: i.field, label: i.label, kind }))
        : [],
    });
  }

  useEffect(() => {
    drawOutlines("left");
    drawOutlines("right");
  }, [outlines, outlineItems, leftId, rightId]);
  useEffect(() => {
    send("left", { type: "pick", on: picking });
    send("right", { type: "pick", on: picking });
  }, [picking]);

  useEffect(() => {
    function onMessage(e: MessageEvent) {
      const side = (["left", "right"] as const).find(
        (s) => frames.current[s]?.contentWindow === e.source,
      );
      if (!side || e.origin !== "null") return;
      const d = e.data as Record<string, unknown>;
      if (!d || d.wmi !== 1 || typeof d.type !== "string") return;
      for (const w of waiters.current) w(side, d);
      switch (d.type) {
        case "ready":
          setConnected((c) => ({ ...c, [side]: true }));
          drawOutlines(side);
          send(side, { type: "pick", on: picking });
          break;
        case "page": {
          const info: PageInfo = {
            path: str(d.path, 2000) || "/",
            title: str(d.title, 200),
            regions: (Array.isArray(d.regions) ? d.regions : [])
              .slice(0, 2000)
              .map((r: Record<string, unknown>) => ({
                field: str(r?.field, 300),
                text: str(r?.text, 200),
              })),
          };
          // A hidden frame measures nothing; keep what it showed last.
          const hiddenNow = frames.current[side]?.offsetParent === null;
          setPages((p) => ({
            ...p,
            [side]:
              hiddenNow && p[side]?.path === info.path
                ? { ...info, regions: p[side]!.regions }
                : info,
          }));
          // Follow navigation in one frame in the other.
          if (sync && !running) {
            const there = other(side);
            const otherPath = pages[there]?.path;
            if (otherPath !== undefined && otherPath !== info.path) {
              const target = sideOf(there);
              if (target && frames.current[there])
                frames.current[there]!.src = frameSrc(target, info.path);
            }
            setTyped(info.path);
          }
          break;
        }
        case "scroll":
          if (sync && typeof d.f === "number")
            send(other(side), { type: "scrollTo", f: d.f });
          break;
        case "outlined":
          if (sideOf(side)?.source === "draft")
            setFound(strs(d.found, 500, 300));
          break;
        case "pick":
          setPicked(str(d.field, 300));
          break;
      }
    }
    window.addEventListener("message", onMessage);
    return () => window.removeEventListener("message", onMessage);
  });

  function go(e: FormEvent) {
    e.preventDefault();
    const p = typed.trim() || "/";
    setPath(p.startsWith("/") ? p : "/" + p);
    setPages({});
  }

  // waitFor resolves with the first message from side matching test.
  function waitFor(
    side: "left" | "right",
    test: (d: Record<string, unknown>) => boolean,
    ms: number,
  ) {
    return new Promise<Record<string, unknown> | null>((resolve) => {
      const w = (s: "left" | "right", d: Record<string, unknown>) => {
        if (s === side && test(d)) done(d);
      };
      const timer = window.setTimeout(() => done(null), ms);
      function done(d: Record<string, unknown> | null) {
        window.clearTimeout(timer);
        waiters.current = waiters.current.filter((x) => x !== w);
        resolve(d);
      }
      waiters.current.push(w);
    });
  }

  async function capture(side: "left" | "right", route: string) {
    const target = sideOf(side);
    if (!target || !frames.current[side]) return null;
    const loaded = waitFor(
      side,
      (d) =>
        d.type === "page" &&
        String(d.path).split("?")[0] === route.split("?")[0],
      20000,
    );
    frames.current[side]!.src = frameSrc(target, route);
    if (!(await loaded)) return null;
    // Let the page settle before reading what it shows.
    await new Promise((r) => window.setTimeout(r, 800));
    const id = Math.random().toString(36).slice(2);
    const reply = waitFor(
      side,
      (d) => d.type === "snapshot" && d.id === id,
      8000,
    );
    send(side, { type: "snapshot", id });
    const d = await reply;
    if (!d) return null;
    const s: Snapshot = {
      id,
      path: str(d.path, 2000),
      title: str(d.title, 200),
      text: strs(d.text, 5000, 500),
      images: strs(d.images, 1000, 600),
      links: strs(d.links, 1000, 600),
    };
    lastSnapshot.current[side] = s;
    return s;
  }

  async function compareRoutes() {
    const list = [
      ...new Set(
        routes
          .split(/\s+/)
          .map((r) => r.trim())
          .filter((r) => r.startsWith("/"))
          .slice(0, 30),
      ),
    ];
    if (!list.length || !left || !right) return;
    setRunning(true);
    setResults([]);
    const out: RouteResult[] = [];
    for (const route of list) {
      const [a, b] = await Promise.all([
        capture("left", route),
        capture("right", route),
      ]);
      let r: RouteResult;
      if (!a || !b) {
        r = {
          path: route,
          state: "error",
          detail:
            !a && !b
              ? "Neither build answered"
              : `${!a ? previewLabel(left) : previewLabel(right)} did not answer`,
          lines: [],
        };
      } else {
        const lines = diffLines(snapshotLines(a), snapshotLines(b));
        r = {
          path: route,
          state: lines.length ? "different" : "same",
          detail: lines.length
            ? `${lines.length} line${lines.length === 1 ? "" : "s"} differ`
            : "Shows the same text, images and links",
          lines: lines.slice(0, 400),
        };
      }
      out.push(r);
      setResults([...out]);
    }
    setRunning(false);
    setPath(list[list.length - 1]);
  }

  function addLinked() {
    const s = lastSnapshot.current.left ?? lastSnapshot.current.right;
    const paths = (s?.links ?? [])
      .map((l) => l.split(" → ").pop() ?? "")
      .filter((p) => p.startsWith("/"));
    setRoutes(
      [...new Set([...routes.split(/\s+/).filter(Boolean), ...paths])]
        .slice(0, 30)
        .join("\n"),
    );
  }

  if (!left || !right) return null;
  const onPage = new Set(found ?? []);
  const elsewhere = outlineItems.filter((i) => found && !onPage.has(i.field));
  // A hidden frame (one build at a time on phones) measures no regions.
  const regions = Math.max(
    pages.left?.regions.length ?? 0,
    pages.right?.regions.length ?? 0,
  );
  const pickedFile = picked ? picked.split("#")[0] : "";
  const pickedName = (() => {
    if (!picked) return "";
    const [file, pointer = ""] = picked.split("#");
    const f = content?.files.find((x) => x.path === file);
    return f ? describe(f.schema, f.value, pointer) : picked;
  })();
  const bridgeMissing =
    (pages.left || pages.right) === undefined &&
    !connected.left &&
    !connected.right;
  const choose = (
    value: string,
    set: (v: string) => void,
    id: string,
    label: string,
  ) => (
    <label className="cmp-pick">
      <span>{label}</span>
      <select id={id} value={value} onChange={(e) => set(e.target.value)}>
        {ready.map((p) => (
          <option key={p.id} value={p.id}>
            {previewLabel(p)}
          </option>
        ))}
      </select>
    </label>
  );
  return (
    <section className="rpanel cmp" aria-labelledby="cmp-title">
      <header>
        <h2 id="cmp-title">Side by Side</h2>
        <div className="rpanel-aside cmp-builds">
          {choose(leftId, setLeftId, "cmp-left", "Left")}
          {choose(rightId, setRightId, "cmp-right", "Right")}
        </div>
      </header>
      <div className="rpanel-body cmp-body">
        <div className="cmp-toolbar" role="toolbar" aria-label="Preview view">
          <form className="cmp-path" onSubmit={go}>
            <label htmlFor="cmp-path" className="sr-only">
              Page
            </label>
            <input
              id="cmp-path"
              className="mono"
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
              spellCheck={false}
            />
            <button type="submit">Open</button>
          </form>
          <div className="segmented" role="group" aria-label="Device">
            {(Object.keys(devices) as Device[]).map((d) => (
              <button
                key={d}
                type="button"
                aria-pressed={device === d}
                onClick={() => setDevice(d)}
              >
                {devices[d][0]}
              </button>
            ))}
          </div>
          <label className="cmp-zoom">
            <span>Zoom</span>
            <select
              value={zoom}
              onChange={(e) => setZoom(e.target.value as Zoom)}
            >
              <option value="fit">Fit</option>
              <option value="1">100%</option>
              <option value="0.75">75%</option>
              <option value="0.5">50%</option>
            </select>
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={sync}
              onChange={(e) => setSync(e.target.checked)}
            />
            <Link2 size={16} aria-hidden="true" />
            Scroll together
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={outlines}
              onChange={(e) => setOutlines(e.target.checked)}
            />
            Outline changes
          </label>
          <button
            type="button"
            className={picking ? "cmp-picking" : undefined}
            aria-pressed={picking}
            onClick={() => setPicking(!picking)}
          >
            <Crosshair size={16} aria-hidden="true" />
            Find in Content
          </button>
        </div>
        {narrow && (
          <div className="segmented cmp-switch" role="group" aria-label="Show">
            <button
              type="button"
              aria-pressed={shown === "left"}
              onClick={() => setShown("left")}
            >
              <MonitorSmartphone size={16} aria-hidden="true" />
              {left.source === "draft" ? "Draft" : "Live"}
            </button>
            <button
              type="button"
              aria-pressed={shown === "right"}
              onClick={() => setShown("right")}
            >
              {right.source === "draft" ? "Draft" : "Live"}
            </button>
          </div>
        )}
        {picking && (
          <p className="notice cmp-hint" role="status">
            Click a part of either page to find its field in Content. Links do
            not open while this is on.
          </p>
        )}
        {picked !== null && (
          <div className="cmp-picked" role="status">
            {picked ? (
              <>
                <span>
                  <strong>{pickedName}</strong>
                  <small className="block muted mono-inline">{picked}</small>
                </span>
                {onContent && (
                  <button type="button" onClick={() => onContent(pickedFile)}>
                    Open in Content
                  </button>
                )}
              </>
            ) : (
              <span className="muted">
                That part of the page is not marked with a content field. Sites
                mark editable regions with data-wmi-field.
              </span>
            )}
          </div>
        )}
        <div className="cmp-frames">
          <Frame
            preview={left}
            path={path}
            device={device}
            zoom={zoom}
            label={previewLabel(left)}
            frameRef={(el) => (frames.current.left = el)}
            hidden={narrow && shown !== "left"}
          />
          <Frame
            preview={right}
            path={path}
            device={device}
            zoom={zoom}
            label={previewLabel(right)}
            frameRef={(el) => (frames.current.right = el)}
            hidden={narrow && shown !== "right"}
          />
        </div>
        <div className="cmp-notes">
          {bridgeMissing ? (
            <p className="muted small">
              Waiting for the pages. If they load but never connect, the site's
              own Content-Security-Policy blocks WeManageIt's preview script, so
              scrolling together, outlines and page comparison are off.
            </p>
          ) : outlineItems.length === 0 ? (
            <p className="muted small">The draft changes no content fields.</p>
          ) : regions === 0 ? (
            <p className="muted small">
              This page marks no regions with data-wmi-field, so changes cannot
              be outlined on it. Add the attribute to elements that show content
              fields, such as data-wmi-field="games.json#/games/0/name".
            </p>
          ) : (
            found && (
              <p className="small">
                <Status tone={elsewhere.length ? "neutral" : "good"}>
                  {outlineItems.length - elsewhere.length} of{" "}
                  {outlineItems.length} changes on this page
                </Status>
              </p>
            )
          )}
          {elsewhere.length > 0 && regions > 0 && (
            <details className="cmp-elsewhere">
              <summary>Changes Not Shown on This Page</summary>
              <ul>
                {elsewhere.map((i) => (
                  <li key={i.field}>
                    {i.name}: <span className="muted">{i.label}</span>
                  </li>
                ))}
              </ul>
            </details>
          )}
        </div>
        <section className="cmp-routes" aria-labelledby="cmp-routes">
          <h3 id="cmp-routes">Compare Pages</h3>
          <p className="muted small">
            Opens each page in both builds and compares the text, images and
            links they show, after the page renders. Use it to check that a
            refactor, such as moving content into files, changes nothing a
            visitor sees.
          </p>
          <div className="cmp-routes-form">
            <label htmlFor="cmp-route-list" className="sr-only">
              Pages, one per line
            </label>
            <textarea
              id="cmp-route-list"
              className="mono"
              rows={4}
              value={routes}
              onChange={(e) => setRoutes(e.target.value)}
            />
            <div className="button-row">
              <button
                type="button"
                disabled={running}
                onClick={() => void compareRoutes()}
              >
                <Play size={16} aria-hidden="true" />
                {running ? "Comparing…" : "Compare Pages"}
              </button>
              <button
                type="button"
                className="text-button"
                disabled={
                  running ||
                  (!lastSnapshot.current.left && !lastSnapshot.current.right)
                }
                onClick={addLinked}
              >
                Add Pages Linked From the Last Page
              </button>
            </div>
          </div>
          {results && results.length > 0 && (
            <ul className="cmp-results" aria-live="polite">
              {results.map((r) => (
                <li key={r.path}>
                  <div className="cmp-result-head">
                    <span className="mono-inline">{r.path}</span>
                    <Status
                      tone={
                        r.state === "same"
                          ? "good"
                          : r.state === "different"
                            ? "warn"
                            : "bad"
                      }
                    >
                      {r.state === "same"
                        ? "Same"
                        : r.state === "different"
                          ? "Different"
                          : "Not compared"}
                    </Status>
                    <span className="muted small">{r.detail}</span>
                    {r.lines.length > 0 && (
                      <button
                        type="button"
                        className="text-button"
                        aria-expanded={openResult === r.path}
                        onClick={() =>
                          setOpenResult(openResult === r.path ? "" : r.path)
                        }
                      >
                        {openResult === r.path ? "Hide Lines" : "Show Lines"}
                      </button>
                    )}
                  </div>
                  {openResult === r.path && (
                    <pre className="release-log cmp-diff">
                      {r.lines.map((l, i) => (
                        <span
                          key={i}
                          className={l.side === "-" ? "del" : "add"}
                        >
                          {l.side === "-"
                            ? "− " + previewLabel(left).split(" ·")[0] + ": "
                            : "+ " + previewLabel(right).split(" ·")[0] + ": "}
                          {l.line}
                          {"\n"}
                        </span>
                      ))}
                    </pre>
                  )}
                </li>
              ))}
            </ul>
          )}
        </section>
      </div>
    </section>
  );
}
