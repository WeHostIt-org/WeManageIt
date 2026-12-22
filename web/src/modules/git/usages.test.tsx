import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import {
  DeleteUsages,
  UsageList,
  inUse,
  usageGroups,
  usageSummary,
  usagesFrom,
  type Usages,
} from "./Usages";
import { DeleteDialog } from "./GitIntegration";

const stacks = Array.from({ length: 42 }, (_, i) => ({
  kind: "stack",
  id: "s" + i,
  name: "stack-" + String(i).padStart(2, "0"),
  detail: "edge",
  route: "#stack/s" + i + "/overview",
}));
const checkouts = Array.from({ length: 6 }, (_, i) => ({
  kind: "checkout",
  id: "c" + i,
  name: "checkout-" + i,
  route: "#Checkouts",
}));
const komodo: Usages = { items: [...checkouts, ...stacks], hidden: 0 };

test("summary counts each kind, Stacks first", () => {
  assert.equal(usageSummary(komodo), "Used by 42 Stacks and 6 Checkouts");
  assert.equal(
    usageSummary({ items: [stacks[0]], hidden: 2 }),
    "Used by 1 Stack and 2 items you can't view",
  );
  assert.equal(usageSummary({ items: [], hidden: 0 }), "");
  assert.deepEqual(
    usageGroups(komodo).map((g) => [g.label, g.items.length]),
    [
      ["Stacks", 42],
      ["Checkouts", 6],
    ],
  );
});

test("hidden items keep a delete blocked", () => {
  assert.equal(inUse({ items: [], hidden: 1 }), true);
  assert.equal(inUse({ items: [], hidden: 0 }), false);
  assert.equal(inUse(null), false);
});

test("a refused delete's usages are read from the error body", () => {
  const e = Object.assign(new Error("used"), {
    status: 409,
    body: { error: "used", usages: komodo },
  });
  assert.equal(usagesFrom(e), komodo);
  assert.equal(usagesFrom(new Error("other")), null);
});

test("the list groups by kind and links each item", () => {
  const html = renderToStaticMarkup(<UsageList usages={komodo} />);
  assert.match(html, /<h3>Stacks \(42\)<\/h3>/);
  assert.match(html, /<h3>Checkouts \(6\)<\/h3>/);
  assert.match(html, /<a href="#stack\/s0\/overview">stack-00<\/a>/);
  assert.match(html, /<a href="#Checkouts">checkout-0<\/a>/);
  assert.match(html, /34 more Stacks/);
  assert.ok(html.indexOf("Stacks (42)") < html.indexOf("Checkouts (6)"));
  const hidden = renderToStaticMarkup(
    <UsageList usages={{ items: [], hidden: 3 }} />,
  );
  assert.match(hidden, /3 items you can&#x27;t view/);
});

test("the delete dialog says deploys would break", () => {
  const html = renderToStaticMarkup(
    <DeleteUsages what="repository" usages={komodo} error="" />,
  );
  assert.match(html, /Used by 42 Stacks and 6 Checkouts\./);
  assert.match(html, /would break their next deploy/);
  const free = renderToStaticMarkup(
    <DeleteUsages
      what="repository"
      usages={{ items: [], hidden: 0 }}
      error=""
    />,
  );
  assert.match(free, /Nothing uses this repository/);
});

test("Delete stays off until the usages are known", () => {
  const html = renderToStaticMarkup(
    <DeleteDialog
      of="repositories"
      id="r1"
      name="git.example.com_docker-compose_files"
      onClose={() => undefined}
      onDeleted={() => undefined}
    />,
  );
  assert.match(
    html,
    /Delete Git Repository “git\.example\.com_docker-compose_files”\?/,
  );
  assert.match(html, /Checking what uses this repository/);
  assert.match(
    html,
    /<button class="danger" disabled="">Delete Repository<\/button>/,
  );
});

test("Delete stays off while anything uses it", () => {
  const props = {
    of: "repositories" as const,
    id: "r1",
    name: "git.example.com_docker-compose_files",
    onClose: () => undefined,
    onDeleted: () => undefined,
  };
  const used = renderToStaticMarkup(<DeleteDialog {...props} known={komodo} />);
  assert.match(used, /Used by 42 Stacks and 6 Checkouts/);
  assert.match(
    used,
    /<button class="danger" disabled="">Delete Repository<\/button>/,
  );
  const hidden = renderToStaticMarkup(
    <DeleteDialog {...props} known={{ items: [], hidden: 1 }} />,
  );
  assert.match(hidden, /disabled="">Delete Repository/);
  const free = renderToStaticMarkup(
    <DeleteDialog {...props} known={{ items: [], hidden: 0 }} />,
  );
  assert.match(free, /<button class="danger">Delete Repository<\/button>/);
});
