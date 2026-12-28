import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import type { RelocatePreview, Stack } from "../../lib/api";
import {
  KeptDirectories,
  RelocatePlan,
  RelocateRow,
  RemoveOldDirectory,
} from "./Relocate";
import { downtime, relocatableServers, sizeText } from "./relocation";
import { emptyConfiguration } from "./StackConfiguration";

const plan = (over: Partial<RelocatePreview> = {}): RelocatePreview => ({
  source: "/opt/other/shop",
  destination: "/var/lib/wemanageit-agent/projects/shop",
  sizeBytes: 3 * 1024 * 1024 * 1024,
  files: 1200,
  freeBytes: 20 * 1024 * 1024 * 1024,
  downtimeSeconds: 80,
  containers: [
    { id: "1", name: "shop-web-1", service: "web", running: true },
    { id: "2", name: "shop-old-1", service: "old", running: false },
  ],
  moves: [{ kind: "bind", source: "/opt/other/shop/data", services: ["web"] }],
  stays: [
    { kind: "bind", source: "/srv/media", services: ["web"] },
    { kind: "volume", source: "cache", services: [] },
  ],
  blockers: [],
  warnings: [],
  ...over,
});

const stack = (over: Partial<Stack> = {}): Stack => ({
  id: "s1",
  environmentId: "e1",
  name: "shop",
  definition: "",
  updated: "",
  version: 1,
  configuration: emptyConfiguration(),
  ...over,
});

test("the preview shows what stops, moves and stays", () => {
  const html = renderToStaticMarkup(<RelocatePlan plan={plan()} />);
  for (const text of [
    "/opt/other/shop</code>",
    "/var/lib/wemanageit-agent/projects/shop",
    "3.0 GiB in 1,200 files",
    "20.0 GiB",
    "About 2 minutes",
    "<dd>shop-web-1</dd>",
    "Moves with the Directory",
    "/opt/other/shop/data",
    "Stays Where It Is",
    "/srv/media",
    "cache</code> (named volume)",
  ])
    assert.ok(html.includes(text), text);
  assert.ok(!html.includes('role="alert"'));
});

test("blockers and warnings are always shown", () => {
  const html = renderToStaticMarkup(
    <RelocatePlan
      plan={plan({
        freeBytes: -1,
        blockers: ["Not enough space"],
        warnings: ["The deploy command names the old directory"],
      })}
    />,
  );
  assert.ok(html.includes('role="alert"'));
  assert.ok(html.includes("<li>Not enough space</li>"));
  assert.ok(html.includes("The deploy command names the old directory."));
  assert.ok(html.includes("Unknown"));
});

test("a Stack in the list offers Relocate only where it applies", () => {
  const row = (over: Partial<Stack>, blocked = "") =>
    renderToStaticMarkup(
      <RelocateRow
        stack={stack(over)}
        blocked={blocked}
        onRelocate={() => {}}
      />,
    );
  assert.equal(row({}), "");
  const html = row({ relocatable: true });
  assert.ok(html.includes('aria-label="Relocate shop…"'));
  assert.ok(!html.includes("disabled"));
  const down = row({ relocatable: true }, "edge cannot be reached.");
  assert.ok(/aria-describedby="relocate-blocked-s1" disabled=""/.test(down));
  assert.ok(
    down.includes(
      '<small id="relocate-blocked-s1">edge cannot be reached.</small>',
    ),
  );
});

test("a moved Stack names the directory it left until it is removed", () => {
  assert.equal(
    renderToStaticMarkup(
      <KeptDirectories stack={stack()} onRemove={() => {}} />,
    ),
    "",
  );
  const html = renderToStaticMarkup(
    <KeptDirectories
      stack={stack({
        keptDirectories: [{ path: "/opt/other/shop", movedAt: "", to: "/p" }],
      })}
      onRemove={() => {}}
    />,
  );
  assert.ok(
    html.includes("Old directory kept at <code>/opt/other/shop</code>"),
  );
  assert.ok(html.includes("Remove Old Directory…"));
});

test("removing asks for the path before it can be confirmed", () => {
  const html = renderToStaticMarkup(
    <RemoveOldDirectory
      stack={stack()}
      path="/opt/other/shop"
      onClose={() => {}}
      onQueued={() => {}}
    />,
  );
  assert.ok(html.includes("permanently deletes <code>/opt/other/shop</code>"));
  assert.ok(/<button class="danger" disabled="">/.test(html));
});

test("sizes, downtime and the Servers with Stacks to move", () => {
  assert.equal(sizeText(512), "512 B");
  assert.equal(sizeText(1536), "1.5 KiB");
  assert.equal(downtime({ downtimeSeconds: 0 }), "None");
  assert.equal(downtime({ downtimeSeconds: 21 }), "Under a minute");
  assert.equal(downtime({ downtimeSeconds: 60 }), "About 1 minute");
  assert.equal(downtime({ downtimeSeconds: 7000 }), "About 2 hours");
  const servers = relocatableServers(
    [
      stack({ id: "b", name: "b", relocatable: true }),
      stack({ id: "a", name: "a", relocatable: true }),
      stack({ id: "c", name: "c" }),
      stack({ id: "d", environmentId: "e2" }),
    ],
    [
      { id: "e1", name: "one" },
      { id: "e2", name: "two" },
    ],
  );
  assert.equal(
    servers.map((s) => s.name + s.stacks.map((x) => x.id).join("")).join(),
    "oneab",
  );
});
