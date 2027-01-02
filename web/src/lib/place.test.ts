import { assert, test } from "../modules/observe/lib/testing";
import {
  cameFrom,
  holdsOpen,
  keepPlace,
  opensIn,
  placeOf,
  setHere,
  type Place,
} from "./place";
import type { WorkspaceArea } from "./workspaces";

// A browser's history: entries, and where one is in them.
function entries() {
  const list: { state: unknown; url: string }[] = [{ state: null, url: "" }];
  let i = 0;
  return {
    list,
    go: (n: number) => void (i += n),
    get state() {
      return list[i].state;
    },
    pushState(state: unknown, _: string, url?: string | URL | null) {
      list.splice(i + 1, list.length, {
        state,
        url: String(url ?? list[i].url),
      });
      i++;
    },
    replaceState(state: unknown, _: string, url?: string | URL | null) {
      list[i] = { state, url: String(url ?? list[i].url) };
    },
  };
}

test("a page opens where the person is, or at home when they cannot be there", () => {
  const seen: WorkspaceArea[] = ["Work", "Infrastructure"];
  assert.equal(opensIn("Infrastructure", "Work", seen), "Work");
  assert.equal(opensIn("Infrastructure", "Observe", seen), "Infrastructure");
});

test("entries keep the place through filters, tabs and moves", () => {
  const h = entries();
  keepPlace(h);
  h.replaceState({ area: "Work" }, "", "#work/WMI-12");
  setHere("#work/WMI-12", "Issues");
  // A link to a server: still in Work, with the way back to the issue.
  h.pushState(null, "", "#server/s1/overview");
  const at: Place = {
    area: "Work",
    from: { hash: "#work/WMI-12", title: "WMI-12" },
  };
  assert.deepEqual(placeOf(h.state), at);
  setHere("#server/s1/overview", "edge-02");
  // The page writes its own tab, with an empty state.
  h.replaceState(null, "", "#server/s1/logs");
  h.pushState(null, "", "#server/s1/logs?q=x");
  assert.deepEqual(placeOf(h.state), at);
  // On to another page: back to the server, at the tab it was left on.
  h.pushState(null, "", "#container/s1/web/overview");
  assert.deepEqual(placeOf(h.state).from, {
    hash: "#server/s1/logs",
    title: "edge-02",
  });
  // Open in Infrastructure moves, and forgets the way back.
  h.pushState({ area: "Infrastructure", from: null }, "", "#server/s1/logs");
  assert.deepEqual(placeOf(h.state), { area: "Infrastructure" });
  h.go(-1);
  assert.equal(placeOf(h.state).area, "Work");
});

test("a page's own state stays beside the place", () => {
  const h = entries();
  keepPlace(h);
  h.replaceState({ area: "Work" }, "");
  h.pushState({ marketplacePlugin: "p1" }, "", "#Marketplace");
  assert.equal(
    (h.state as { marketplacePlugin: string }).marketplacePlugin,
    "p1",
  );
  assert.equal(placeOf(h.state).area, "Work");
  assert.equal(holdsOpen(h.state), true);
  // The sidebar's entry for the page alone has nothing open.
  h.pushState(null, "", "#Marketplace");
  assert.equal(holdsOpen(h.state), false);
});

test("two containers of one server are two pages; nonsense is no place", () => {
  setHere("#container/s1/web/overview", "web");
  assert.equal(cameFrom("#container/s1/db/overview")?.title, "web");
  assert.equal(cameFrom("#container/s1/web/logs"), undefined);
  assert.deepEqual(placeOf({ area: "Nowhere", from: { hash: 1 } }), {});
  assert.deepEqual(placeOf(null), {});
});
