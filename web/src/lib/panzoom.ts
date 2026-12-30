// The arithmetic of a picture that is zoomed and moved in a box: the
// diagram viewer (components/DiagramViewer) draws it.

export type Size = { width: number; height: number };
/** View is the picture's scale and where its top left corner is. */
export type View = { zoom: number; x: number; y: number };

export const MIN_ZOOM = 0.1;
export const MAX_ZOOM = 8;
const clamp = (v: number, lo: number, hi: number) =>
  Math.min(hi, Math.max(lo, v));

/** fitView shows the whole picture in the middle of the box, no larger
 * than up times its own size. */
export function fitView(size: Size, box: Size, up = 2, margin = 24): View {
  const zoom = clamp(
    Math.min(
      (box.width - 2 * margin) / size.width,
      (box.height - 2 * margin) / size.height,
      up,
    ),
    MIN_ZOOM,
    MAX_ZOOM,
  );
  return {
    zoom,
    x: (box.width - size.width * zoom) / 2,
    y: (box.height - size.height * zoom) / 2,
  };
}

/** zoomAt zooms by a factor and keeps the point of the box it is given
 * over the same spot of the picture. */
export function zoomAt(
  v: View,
  factor: number,
  at: { x: number; y: number },
): View {
  const zoom = clamp(v.zoom * factor, MIN_ZOOM, MAX_ZOOM);
  const by = zoom / v.zoom;
  return { zoom, x: at.x - (at.x - v.x) * by, y: at.y - (at.y - v.y) * by };
}

/** keepInView stops a picture from being moved out of the box: at least
 * some of it stays in sight. */
export function keepInView(v: View, size: Size, box: Size, seen = 48): View {
  return {
    zoom: v.zoom,
    x: clamp(v.x, seen - size.width * v.zoom, box.width - seen),
    y: clamp(v.y, seen - size.height * v.zoom, box.height - seen),
  };
}

/** svgSize is the size an SVG in a data: address says it has, from its
 * viewBox: a browser gives a picture without a fixed width a made-up one. */
export function svgSize(src: string): Size | null {
  if (!src.startsWith("data:image/svg+xml")) return null;
  let svg = "";
  try {
    svg = decodeURIComponent(src.slice(src.indexOf(",") + 1));
  } catch {
    return null;
  }
  const m = svg.match(
    /<svg[^>]*\sviewBox="\s*[-\d.e]+[\s,]+[-\d.e]+[\s,]+([\d.e]+)[\s,]+([\d.e]+)/i,
  );
  const width = Number(m?.[1]),
    height = Number(m?.[2]);
  return width > 0 && height > 0 ? { width, height } : null;
}
