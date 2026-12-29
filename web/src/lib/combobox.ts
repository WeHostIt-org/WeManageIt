// Where a Combobox's list goes, and which of its options match.

export type MenuPlace = {
  left: number;
  width: number;
  maxHeight: number;
  top?: number;
  bottom?: number;
};

const gap = 4,
  edge = 8,
  tallest = 320,
  narrowest = 280;

/** menuPlace puts a list under its box, or over it where there is more room,
 * as wide as the box but never too narrow to read or past the window. */
export function menuPlace(
  box: { left: number; top: number; bottom: number; width: number },
  view: { width: number; height: number },
): MenuPlace {
  const width = Math.min(Math.max(box.width, narrowest), view.width - 2 * edge);
  const left = Math.max(edge, Math.min(box.left, view.width - edge - width));
  const below = view.height - box.bottom - gap - edge;
  const above = box.top - gap - edge;
  const up = below < 200 && above > below;
  const maxHeight = Math.max(0, Math.min(tallest, up ? above : below));
  return up
    ? { left, width, maxHeight, bottom: view.height - box.top + gap }
    : { left, width, maxHeight, top: box.bottom + gap };
}

/** matchParts splits text around the first place search is in it. */
export function matchParts(
  text: string,
  search: string,
): [string, string, string] {
  const want = search.trim();
  const at = want ? text.toLowerCase().indexOf(want.toLowerCase()) : -1;
  return at < 0
    ? [text, "", ""]
    : [
        text.slice(0, at),
        text.slice(at, at + want.length),
        text.slice(at + want.length),
      ];
}

/** matching are the options whose label or detail holds search, those whose
 * label starts with it first. */
export function matching<T extends { label: string; detail?: string }>(
  options: T[],
  search: string,
) {
  const want = search.trim().toLowerCase();
  if (!want) return options;
  const at = (o: T) => o.label.toLowerCase().indexOf(want);
  return [
    ...options.filter((o) => at(o) === 0),
    ...options.filter((o) => at(o) > 0),
    ...options.filter(
      (o) => at(o) < 0 && o.detail?.toLowerCase().includes(want),
    ),
  ];
}
