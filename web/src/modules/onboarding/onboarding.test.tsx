import fs from "node:fs";
import path from "node:path";
import { renderToStaticMarkup } from "react-dom/server";
import { friendlyHash, pageAreas, type Page } from "../../lib/workspaces";
import { pageSection } from "../../lib/sections";
import { itemTexts, newsFor, quickCards, roleCards, stepsOf } from "./items";
import { byGoals, safeLink } from "./model";
import { english, languages, pickLanguage } from "./languages";
import { placeCard, words } from "./Tour";
import {
  coreTour,
  findTour,
  fromPlugin,
  linkedTour,
  offered,
  pagesTour,
  pageTours,
  pluginLink,
  pluginTour,
  stepsFor,
  targetsOf,
  tenantTour,
  translated,
  type Tour,
} from "./tours";
import { assert, test } from "../observe/lib/testing";

const src = path.resolve("src");
const read = (dir: string): string =>
  fs
    .readdirSync(dir, { withFileTypes: true })
    .map((e) =>
      e.isDirectory()
        ? read(path.join(dir, e.name))
        : /\.tsx$/.test(e.name) && !/\.test\./.test(e.name)
          ? fs.readFileSync(path.join(dir, e.name), "utf8")
          : "",
    )
    .join("\n");
const everything = () => true;
const all = (shown: (p: Page) => boolean = everything) => ({
  role: "admin",
  shown,
  serves: () => true,
});

test("every tour target exists in the source as a data-tour attribute", () => {
  const code = read(src);
  const known = new Set(
    [...code.matchAll(/data-tour="([^"]+)"/g)].map((m) => m[1]),
  );
  const goals = ["monitor", "containers", "backup", "automate", "secure"];
  const tours = [
    ...goals.map((g) => coreTour([g], everything)),
    pagesTour,
    ...pageTours,
  ];
  for (const t of tours)
    for (const s of t.steps)
      for (const name of targetsOf(s))
        assert.ok(known.has(name), `${t.id}/${s.id}: no data-tour="${name}"`);
});

test("tours have ids Core accepts, versions and distinct steps", () => {
  const ids = new Set<string>();
  for (const t of [coreTour([], everything), pagesTour, ...pageTours]) {
    assert.match(t.id, /^[a-z0-9][a-z0-9.:-]{0,79}$/);
    assert.ok(!ids.has(t.id), t.id);
    ids.add(t.id);
    assert.ok(t.version >= 1 && t.steps.length > 0);
    assert.equal(new Set(t.steps.map((s) => s.id)).size, t.steps.length);
    if (t.page) assert.ok(t.page in pageAreas);
  }
});

test("a tour's links lead to pages of this app", () => {
  for (const t of [coreTour([], everything), pagesTour, ...pageTours])
    for (const s of t.steps)
      for (const [, hash] of s.text.matchAll(/\]\(#([^)?]*)/g))
        assert.ok(
          decodeURIComponent(hash) in pageAreas || hash.startsWith("settings/"),
          hash,
        );
});

test("a step about a page the person cannot see is left out", () => {
  const seen = (p: Page) => p === "Alerts";
  const tour = coreTour(["automate"], seen);
  assert.ok(!tour.steps.some((s) => s.page));
  const flows: Tour = {
    id: "page:flows",
    version: 1,
    title: "",
    about: "",
    minutes: 1,
    page: "Flows",
    steps: [{ id: "a", title: "A", text: "A" }],
  };
  assert.deepEqual(stepsFor(flows, all(seen)), []);
  assert.equal(stepsFor(flows, all()).length, 1);
});

test("the main pages' tour opens each page, and only those the person has", () => {
  const pages = (shown: (p: Page) => boolean) =>
    stepsFor(pagesTour, { ...all(shown), role: "viewer" }).map((s) => s.page);
  assert.deepEqual(pages(everything), [
    "Overview",
    "Servers",
    "Compose stacks",
    "Monitors",
    "Explore",
    "Backups",
    "Actions",
    "Alerts",
  ]);
  for (const p of pages(everything)) assert.ok(p! in pageAreas, p);
  assert.deepEqual(
    pages((p) => p === "Alerts" || p === "Servers"),
    ["Servers", "Alerts"],
  );
  assert.deepEqual(
    pages(() => false),
    [],
  );
  assert.equal(
    findTour("pages", () => coreTour([], everything)),
    pagesTour,
  );
});

test("a step for a higher role or a missing module is left out", () => {
  const t: Tour = {
    id: "x",
    version: 1,
    title: "",
    about: "",
    minutes: 1,
    steps: [
      { id: "any", title: "", text: "" },
      { id: "admin", title: "", text: "", role: "admin" },
      { id: "flows", title: "", text: "", module: "flows" },
    ],
  };
  const ids = (role: string, serves: boolean) =>
    stepsFor(t, { role, shown: everything, serves: () => serves }).map(
      (s) => s.id,
    );
  assert.deepEqual(ids("viewer", true), ["any", "flows"]);
  assert.deepEqual(ids("admin", false), ["any", "admin"]);
  assert.deepEqual(ids("outsider", false), ["any"]);
});

test("the main tour's example follows the goal", () => {
  const example = (
    goals: string[],
    shown = everything as (p: Page) => boolean,
  ) => coreTour(goals, shown).steps.find((s) => s.id === "example")?.page;
  assert.equal(example(["automate"]), "Flows");
  assert.equal(example([]), "Overview");
  // Someone without Backups gets the next page they do have.
  assert.equal(
    example(["backup"], (p) => p !== "Backups"),
    "Overview",
  );
});

test("a tour is offered once per version, and found by its short name", () => {
  const t = coreTour([], everything);
  assert.ok(offered(t, {}));
  assert.ok(!offered(t, { core: { version: t.version } }));
  assert.ok(offered({ ...t, version: 9 }, { core: { version: 8 } }));
  const extra: Tour = { ...t, id: "page:things", page: "Alerts" };
  assert.equal(
    findTour("things", () => t, [extra]),
    extra,
  );
  assert.equal(
    findTour("nothing", () => t),
    undefined,
  );
});

test("a plugin's tour points only at its page's title and tabs", () => {
  const t = pluginTour("dev.example.panel", "Example Panel", {
    title: "Panel",
    tour: {
      version: 2,
      steps: [
        { target: "page-tabs", title: "Tabs", text: "Here" },
        { target: "account", title: "Not yours", text: "Here" },
      ],
    },
  })!;
  assert.match(t.id, /^[a-z0-9][a-z0-9.:-]{0,79}$/);
  assert.deepEqual(
    t.steps.map((s) => s.target),
    ["page-tabs", undefined],
  );
  assert.equal(t.from, "From Plugin Example Panel");
  assert.equal(pluginTour("a", "A", { title: "A" }), undefined);
  assert.equal(pluginTour("a", "A", null), undefined);
});

test("a plugin's tour links only to its own pages and pages of the app", () => {
  const id = "dev.example.panel";
  for (const ok of [
    "#plugin/dev.example.panel",
    "#plugin/dev.example.panel/logs",
    "#Alerts",
    "#Identity%20%26%20access",
    "#observe/explore",
    "#settings",
  ])
    assert.ok(pluginLink(id, ok), ok);
  for (const bad of [
    "#plugin/dev.example.panel2",
    "#plugin/dev.example.other",
    "#plugin/dev.example.panel/logs?detail=1",
    "#plugin/dev.example.panel/../other",
    "#Welcome?tour=core",
    "#Welcome%3Ftour=core",
    "#observe/snapshot/k?csv=1",
    "#observe/nothing",
    "#server/e1/terminal",
    "#toString",
    "#Nothing",
    "#%",
    "#",
  ])
    assert.ok(!pluginLink(id, bad), bad);
  const allow = (h: string) => pluginLink(id, h);
  const html = (s: string) => renderToStaticMarkup(<p>{words(s, allow)}</p>);
  assert.equal(
    html("[Alerts](#Alerts) and [more](#Welcome?tour=core)"),
    '<p><a href="#Alerts">Alerts</a> and more</p>',
  );
  // Links inside links leave none behind.
  assert.doesNotMatch(html("[[x](#bad)](#Welcome?tour=core)"), /<a/);
});

test("a link names a tour only on the welcome page", () => {
  assert.equal(linkedTour("#Welcome?tour=page%3Aflows"), "page:flows");
  assert.equal(linkedTour("#Alerts?tour=core"), null);
  assert.equal(linkedTour("#Welcome"), null);
  // One of a plugin's is known as such, and refused.
  assert.ok(fromPlugin(linkedTour("#Welcome?tour=plugin%3Adev.example.a")!));
  assert.ok(!fromPlugin("page:flows"));
});

test("the browser's languages are tried in order, English among them", () => {
  assert.equal(pickLanguage(["de-AT", "en"]), "de");
  assert.equal(pickLanguage(["nl", "pt-BR"]), "pt");
  assert.equal(pickLanguage(["en-GB", "de"]), undefined);
  assert.equal(pickLanguage(["nl", "constructor"]), undefined);
});

test("every language has the words of every tour", async () => {
  const goals = ["monitor", "containers", "backup", "automate", "secure"];
  const none = goals.map((g) => coreTour([g], everything));
  const overview = coreTour([], everything);
  const tours = [
    ...none,
    overview,
    pagesTour,
    ...pageTours,
    tenantTour(["notifications", "account"]),
  ];
  // What a translation must keep: names on the screen, keys and links.
  const kept = (text: string) =>
    [...text.matchAll(/\*\*[^*]+\*\*|`[^`]+`|\[[^\]]+\]\([^)]+\)/g)]
      .map((m) => m[0])
      .sort();
  for (const [code, load] of Object.entries(languages)) {
    const language = await load();
    assert.equal(language.code, code);
    const used = new Set<string>();
    for (const t of tours) {
      const key = t.words ?? t.id;
      const words = language.tours[key];
      assert.ok(words, `${code}: no words for ${key}`);
      const done = translated(t, language);
      assert.notEqual(done.title, t.title);
      t.steps.forEach((s, i) => {
        const id = words.steps[`${s.id}:${s.page}`]
          ? `${s.id}:${s.page}`
          : s.id;
        assert.ok(words.steps[id], `${code}: ${key} lacks step ${id}`);
        used.add(key + "/" + id);
        assert.notEqual(done.steps[i].text, s.text);
        assert.deepEqual(
          kept(done.steps[i].text),
          kept(s.text),
          `${code} ${id}`,
        );
        assert.equal(done.steps[i].target, s.target);
      });
    }
    for (const [key, words] of Object.entries(language.tours))
      for (const id of Object.keys(words.steps))
        assert.ok(used.has(key + "/" + id), `${code}: ${key}/${id} is unused`);
    for (const part of ["card", "banner"] as const)
      for (const [k, v] of Object.entries(english[part])) {
        const said = (language[part] as Record<string, string>)[k];
        assert.deepEqual(
          said.match(/\{\w+\}/g)?.sort(),
          v.match(/\{\w+\}/g)?.sort(),
          `${code} ${k}`,
        );
      }
  }
});

test("a tour a language does not have stays English as a whole", async () => {
  const de = await languages.de();
  const t: Tour = { ...pagesTour, id: "plugin:dev.example.a" };
  assert.equal(translated(t, de), t);
  assert.equal(translated(t, undefined), t);
});

test("a step's text cannot carry markup or outside links", () => {
  const html = (s: string) => renderToStaticMarkup(<p>{words(s)}</p>);
  assert.equal(
    html("Press `Ctrl K` in **any** page, see [Alerts](#Alerts)."),
    '<p>Press <kbd>Ctrl</kbd> <kbd>K</kbd> in <strong>any</strong> page, see <a href="#Alerts">Alerts</a>.</p>',
  );
  for (const bad of [
    "<img src=x onerror=alert(1)>",
    "[x](https://example.com)",
    "[x](javascript:alert(1))",
  ])
    assert.doesNotMatch(html(bad), /<(img|a)/);
});

test("links from an administrator are http or https, without credentials", () => {
  assert.equal(
    safeLink("https://help.example.com/a"),
    "https://help.example.com/a",
  );
  for (const bad of [
    "javascript:alert(1)",
    "data:text/html,x",
    "https://user:pass@example.com",
    "/path",
    "",
  ])
    assert.equal(safeLink(bad), undefined, bad);
});

test("the card stays in the window and beside its target", () => {
  const view = { width: 1200, height: 800 },
    card = { width: 400, height: 240 };
  const below = placeCard(
    { top: 10, left: 500, width: 100, height: 40 },
    card,
    view,
  );
  assert.ok(below.top > 50);
  // A phone at 200% zoom, with a card nearly as large as the window.
  for (const target of [
    null,
    { top: 5, left: 5, width: 40, height: 40 },
    { top: 300, left: 200, width: 60, height: 40 },
  ]) {
    const at = placeCard(
      target,
      { width: 296, height: 330 },
      { width: 320, height: 360 },
    );
    assert.ok(at.top >= 0 && at.top + 330 <= 360, JSON.stringify(at));
    assert.ok(at.left >= 0 && at.left + 296 <= 320, JSON.stringify(at));
  }
});

test("Core's checklist items all have words, and the other way round", () => {
  const go = fs.readFileSync(
    path.resolve("../internal/onboarding/checklist.go"),
    "utf8",
  );
  const keys = [...go.matchAll(/\{key: "([^"]+)"/g)].map((m) => m[1]);
  assert.deepEqual(Object.keys(itemTexts).sort(), keys.sort());
  // Core leaves an item out by the section of the page it leads to.
  for (const [, key, section] of go.matchAll(
    /\{key: "([^"]+)", (?:section: "([^"]+)")?/g,
  ))
    assert.equal(section ?? "", pageSection(itemTexts[key].page), key);
  // Two-factor sign-in is in the person's own settings, not on Security.
  assert.match(
    itemTexts["two-factor"].hash ?? "",
    /^#settings\/account\b.*sign-in/,
  );
  for (const c of quickCards) assert.ok(c.page in pageAreas);
});

test("steps follow the goals and leave out pages not offered", () => {
  const items = ["server", "backup", "git"].map((key) => ({
    key,
    state: "open" as const,
    detected: false,
  }));
  assert.deepEqual(
    stepsOf(items, ["backup"], everything).map((s) => s.key),
    ["backup", "server", "git"],
  );
  assert.deepEqual(
    stepsOf(items, [], (p) => p !== "Backups").map((s) => s.key),
    ["server", "git"],
  );
  assert.deepEqual(
    byGoals(quickCards, ["containers"]).map((c) => c.id),
    ["server", "git", "app", "monitor", "channel", "invite"],
  );
});

test("an invited person is only told of pages they are offered", () => {
  const cards = roleCards("viewer", (p) => p === "Alerts");
  assert.deepEqual(
    cards.map((c) => c.title),
    ["Act on Alerts", "Ask for More Access"],
  );
});

test("What's New leaves out pages the person is not offered", () => {
  const entry = (page: string) => ({
    number: 1,
    date: "2026-12-01",
    kind: "new" as const,
    area: "",
    title: page,
    text: "",
    page,
    role: "viewer",
    new: true,
  });
  assert.deepEqual(
    newsFor(
      ["Alerts", "Backups", "No such page", ""].map(entry),
      (p) => p === "Alerts",
    ).map((e) => e.title),
    ["Alerts", ""],
  );
  const news = JSON.parse(
    fs.readFileSync(
      path.resolve("../internal/onboarding/whatsnew.json"),
      "utf8",
    ),
  );
  for (const e of news)
    assert.ok(!e.page || e.page === "Settings" || e.page in pageAreas, e.page);
});

test("/welcome and /tour/<id> are links; anything else is not", () => {
  assert.equal(friendlyHash("/welcome"), "#Welcome");
  assert.equal(friendlyHash("/tour/core"), "#Welcome?tour=core");
  assert.equal(friendlyHash("/tour/pages"), "#Welcome?tour=pages");
  assert.equal(friendlyHash("/tour/page:flows/"), "#Welcome?tour=page%3Aflows");
  for (const p of ["/", "/tour/", "/tour/<x>", "/welcome/x", "/apps/x"])
    assert.equal(friendlyHash(p), null, p);
});
