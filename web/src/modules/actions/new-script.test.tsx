// New Script opens whatever state the script runtimes are in, and an empty
// list offers each action once. tests/browse-first.mjs clicks through both.
import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import { readOf } from "../../lib/liststate-testing";
import type { Read } from "../../lib/liststate";
import NewScript, {
  blank,
  RuntimesDialog,
  type RuntimeInfo,
} from "./NewScript";
import ScriptExplorer, { type ListedState } from "./ScriptExplorer";

(globalThis as { localStorage?: unknown }).localStorage ??= {
  getItem: () => null,
  setItem: () => {},
  removeItem: () => {},
};
const nothing = () => {};
const info: RuntimeInfo = {
  declarations: "",
  denoVersion: "2",
  runtimes: [
    {
      id: "deno",
      label: "TypeScript (Deno)",
      kind: "deno",
      language: "typescript",
      template: "",
    },
  ],
  dialects: [],
  ecosystems: [],
  workflow: "",
};
const dialog = (runtime: Read<RuntimeInfo>, copy = false) =>
  renderToStaticMarkup(
    <NewScript
      from={copy ? { ...blank, name: "report" } : undefined}
      runtime={runtime}
      folders={null}
      folder=""
      servers={[]}
      secrets={[]}
      languages={[]}
      onCompare={nothing}
      onClose={nothing}
      onCreate={nothing}
    />,
  );
const create = /<button class="primary"( disabled="")?>/;

test("New Script shows its form while the runtimes load", () => {
  const out = dialog(readOf<RuntimeInfo>({ loading: true }), true);
  assert.match(out, /Copy report/);
  assert.match(out, /value="report_copy"/);
  assert.match(out, /Loading script runtimes…/);
  assert.doesNotMatch(out, /Retry/);
  assert.equal(create.exec(out)?.[1], ' disabled=""');
});

test("New Script says why the runtimes failed, with Retry", () => {
  const out = dialog(readOf<RuntimeInfo>({ error: new Error("Down") }));
  assert.match(out, /New Script/);
  assert.match(out, /role="alert"[^>]*>Down/);
  assert.match(out, /Retry/);
});

test("Retry shows that it is trying again", () => {
  const out = dialog(
    readOf<RuntimeInfo>({ error: new Error("Down"), loading: true }),
  );
  assert.match(out, /Loading script runtimes…/);
  assert.doesNotMatch(out, /role="alert"/);
});

test("New Script can create once the runtimes are read", () => {
  const out = dialog(readOf<RuntimeInfo>({ data: info }), true);
  assert.match(out, /TypeScript \(Deno\)/);
  assert.doesNotMatch(out, /Loading script runtimes|Retry/);
  assert.ok(create.test(out));
  assert.equal(create.exec(out)?.[1], undefined);
});

test("Import opens without the runtimes too", () => {
  const out = renderToStaticMarkup(
    <RuntimesDialog
      title="Import Scripts From Windmill"
      read={readOf<RuntimeInfo>({ error: new Error("Down") })}
      onClose={nothing}
    />,
  );
  assert.match(out, /Import Scripts From Windmill[\s\S]*Down[\s\S]*Retry/);
});

const explorer = (listed: ListedState, offers = false) =>
  renderToStaticMarkup(
    <ScriptExplorer
      scripts={[]}
      folders={null}
      listed={listed}
      onOpen={nothing}
      onNew={offers ? nothing : undefined}
      onImport={offers ? nothing : undefined}
    />,
  );

test("an empty list leaves New Script and Import to the welcome", () => {
  const out = explorer("ready");
  assert.match(out, /No scripts in this workspace yet/);
  assert.doesNotMatch(out, /<button/);
  // With a new script open there is no welcome: one of each, above the list.
  assert.equal(explorer("ready", true).match(/<button/g)?.length, 2);
});

test("a list not read yet, or that failed, is not called empty", () => {
  assert.match(explorer("loading"), /Loading scripts…/);
  assert.match(explorer("failed"), /could not be loaded[\s\S]*Retry/);
  for (const s of ["loading", "failed"] as const)
    assert.doesNotMatch(explorer(s), /No scripts in this workspace/);
});
