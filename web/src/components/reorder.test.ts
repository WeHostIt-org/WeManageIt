// Everything that can be reordered by dragging must also move with buttons
// or a menu, which work with a keyboard and with a single tap or click
// (WCAG 2.5.7). This reads the source, so a new drag handle without them
// fails here.
import { assert, test } from "../modules/observe/lib/testing";
declare const require: (id: string) => any;
const fs = require("node:fs");
const path = require("node:path");

// Dragged, but not to reorder; each says what does the same without a drag.
const others: Record<string, RegExp> = {
  // A field is dropped into a parameter; Enter or a click inserts it.
  "NodeDetails.tsx": /onKeyDown/,
  // A node is dropped on the canvas; choosing it adds it.
  "NodePalette.tsx": /onClick/,
  // An epic is dropped on an initiative; "Put in" in its card's menu on the
  // epic board does the same, checked below.
  "Outline.tsx": /onParent/,
};
const moves =
  /Move (Up|Down|Left|Right|Earlier|Later|To)\b|aria-label=\{`Move /i;

const files = (dir: string): string[] =>
  fs
    .readdirSync(dir, { withFileTypes: true })
    .flatMap((e: any) =>
      e.isDirectory()
        ? files(path.join(dir, e.name))
        : /(?<!\.test)\.tsx$/.test(e.name)
          ? [path.join(dir, e.name)]
          : [],
    );

test("whatever is dragged also moves without dragging", () => {
  const dragged = files("src").filter((f) =>
    /\bdraggable(=|\s)[\s\S]*onDragStart=/.test(fs.readFileSync(f, "utf8")),
  );
  assert(dragged.length > 5, "found the drag handles");
  for (const f of dragged) {
    const need = others[path.basename(f)] ?? moves;
    assert(need.test(fs.readFileSync(f, "utf8")), `${f} only drags`);
  }
  assert(
    /label: `Put in /.test(
      fs.readFileSync("src/modules/work/Boards.tsx", "utf8"),
    ),
    "an epic changes initiative from its card's menu",
  );
});
