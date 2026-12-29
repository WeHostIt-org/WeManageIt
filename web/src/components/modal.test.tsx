import fs from "node:fs";
import path from "node:path";
import { assert, test } from "../modules/observe/lib/testing";

// A click outside a dialog closes it (components/ui.tsx). One that shows a
// key, link or secret once would lose it, so it says closeOnBackdrop={false}.
const once =
  /shown (only )?once|shows it only once|not (be )?shown again|cannot show it again|[Cc]opy (it|this|them|the \w+) now/;

function files(dir: string): string[] {
  return fs
    .readdirSync(dir, { withFileTypes: true })
    .flatMap((f) =>
      f.isDirectory()
        ? files(path.join(dir, f.name))
        : /(?<!\.test)\.tsx$/.test(f.name)
          ? [path.join(dir, f.name)]
          : [],
    );
}

test("dialogs that show something once stay open on a click outside", () => {
  const missing: string[] = [];
  for (const file of files(path.join(process.cwd(), "src"))) {
    const text = fs.readFileSync(file, "utf8");
    for (const m of text.matchAll(/<Modal\b[\s\S]*?<\/Modal>/g)) {
      const head = m[0].slice(0, m[0].search(/[^=]>/) + 2);
      if (
        once.test(m[0].replace(/\s+/g, " ")) &&
        !head.includes("closeOnBackdrop={")
      )
        missing.push(
          `${path.relative(process.cwd(), file)}:${text.slice(0, m.index).split("\n").length}`,
        );
    }
  }
  assert.deepEqual(missing, []);
});
