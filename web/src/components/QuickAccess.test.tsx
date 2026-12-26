import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../modules/observe/lib/testing";
import { PinView, StarView } from "./QuickAccessStar";
import { pinCandidate } from "../lib/pinview";
import { QuickAccessPanel } from "./QuickAccessMenu";
import {
  groupEntries,
  type QuickAccessEntry,
  type QuickAccessList,
} from "../lib/quickaccess";
import type { SectionView } from "../lib/sections";
import { pageAreas, type Page } from "../lib/workspaces";

const html = (el: React.ReactElement) => renderToStaticMarkup(el);
const none: SectionView = { hidden: [], sidebarCollapsed: false, locks: {} };
const all = Object.keys(pageAreas) as Page[];
const entry = (
  id: string,
  pageKey: string,
  position: number,
  label = "",
): QuickAccessEntry => ({
  id,
  kind: "page",
  pageKey,
  position,
  label,
  createdAt: "2026-12-09T10:00:00Z",
});
const panel = (list: QuickAccessList, offered = all) =>
  html(
    <QuickAccessPanel
      id="qa"
      panelRef={{ current: null }}
      list={list}
      groups={groupEntries(list, none, offered)}
      recent={[
        {
          hash: "Containers",
          title: "Containers",
          kind: "Infrastructure",
          at: 1,
        },
      ]}
      view={none}
      onClose={() => {}}
    />,
  );

test("the star is a toggle button named for its action", () => {
  const off = html(
    <StarView page="Servers" starred={false} onToggle={() => {}} />,
  );
  assert.match(
    off,
    /<button type="button" class="page-star" aria-pressed="false"/,
  );
  assert.match(off, /aria-label="Add Servers to Quick Access"/);
  assert.match(off, /fill="none"/);
  // A status line announces the change.
  assert.match(off, /class="sr-only" role="status" aria-live="polite"/);
  const on = html(
    <StarView
      page="Servers"
      starred
      said="Added Servers to Quick Access"
      onToggle={() => {}}
    />,
  );
  assert.match(on, /class="page-star starred" aria-pressed="true"/);
  assert.match(on, /aria-label="Remove Servers from Quick Access"/);
  // Starred is a filled shape, not only a colour.
  assert.match(on, /fill="currentColor"/);
  assert.match(on, />Added Servers to Quick Access<\/span>/);
  // Never disabled, so focus stays on it while it saves.
  assert.doesNotMatch(
    html(<StarView page="Servers" starred busy onToggle={() => {}} />),
    /disabled/,
  );
});

test("the menu is a labelled dialog grouped by workspace, with Recent", () => {
  const out = panel({
    items: [
      entry("e", "observe/explore", 0),
      entry("s", "infrastructure/servers", 0, "Fleet"),
      entry("c", "infrastructure/containers", 1),
    ],
    limit: 100,
    recent: 5,
  });
  assert.match(out, /role="dialog" aria-modal="true" aria-labelledby="[^"]+"/);
  assert.match(out, /<h2 id="[^"]+">Quick Access<\/h2>/);
  assert.match(out, /3 of 100/);
  assert.match(out, /aria-label="Search Quick Access"/);
  // Infrastructure comes before Observe, as in the workspace list.
  assert.ok(out.indexOf(">Infrastructure</h3>") < out.indexOf(">Observe</h3>"));
  assert.ok(out.indexOf(">Fleet<") < out.indexOf(">Containers<"));
  // A renamed entry still says which page it opens.
  assert.match(
    out,
    /href="#Servers"><span class="qa-title">Fleet<\/span><small>Servers<\/small>/,
  );
  // Every action is a named button; the first cannot move up, the last
  // cannot move down, and both stay focusable.
  assert.match(out, /aria-label="Rename Fleet"/);
  assert.match(
    out,
    /aria-label="Move Fleet Up" title="Move Up" aria-disabled="true"/,
  );
  assert.match(
    out,
    /aria-label="Move Containers Down" title="Move Down" aria-disabled="true"/,
  );
  assert.match(out, /aria-label="Remove Explore from Quick Access"/);
  assert.match(out, /draggable="true"/);
  assert.match(out, /aria-label="Recent"[\s\S]*href="#Containers"/);
  assert.match(out, /role="status" aria-live="polite"/);
});

test("an entry the person cannot open says Unavailable in words", () => {
  const out = panel(
    { items: [entry("e", "observe/explore", 0)], limit: 100, recent: 5 },
    ["Servers"],
  );
  assert.match(out, /qa-entry unavailable/);
  assert.match(out, /<small class="qa-unavailable">Unavailable<\/small>/);
  assert.doesNotMatch(out, /href="#observe\/explore"/);
  assert.match(out, /aria-label="Remove Explore from Quick Access"/);
});

test("the empty menu says how to add a page", () => {
  const out = html(
    <QuickAccessPanel
      id="qa"
      panelRef={{ current: null }}
      list={{ items: [], limit: 100, recent: 5 }}
      groups={[]}
      recent={[]}
      view={none}
      onClose={() => {}}
    />,
  );
  assert.match(out, /No Favourites Yet/);
  assert.match(
    out,
    /Select the star beside a page, Stack, container or Server/,
  );
  assert.match(out, /0 of 100/);
  // Nothing to search yet; Close is still there.
  assert.doesNotMatch(out, /type="search"/);
  assert.match(out, /aria-label="Close Quick Access"/);
});

test("Pin This View is a toggle; its form has a labelled, editable label", () => {
  const candidate = pinCandidate("#server/e1/overview", {
    detailName: "Authentik Postgres",
  })!;
  const open = html(<PinView candidate={candidate} startOpen />);
  assert.match(open, /aria-pressed="false"/);
  assert.match(open, /aria-label="Pin This View"/);
  assert.match(open, /aria-expanded="true"/);
  assert.match(open, /role="dialog" aria-label="Pin This View"/);
  assert.match(open, /<label for="[^"]+">Label<\/label><input id="[^"]+"/);
  assert.match(open, /value="Authentik Postgres"/);
  assert.match(open, />Pin View<\/button>/);
  const pinned = html(
    <PinView
      candidate={candidate}
      pinned={{
        id: "v1",
        kind: "view",
        pageKey: candidate.pageKey,
        href: candidate.href,
        label: "Authentik Postgres",
        position: 0,
        createdAt: "2026-12-09T10:00:00Z",
      }}
    />,
  );
  assert.match(pinned, /aria-pressed="true"/);
  assert.match(pinned, /aria-label="Remove This View from Quick Access"/);
  assert.match(pinned, /fill="currentColor"/);
  assert.doesNotMatch(pinned, /role="dialog"/);
});

test("a pinned view in the menu says so in words, not only with its pin", () => {
  const out = panel({
    items: [
      {
        ...entry("v", "observe/explore", 0, "Core Latency"),
        kind: "view",
        href: "#observe/explore?queries=%5B%7B%22expr%22%3A%22up%22%7D%5D",
      },
    ],
    limit: 100,
    recent: 5,
  });
  assert.match(out, /class="[^"]*\bqa-pin"/);
  assert.match(out, /<span class="sr-only">Pinned View: <\/span>Core Latency/);
});
