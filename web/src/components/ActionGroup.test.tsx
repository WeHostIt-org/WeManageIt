import { renderToStaticMarkup } from "react-dom/server";
import { Trash2 } from "lucide-react";
import { assert, test } from "../modules/observe/lib/testing";
import { targetScope, targetTitle } from "../lib/target";
import ActionGroup, { DangerGroup, arrangeActions } from "./ActionGroup";
import { ConfirmView } from "./ConfirmDialog";
import RowMenu, { MenuItems, menuName, splitActions } from "./RowMenu";
import { ContextLine } from "./StickyContext";
import { ResourceHeader } from "./workspace";

const html = (el: React.ReactElement) => renderToStaticMarkup(el);
const act = (label: string, danger = false) => ({
  label,
  danger,
  onSelect: () => {},
});
const long = "a".repeat(120);

test("at most two routine actions show, destructive ones never do", () => {
  const { buttons, menu } = arrangeActions(
    [act("Delete", true), act("Sync"), act("Deploy"), act("Edit")],
    [act("Move")],
  );
  assert.deepEqual(
    buttons.map((a) => a.label),
    ["Sync", "Deploy"],
  );
  assert.deepEqual(
    menu.map((a) => a.label),
    ["Edit", "Move", "Delete"],
  );
});

test("the buttons are labelled and named after their target", () => {
  const out = html(
    <ActionGroup
      target="web"
      main={[act("Restart"), act("Logs")]}
      more={[act("Remove", true)]}
    />,
  );
  assert.match(out, /aria-label="Restart web"[^>]*>.*?Restart/);
  assert.match(out, /aria-label="Logs web"/);
  assert.match(out, /aria-label="More actions for web" aria-haspopup="menu"/);
  // The destructive action is not on the page until the menu opens.
  assert.doesNotMatch(out, /Remove/);
  // A page header names its target already, and its menu shows the word.
  const header = html(
    <ActionGroup
      target="web"
      variant="header"
      main={[act("Start")]}
      more={[act("Delete", true)]}
    />,
  );
  assert.doesNotMatch(header, /aria-label="Start/);
  assert.match(header, /aria-label="More actions for web"[^>]*>.*?More/);
});

test("the menu puts destructive actions last, after a separator", () => {
  assert.deepEqual(
    splitActions([act("Stop", true), act("Edit")]).danger.map((a) => a.label),
    ["Stop"],
  );
  const out = html(
    <MenuItems
      actions={[act("Remove", true), act("Edit"), act("Duplicate")]}
      close={() => {}}
    />,
  );
  const order = [
    "Edit",
    "Duplicate",
    'role="separator"',
    'class="destructive"',
    "Remove",
  ].map((s) => out.indexOf(s));
  assert.ok(order.every((at, i) => at > (order[i - 1] ?? -1)));
  assert.equal(out.match(/role="menuitem"/g)?.length, 3);
  // Nothing to separate from: no separator.
  assert.doesNotMatch(
    html(<MenuItems actions={[act("Remove", true)]} close={() => {}} />),
    /separator/,
  );
});

test("an unavailable menu action keeps its reason with it", () => {
  const out = html(
    <MenuItems
      actions={[
        {
          ...act("Remove", true),
          icon: Trash2,
          disabled: true,
          reason: "Removal is off",
          showReason: true,
          reasonLink: "#settings",
        },
      ]}
      close={() => {}}
    />,
  );
  const id = out.match(/aria-describedby="([^"]+)"/)?.[1];
  assert.ok(id);
  assert.match(out, /aria-disabled="true"/);
  assert.ok(out.includes(`<small id="${id}" class="menu-hint">`));
  assert.match(out, /href="#settings"[^>]*>Removal is off/);
});

test("a menu's name reads once, however its label is worded", () => {
  assert.equal(menuName("web"), "Actions for web");
  assert.equal(menuName("Actions for web"), "Actions for web");
  assert.equal(menuName("More actions for web"), "More actions for web");
  assert.equal(menuName("More for web"), "More actions for web");
  assert.equal(html(<RowMenu label="web" actions={[]} />), "");
});

test("a toolbar's destructive buttons are a named group", () => {
  assert.match(
    html(
      <DangerGroup>
        <button className="danger">Delete</button>
      </DangerGroup>,
    ),
    /class="danger-group" role="group" aria-label="Destructive actions"/,
  );
});

test("a destructive question names its target, count and place", () => {
  const one = { kind: "Container", names: ["web"], on: "edge" };
  assert.equal(targetTitle("Remove", one), "Remove Container “web”?");
  assert.equal(targetScope(one), "Affects 1 container on edge.");
  const some = {
    kind: "Item",
    names: ["a", "b", "c"],
    within: "/srv",
    on: "edge",
  };
  assert.equal(targetTitle("Delete", some), "Delete 3 Items?");
  assert.equal(targetScope(some), "Affects 3 items in /srv on edge.");
  assert.equal(
    targetTitle("Delete", { ...some, kind: "Policy", plural: "Policies" }),
    "Delete 3 Policies?",
  );
  // Without a place the title says it all.
  assert.equal(targetScope({ kind: "Key", names: ["k"] }), "");
});

test("the dialog shows the scope and is described by it", () => {
  const out = html(
    <ConfirmView
      title={targetTitle("Remove", { kind: "Container", names: [long] })}
      target={{ kind: "Container", names: [long], on: "edge" }}
      body="Its volumes stay."
      confirmLabel="Remove"
      danger
      onAnswer={() => {}}
    />,
  );
  const id = out.match(/aria-describedby="([^"]+)"/)?.[1];
  assert.ok(id && out.includes(long));
  assert.ok(
    out.includes(
      `<div id="${id}"><p class="confirm-target">Affects 1 container on edge.</p><p class="confirm-body">Its volumes stay.</p></div>`,
    ),
  );
});

test("a resource's page carries the sticky context, other pages do not", () => {
  const crumbs = [{ label: "Servers" }, { label: "edge" }, { label: "web" }];
  const out = html(
    <ResourceHeader title="web" kind="Container" crumbs={crumbs} />,
  );
  assert.match(out, /<\/header><div class="context-bar" aria-hidden="true">/);
  assert.doesNotMatch(html(<ResourceHeader title="Backups" />), /context-bar/);
});

test("the sticky context names the target and where it is", () => {
  const out = html(
    <ContextLine title={long} kind="Container" where={["Servers", "edge"]} />,
  );
  assert.match(out, /title="Servers \/ edge">Servers \/ edge \//);
  // A long name is cut by CSS; its title has all of it.
  assert.ok(out.includes(`<strong title="${long}">${long}</strong>`));
  assert.match(out, /class="kind-tag">Container/);
});
