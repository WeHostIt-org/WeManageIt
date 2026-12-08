import { assert, test } from "../modules/observe/lib/testing";
import spec from "../modules/wiki/catalog-spec.json";
import {
  headingAnchor,
  helpLink,
  helpTarget,
  helpTopics,
  pageGuides,
  type HelpTopic,
} from "./help-docs";

declare const require: (id: string) => any;
const fs = require("node:fs"),
  path = require("node:path"),
  cwd: string = require("node:process").cwd();
const web = [cwd, path.join(cwd, "web")].find((d: string) =>
  fs.existsSync(path.join(d, "src", "lib", "help-docs.ts")),
);
const docsDir = path.join(web, "..", "docs");

// anchorsOf lists a guide's heading anchors, as the Wiki makes them.
const anchorCache = new Map<string, Set<string> | null>();
function anchorsOf(file: string): Set<string> | null {
  if (anchorCache.has(file)) return anchorCache.get(file)!;
  // The introduction is the repository's README.
  const full =
    file === "README.md"
      ? path.join(docsDir, "..", file)
      : path.join(docsDir, file);
  let found: Set<string> | null = null;
  if (fs.existsSync(full)) {
    found = new Set();
    let fence = false;
    for (const l of fs.readFileSync(full, "utf8").split(/\r?\n/)) {
      if (/^\s{0,3}(```|~~~)/.test(l)) fence = !fence;
      else if (!fence) {
        const m = l.match(/^ {0,3}#{1,6}\s+(.*?)\s*#*\s*$/);
        if (m) found.add(headingAnchor(m[1]));
      }
    }
  }
  anchorCache.set(file, found);
  return found;
}
const excluded = new Set(spec.exclude as string[]);

// problems lists every mapping that points at a guide or heading that does
// not exist, or at a guide the Wiki does not show.
function problems(topics: Record<string, HelpTopic>, pages: typeof pageGuides) {
  const out: string[] = [];
  const check = (where: string, file: string, heading?: string) => {
    const anchors = anchorsOf(file);
    if (!anchors) out.push(`${where}: docs/${file} does not exist`);
    else if (excluded.has(file))
      out.push(`${where}: docs/${file} is not in the Wiki`);
    else if (heading && !anchors.has(headingAnchor(heading)))
      out.push(`${where}: docs/${file} has no heading "${heading}"`);
  };
  for (const [k, t] of Object.entries(topics))
    check(`topic ${k}`, t.file, t.heading);
  for (const [p, file] of Object.entries(pages)) check(`page ${p}`, file);
  return out;
}

// usesIn finds every help topic and section the source names: HelpTip's
// doc and section, and helpDoc on SectionTitle and Field.
function usesIn(dir: string) {
  const out: { where: string; doc: string; section?: string }[] = [];
  for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
    const p = path.join(dir, e.name);
    if (e.isDirectory()) out.push(...usesIn(p));
    else if (/\.tsx$/.test(e.name) && !/\.test\./.test(e.name)) {
      const src: string = fs.readFileSync(p, "utf8");
      for (const m of src.matchAll(
        /<(HelpTip|SectionTitle|Field)\b[^>]*?>/gs,
      )) {
        const doc = m[0].match(/\b(?:doc|helpDoc)="([^"]+)"/)?.[1];
        const section = m[0].match(/\bsection="([^"]+)"/)?.[1];
        if (doc)
          out.push({
            where: path.relative(web, p) + ` (${m[1]})`,
            doc,
            section,
          });
      }
    }
  }
  return out;
}

test("every help topic and page guide points at a guide and heading", () => {
  assert.deepEqual(problems(helpTopics, pageGuides), []);
});

test("every help text names a topic and section that exist", () => {
  const uses = usesIn(path.join(web, "src"));
  assert.ok(uses.length > 500, `found ${uses.length} help texts with a topic`);
  const bad: string[] = [];
  const topics = helpTopics as Record<string, HelpTopic>;
  for (const u of uses) {
    const t = topics[u.doc];
    if (!t) bad.push(`${u.where}: no help topic "${u.doc}"`);
    else if (u.section && !anchorsOf(t.file)?.has(headingAnchor(u.section)))
      bad.push(`${u.where}: docs/${t.file} has no heading "${u.section}"`);
  }
  assert.deepEqual(bad, []);
});

test("the check fails on a missing guide or heading", () => {
  assert.deepEqual(
    problems(
      {
        gone: { file: "NO-SUCH-GUIDE.md" },
        wrong: { file: "AUDIT.md", heading: "No Such Heading" },
        hidden: { file: "FEATURE-CHECKLIST.md" },
      },
      { Nowhere: "ALSO-MISSING.md" },
    ),
    [
      "topic gone: docs/NO-SUCH-GUIDE.md does not exist",
      'topic wrong: docs/AUDIT.md has no heading "No Such Heading"',
      "topic hidden: docs/FEATURE-CHECKLIST.md is not in the Wiki",
      "page Nowhere: docs/ALSO-MISSING.md does not exist",
    ],
  );
});

test("a help text links to its topic's section, else the page's guide", () => {
  assert.equal(helpLink("settings.audit"), "#wiki/audit");
  assert.equal(helpLink("fleets", "Edge jobs"), "#wiki/fleets/edge-jobs");
  // A topic's own heading, unless the help text names a section.
  assert.equal(helpLink("settings.agent-trust"), "#wiki/tls/agent-trust");
  // No topic: the open page's guide.
  assert.deepEqual(helpTarget(undefined, undefined, "Containers"), {
    file: "CONTAINERS.md",
    heading: undefined,
  });
  assert.equal(
    helpLink(undefined, undefined, "Settings"),
    "#wiki/configuration",
  );
  // A page with no guide: the help and accessibility guide.
  assert.equal(
    helpLink(undefined, undefined, "No Such Page"),
    "#wiki/accessibility",
  );
  assert.equal(
    headingAnchor("Forwarding to Syslog and SIEM"),
    "forwarding-to-syslog-and-siem",
  );
});
