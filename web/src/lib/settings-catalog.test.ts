import { assert, test } from "../modules/observe/lib/testing";
import {
  findSettings,
  isSettingsHash,
  leavesSettings,
  paletteSettings,
  parseSettingsHash,
  resolveSettingsRoute,
  settingsCategories,
  settingsHash,
  visibleCategories,
} from "./settings-catalog";
import { pageAreas } from "./workspaces";

const admin = { admin: true },
  viewer = { admin: false };

// Routes

test("a category link round-trips, with and without a card", () => {
  assert.equal(settingsHash("security"), "#settings/security");
  assert.equal(
    settingsHash("security", "https"),
    "#settings/security?card=https",
  );
  assert.deepEqual(parseSettingsHash("#settings/security"), {
    category: "security",
  });
  assert.deepEqual(parseSettingsHash("#settings/security?card=https"), {
    category: "security",
    card: "https",
  });
});

test("#settings, the older #Settings and other pages", () => {
  assert.ok(isSettingsHash("#settings"));
  assert.ok(isSettingsHash("#Settings"));
  assert.ok(isSettingsHash("#settings/account"));
  assert.ok(!isSettingsHash("#Settingsx"));
  assert.ok(!isSettingsHash("#Security"));
  assert.deepEqual(parseSettingsHash("#Settings"), { category: "" });
  assert.deepEqual(parseSettingsHash("#Alerts"), { category: "" });
  assert.deepEqual(parseSettingsHash("#Settings?focus=container-removal"), {
    category: "access",
    card: "containers",
  });
});

test("#settings opens General for administrators, Your Account for others", () => {
  assert.deepEqual(resolveSettingsRoute({ category: "" }, admin), {
    category: "general",
    denied: false,
  });
  assert.deepEqual(resolveSettingsRoute({ category: "" }, viewer), {
    category: "account",
    denied: false,
  });
});

test("an unknown category falls back quietly; a forbidden one says so", () => {
  assert.deepEqual(resolveSettingsRoute({ category: "nope" }, admin), {
    category: "general",
    denied: false,
  });
  assert.deepEqual(resolveSettingsRoute({ category: "security" }, viewer), {
    category: "account",
    denied: true,
  });
});

test("a card is kept only when it is in the category and visible", () => {
  assert.deepEqual(
    resolveSettingsRoute({ category: "security", card: "https" }, admin),
    { category: "security", card: "https", denied: false },
  );
  assert.deepEqual(
    resolveSettingsRoute({ category: "security", card: "mail" }, admin),
    { category: "security", denied: false },
  );
  // People is an administrator's card in a category everyone sees.
  assert.deepEqual(
    resolveSettingsRoute({ category: "access", card: "people" }, viewer),
    { category: "access", denied: false },
  );
});

test("moving between cards of one category is not leaving it", () => {
  assert.ok(
    !leavesSettings("#settings/security", "#settings/security?card=https"),
  );
  assert.ok(leavesSettings("#settings/security", "#settings/platform"));
  assert.ok(leavesSettings("#settings/security", "#Alerts"));
});

// Role visibility

test("administrators see all nine categories in order", () => {
  assert.deepEqual(
    visibleCategories(admin).map((c) => c.title),
    [
      "General",
      "Your Account",
      "People & Access",
      "Security",
      "Notifications",
      "Flows",
      "Observability",
      "Search",
      "Updates & Platform",
    ],
  );
});

test("everyone else sees Your Account, and only Access Boundaries under People & Access", () => {
  const seen = visibleCategories(viewer);
  assert.deepEqual(
    seen.map((c) => c.slug),
    ["account", "access"],
  );
  assert.deepEqual(
    seen[1].cards.map((c) => c.id),
    ["boundaries"],
  );
  // Identity & access links are for administrators.
  assert.equal(seen[1].elsewhere.length, 0);
  assert.deepEqual(
    seen[0].elsewhere.map((e) => e.page),
    ["My on-call"],
  );
});

// Filter

test("a Flow setting finds its card under Flows", () => {
  const [first] = findSettings("binary data", admin);
  assert.equal(first.kind === "card" && first.category, "flows");
});

test("a field label finds its card, in its category", () => {
  const [first] = findSettings("smtp host", admin);
  assert.deepEqual(first, {
    kind: "card",
    category: "notifications",
    categoryTitle: "Notifications",
    card: "mail",
    title: "Mail Server",
    field: "SMTP Host",
    score: first.score,
  });
});

test("a card's title outranks a field that mentions the same words", () => {
  const found = findSettings("access", admin).filter((m) => m.kind === "card");
  assert.equal(found[0].kind === "card" && found[0].card, "containers");
});

test("the filter finds settings on other pages, after cards", () => {
  const found = findSettings("terminal", admin);
  const away = found.find((m) => m.kind === "elsewhere");
  assert.ok(away && away.kind === "elsewhere" && away.page === "Terminals");
  const firstAway = found.findIndex((m) => m.kind === "elsewhere");
  assert.ok(found.slice(firstAway).every((m) => m.kind === "elsewhere"));
});

test("the filter leaves out what a person cannot see", () => {
  assert.deepEqual(findSettings("smtp", viewer), []);
  assert.deepEqual(findSettings("groups", viewer), []);
  const mine = findSettings("password", viewer);
  assert.ok(mine.some((m) => m.kind === "card" && m.card === "password"));
  assert.ok(!mine.some((m) => m.kind === "card" && m.card === "people"));
});

test("an empty query finds nothing", () => {
  assert.deepEqual(findSettings("   ", admin), []);
});

// The registry itself

test("card ids are unique and every link names a real page", () => {
  const ids = settingsCategories.flatMap((c) => c.cards.map((x) => x.id));
  assert.equal(new Set(ids).size, ids.length);
  for (const c of settingsCategories)
    for (const e of c.elsewhere)
      assert.ok(Object.hasOwn(pageAreas, e.page), e.page + " is not a page");
});

test("the palette lists each category and each card, linked to it", () => {
  const p = paletteSettings();
  assert.ok(
    p.some(
      (e) =>
        e.title === "Security" && e.category === "security" && !("card" in e),
    ),
  );
  const mail = p.find((e) => "card" in e && e.card === "mail");
  assert.ok(mail && mail.category === "notifications" && mail.admin);
  assert.ok(mail!.keywords.includes("smtp host"));
  const boundaries = p.find((e) => "card" in e && e.card === "boundaries");
  assert.equal(boundaries?.admin, false);
});
