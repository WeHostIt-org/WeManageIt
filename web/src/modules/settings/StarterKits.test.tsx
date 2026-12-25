import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { assert, test } from "../observe/lib/testing";
import { renderToStaticMarkup } from "react-dom/server";
import type { Starter } from "../hosthealth/model";
import { KitRow, missingRules, starterKits } from "./StarterKits";

const core = (path: string) =>
  readFileSync(resolve(process.cwd(), "../internal/modules", path), "utf8");

test("every kit names a dashboard, rules and a template Core has", () => {
  const rules = core("observability/hosthealth.go");
  const templates = core("templates/builtin.json");
  for (const kit of starterKits) {
    assert.ok(core(`dashboards/templates/${kit.dashboard}.json`));
    for (const r of kit.rules) assert.ok(rules.includes(`{Key: "${r}"`), r);
    if (kit.template)
      assert.ok(templates.includes(`"title": "${kit.template}"`), kit.template);
  }
});

test("a kit offers only what is missing", () => {
  const [kit] = starterKits;
  const made = kit.rules.map(
    (key, i) => ({ key, ruleUid: i ? "x" : "" }) as Starter,
  );
  assert.deepEqual(missingRules(kit, made), [kit.rules[0]]);
  const row = (missing: string[], dashboard?: string) =>
    renderToStaticMarkup(
      <KitRow
        kit={kit}
        missing={missing}
        dashboard={dashboard}
        busy={false}
        onDashboard={() => {}}
        onRules={() => {}}
      />,
    );
  assert.match(row(["a", "b"]), /Add 2 Alert Rules/);
  assert.match(row([], "d1"), /Alert rules are in place/);
  assert.match(row([], "d1"), /href="#dashboard\/d1"/);
});
