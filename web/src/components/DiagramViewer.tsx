import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ImgHTMLAttributes,
  type KeyboardEvent,
  type PointerEvent,
  type ReactNode,
} from "react";
import { createPortal } from "react-dom";
import { Expand, Maximize2, Minimize2, Minus, Plus, X } from "lucide-react";
import { useFullScreen } from "../lib/fullscreen";
import {
  fitView,
  keepInView,
  svgSize,
  zoomAt,
  type Size,
  type View,
} from "../lib/panzoom";
import "./diagram-viewer.css";

// Diagram is a drawn diagram in a page: a click opens it larger, where it
// can be zoomed, moved and shown on the full screen. The picture is always
// an <img>, so nothing in it can run.
export function Diagram({ src, alt }: { src: string; alt: string }) {
  const [open, setOpen] = useState(false);
  // An SVG has no width of its own to give the button around it.
  const width = useMemo(() => svgSize(src)?.width, [src]);
  return (
    <>
      <button
        type="button"
        className="diagram-open"
        style={width ? { width } : undefined}
        aria-haspopup="dialog"
        aria-label={`Enlarge: ${alt}`}
        onClick={() => setOpen(true)}
      >
        <img src={src} alt={alt} width={width ? "100%" : undefined} />
        <span className="diagram-open-mark" aria-hidden="true">
          <Expand /> Enlarge
        </span>
      </button>
      {open && (
        <PictureViewer src={src} alt={alt} onClose={() => setOpen(false)} />
      )}
    </>
  );
}

// Picture is an image in a page's text, enlarged like a diagram, unless the
// author made it a link: a click then follows the link.
export function Picture({
  src,
  alt,
  className,
}: {
  src: string;
  alt: string;
  className?: string;
}) {
  const img = useRef<HTMLImageElement>(null);
  const [linked, setLinked] = useState(true);
  useLayoutEffect(() => setLinked(!!img.current?.closest("a")), []);
  return linked ? (
    <img ref={img} className={className} src={src} alt={alt} />
  ) : (
    <Diagram src={src} alt={alt || "Image"} />
  );
}

// Enlargeable is a picture the page sizes itself, such as a screenshot or a
// thumbnail: a click opens it in a popup in the middle of the screen. Every
// picture people look at is one, or a Picture; icons, logos and pictures
// that choose something when they are clicked are plain images.
export function Enlargeable({
  src,
  alt,
  name = alt,
  ...rest
}: {
  src: string;
  alt: string;
  /** name says what it shows where alt is empty. */
  name?: string;
} & ImgHTMLAttributes<HTMLImageElement>) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button
        type="button"
        className="picture-open"
        aria-haspopup="dialog"
        aria-label={`Enlarge: ${name || "Image"}`}
        title="Enlarge"
        onClick={(e) => {
          e.stopPropagation();
          setOpen(true);
        }}
      >
        <img src={src} alt={alt} {...rest} />
      </button>
      {open && (
        <PictureViewer
          src={src}
          alt={name || "Image"}
          onClose={() => setOpen(false)}
        />
      )}
    </>
  );
}

const STEP = 1.25;
const MOVE = 60;

// PictureViewer shows a picture as large as the window allows, in a popup in
// the middle of the screen, over whatever is open. It closes on Escape,
// Close and a click beside it. action adds a control, such as Download.
export function PictureViewer(props: {
  src: string;
  alt: string;
  onClose: () => void;
  action?: ReactNode;
}) {
  return createPortal(<Viewer {...props} />, document.body);
}

function Viewer({
  src,
  alt,
  onClose,
  action,
}: {
  src: string;
  alt: string;
  onClose: () => void;
  action?: ReactNode;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const area = useRef<HTMLDivElement>(null);
  const [full, toggleFull] = useFullScreen();
  const [size, setSize] = useState<Size | null>(() => svgSize(src));
  const [view, setView] = useState<View | null>(null);
  // fitted: the whole diagram is shown, and stays so when the window
  // changes size, until it is zoomed or moved.
  const fitted = useRef(true);
  const pointers = useRef(new Map<number, { x: number; y: number }>());

  const box = (): Size => ({
    width: area.current?.clientWidth || 1,
    height: area.current?.clientHeight || 1,
  });
  const fit = useCallback(() => {
    if (!size) return;
    fitted.current = true;
    setView(fitView(size, box()));
  }, [size]);
  const change = useCallback(
    (next: (v: View) => View) => {
      fitted.current = false;
      setView((v) => (v && size ? keepInView(next(v), size, box()) : v));
    },
    [size],
  );
  const zoom = (factor: number) =>
    change((v) => {
      const b = box();
      return zoomAt(v, factor, { x: b.width / 2, y: b.height / 2 });
    });
  const move = (x: number, y: number) =>
    change((v) => ({ ...v, x: v.x + x, y: v.y + y }));

  useLayoutEffect(() => {
    const d = dialog.current;
    if (d && !d.open) d.showModal();
    area.current?.focus();
  }, []);
  useLayoutEffect(() => {
    const el = area.current;
    if (!el) return;
    fit();
    const seen = new ResizeObserver(() => fitted.current && fit());
    seen.observe(el);
    return () => seen.disconnect();
  }, [fit]);
  // React's wheel listener cannot stop the page's own zoom and scrolling.
  useEffect(() => {
    const el = area.current;
    if (!el) return;
    const wheel = (e: WheelEvent) => {
      e.preventDefault();
      const r = el.getBoundingClientRect();
      const lines = e.deltaMode === 1 ? 16 : 1;
      const factor = Math.exp(
        -Math.max(-200, Math.min(200, e.deltaY * lines)) * 0.002,
      );
      change((v) =>
        zoomAt(v, factor, { x: e.clientX - r.left, y: e.clientY - r.top }),
      );
    };
    el.addEventListener("wheel", wheel, { passive: false });
    return () => el.removeEventListener("wheel", wheel);
  }, [change]);

  // One pointer drags the diagram; two pinch it.
  function down(e: PointerEvent<HTMLDivElement>) {
    if (e.pointerType === "mouse" && e.button !== 0) return;
    e.currentTarget.setPointerCapture(e.pointerId);
    pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
  }
  function drag(e: PointerEvent<HTMLDivElement>) {
    const was = pointers.current.get(e.pointerId);
    if (!was) return;
    const now = { x: e.clientX, y: e.clientY };
    const other = [...pointers.current].find(([id]) => id !== e.pointerId)?.[1];
    pointers.current.set(e.pointerId, now);
    if (!other) return move(now.x - was.x, now.y - was.y);
    const r = e.currentTarget.getBoundingClientRect();
    const apart = (p: typeof was) => Math.hypot(p.x - other.x, p.y - other.y);
    const middle = (p: typeof was) => ({
      x: (p.x + other.x) / 2 - r.left,
      y: (p.y + other.y) / 2 - r.top,
    });
    const from = middle(was),
      to = middle(now);
    change((v) => {
      const z = zoomAt(v, apart(now) / Math.max(1, apart(was)), from);
      return { ...z, x: z.x + to.x - from.x, y: z.y + to.y - from.y };
    });
  }
  const up = (e: PointerEvent<HTMLDivElement>) =>
    void pointers.current.delete(e.pointerId);

  function keys(e: KeyboardEvent) {
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    const on: Record<string, () => void> = {
      "+": () => zoom(STEP),
      "=": () => zoom(STEP),
      "-": () => zoom(1 / STEP),
      "0": fit,
      f: toggleFull,
      ArrowLeft: () => move(MOVE, 0),
      ArrowRight: () => move(-MOVE, 0),
      ArrowUp: () => move(0, MOVE),
      ArrowDown: () => move(0, -MOVE),
    };
    if (!on[e.key]) return;
    e.preventDefault();
    e.stopPropagation();
    on[e.key]();
  }

  return (
    <dialog
      ref={dialog}
      className="diagram-viewer"
      aria-label={alt}
      onKeyDown={keys}
      // A dialog under this one must not close with it.
      onClose={(e) => {
        e.stopPropagation();
        onClose();
      }}
      // Only the backdrop is the dialog itself; the rest covers it.
      onMouseDown={(e) => {
        e.stopPropagation();
        if (e.target === e.currentTarget) e.currentTarget.close();
      }}
      onClick={(e) => e.stopPropagation()}
    >
      <div className="diagram-viewer-bar" role="toolbar" aria-label="Picture">
        <button
          type="button"
          className="icon-button"
          aria-label="Zoom Out"
          title="Zoom out (−)"
          onClick={() => zoom(1 / STEP)}
        >
          <Minus size={18} />
        </button>
        <output aria-label="Zoom">
          {view ? Math.round(view.zoom * 100) : 100}%
        </output>
        <button
          type="button"
          className="icon-button"
          aria-label="Zoom In"
          title="Zoom in (+)"
          onClick={() => zoom(STEP)}
        >
          <Plus size={18} />
        </button>
        <button type="button" title="Show the whole picture (0)" onClick={fit}>
          Fit
        </button>
        <button type="button" title="Fill the screen (F)" onClick={toggleFull}>
          {full ? <Minimize2 size={16} /> : <Maximize2 size={16} />}
          <span>{full ? "Exit Full Screen" : "Full Screen"}</span>
        </button>
        {action}
        <button
          type="button"
          className="icon-button"
          aria-label="Close"
          title="Close (Esc)"
          onClick={() => dialog.current?.close()}
        >
          <X size={18} />
        </button>
      </div>
      <div
        ref={area}
        className="diagram-viewer-area"
        role="group"
        aria-label="Picture: drag to move, scroll to zoom, or use the arrow, plus and minus keys"
        tabIndex={0}
        onPointerDown={down}
        onPointerMove={drag}
        onPointerUp={up}
        onPointerCancel={up}
        onDoubleClick={(e) => {
          const r = e.currentTarget.getBoundingClientRect();
          const at = { x: e.clientX - r.left, y: e.clientY - r.top };
          change((v) => zoomAt(v, 2, at));
        }}
      >
        <img
          src={src}
          alt={alt}
          draggable={false}
          onLoad={(e) => {
            const { naturalWidth: width, naturalHeight: height } =
              e.currentTarget;
            if (!size && width && height) setSize({ width, height });
          }}
          // Sized, not scaled: the browser then draws the lines and words
          // anew at each zoom, so they stay sharp.
          style={
            size && view
              ? {
                  width: size.width * view.zoom,
                  height: size.height * view.zoom,
                  transform: `translate(${view.x}px, ${view.y}px)`,
                }
              : { visibility: "hidden" }
          }
        />
      </div>
    </dialog>
  );
}
