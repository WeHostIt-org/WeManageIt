import { assert, test } from "../modules/observe/lib/testing";
import {
  canvasColour,
  defaultAppearance,
  parseAppearance,
  resolveAppearance,
  setAppearance,
  setThemeColor,
  themeCanvas,
  withHost,
} from "./appearance";

declare const require: (id: string) => any;

const light = { dark: false, more: false };

test("the pre-paint colours are the stylesheet's --canvas", () => {
  const fs = require("node:fs"),
    path = require("node:path"),
    cwd: string = require("node:process").cwd();
  const file = [
    path.join(cwd, "src", "graphite.css"),
    path.join(cwd, "web", "src", "graphite.css"),
  ].find((f: string) => fs.existsSync(f));
  assert.ok(file, "src/graphite.css");
  const css: string = fs.readFileSync(file, "utf8");
  const canvasIn = (selector: string) => {
    const at = css.indexOf(selector + " {");
    assert.ok(at >= 0, selector);
    return css.slice(at).match(/--canvas:\s*(#[0-9a-f]+);/i)?.[1];
  };
  assert.equal(canvasIn(":root"), themeCanvas.light);
  assert.equal(canvasIn(':root[data-theme="dark"]'), themeCanvas.dark);
  assert.equal(
    canvasIn(':root[data-theme="dark"][data-contrast="more"]'),
    themeCanvas.darkMore,
  );
  // index.html's first-paint pair names the same colours.
  const html: string = fs.readFileSync(
    path.join(path.dirname(path.dirname(file)), "index.html"),
    "utf8",
  );
  assert.ok(html.includes(`content="${themeCanvas.light}"`));
  assert.ok(html.includes(`content="${themeCanvas.dark}"`));
});

test("the stored theme, not the system, picks the browser's colour", () => {
  const dark = parseAppearance(JSON.stringify({ theme: "dark" }));
  // A stored dark stays dark, also on a light system.
  assert.equal(canvasColour(resolveAppearance(dark, light)), "#0f1215");
  // With nothing stored the system decides, from the first paint.
  const unset = parseAppearance(null);
  assert.equal(canvasColour(resolveAppearance(unset, light)), "#f3f5f7");
  assert.equal(
    canvasColour(resolveAppearance(unset, { dark: true, more: false })),
    "#0f1215",
  );
  const chosenLight = parseAppearance(JSON.stringify({ theme: "light" }));
  assert.equal(
    canvasColour(resolveAppearance(chosenLight, { dark: true, more: true })),
    "#f3f5f7",
  );
  assert.equal(
    canvasColour(resolveAppearance(dark, { dark: false, more: true })),
    "#080b0d",
  );
});

type FakeMeta = {
  name?: string;
  content: string;
  media?: string;
  removed?: boolean;
  removeAttribute: (n: string) => void;
  remove: () => void;
};
const fakeMeta = (content: string, media?: string): FakeMeta => {
  const m: FakeMeta = {
    content,
    media,
    removeAttribute: () => (m.media = undefined),
    remove: () => (m.removed = true),
  };
  return m;
};
const fakeDoc = (metas: FakeMeta[]) => {
  const added: FakeMeta[] = [];
  const doc = {
    querySelectorAll: () => metas,
    createElement: () => fakeMeta(""),
    head: { appendChild: (m: FakeMeta) => added.push(m) },
  } as unknown as Document;
  return { doc, added };
};

test("before the page's pair is parsed, the script adds its own tag", () => {
  const { doc, added } = fakeDoc([]);
  setThemeColor(doc, "#0f1215");
  assert.equal(added.length, 1);
  assert.equal(added[0].name, "theme-color");
  assert.equal(added[0].content, "#0f1215");
  assert.equal(added[0].media, undefined);
});

test("with the pair present, one tag stays on the theme in effect", () => {
  const pair = [
    fakeMeta("#f3f5f7", "(prefers-color-scheme: light)"),
    fakeMeta("#0f1215", "(prefers-color-scheme: dark)"),
  ];
  const { doc, added } = fakeDoc(pair);
  setThemeColor(doc, "#f3f5f7");
  assert.equal(added.length, 0);
  assert.equal(pair[0].content, "#f3f5f7");
  assert.equal(pair[0].media, undefined);
  assert.equal(pair[0].removed, undefined);
  assert.equal(pair[1].removed, true);
});

test("nothing stored, or something unreadable, gives the default", () => {
  assert.deepEqual(parseAppearance(null), defaultAppearance);
  assert.deepEqual(parseAppearance(""), defaultAppearance);
  assert.deepEqual(parseAppearance("{not json"), defaultAppearance);
  assert.deepEqual(parseAppearance("null"), defaultAppearance);
  assert.equal(parseAppearance(null).theme, "system");
  assert.equal(
    parseAppearance(JSON.stringify({ theme: "dark" })).theme,
    "dark",
  );
  assert.equal(
    parseAppearance(JSON.stringify({ theme: "light" })).theme,
    "light",
  );
});

test("stored choices are kept and unknown values fall back", () => {
  const a = parseAppearance(
    JSON.stringify({
      theme: "light",
      contrast: "more",
      textSize: 20,
      readingSpacing: true,
      underlineLinks: false,
      reduceMotion: true,
      density: "compact",
    }),
  );
  assert.deepEqual(a, {
    theme: "light",
    contrast: "more",
    textSize: 20,
    readingSpacing: true,
    underlineLinks: false,
    reduceMotion: false,
    motion: "minimal",
    density: "compact",
    colourVision: "standard",
    bolderText: false,
    easyFont: false,
    help: false,
    clickOutside: true,
  });
  const b = parseAppearance(
    JSON.stringify({
      theme: "purple",
      contrast: "max",
      textSize: 17,
      reduceMotion: "yes",
      density: "tight",
    }),
  );
  assert.equal(b.theme, "system");
  assert.equal(b.contrast, "system");
  assert.equal(b.textSize, 16);
  assert.equal(b.reduceMotion, false);
  assert.equal(b.density, "comfortable");
  assert.equal(b.underlineLinks, true);
  assert.equal(
    parseAppearance(JSON.stringify({ clickOutside: false })).clickOutside,
    false,
  );
});

test("the panel's settings are stored, and motion follows the device", () => {
  const a = parseAppearance(
    JSON.stringify({
      motion: "full",
      density: "roomy",
      colourVision: "tritan",
      bolderText: true,
      easyFont: true,
      help: true,
    }),
  );
  assert.equal(a.motion, "full");
  assert.equal(a.density, "roomy");
  assert.equal(a.colourVision, "tritan");
  assert.ok(a.bolderText && a.easyFont && a.help);
  const unset = parseAppearance(JSON.stringify({ colourVision: "x" }));
  assert.equal(unset.colourVision, "standard");
  assert.equal(unset.help, false);
  // No choice: Balanced, or Minimal when the device asks for less motion.
  assert.equal(resolveAppearance(unset, light).motion, "balanced");
  assert.equal(
    resolveAppearance(unset, { ...light, reduce: true }).motion,
    "minimal",
  );
  // A choice overrides the device.
  assert.equal(resolveAppearance(a, { ...light, reduce: true }).motion, "full");
});

test("system follows the operating system; the desktop's theme wins", () => {
  const system = parseAppearance(
    JSON.stringify({ theme: "system", contrast: "system" }),
  );
  assert.deepEqual(resolveAppearance(system, light), {
    theme: "light",
    contrast: "standard",
    motion: "balanced",
  });
  assert.deepEqual(resolveAppearance(system, { dark: true, more: true }), {
    theme: "dark",
    contrast: "more",
    motion: "balanced",
  });
  const chosen = parseAppearance(
    JSON.stringify({ theme: "light", contrast: "standard" }),
  );
  assert.deepEqual(resolveAppearance(chosen, { dark: true, more: true }), {
    theme: "light",
    contrast: "standard",
    motion: "balanced",
  });
  assert.deepEqual(
    resolveAppearance(chosen, light, { theme: "dark", contrast: "more" }),
    { theme: "dark", contrast: "more", motion: "balanced" },
  );
  assert.deepEqual(resolveAppearance(chosen, light, { page: "x" }), {
    theme: "light",
    contrast: "standard",
    motion: "balanced",
  });
});

test("the attributes on <html> carry the whole preference", () => {
  const root = { style: {}, dataset: {} } as unknown as HTMLElement;
  const a = parseAppearance(
    JSON.stringify({
      theme: "dark",
      textSize: 18,
      density: "compact",
      reduceMotion: true,
    }),
  );
  setAppearance(root, a, resolveAppearance(a, light), false);
  assert.equal(root.style.fontSize, "112.5%");
  assert.equal(root.style.colorScheme, "dark");
  assert.deepEqual(
    { ...root.dataset },
    {
      readingSpacing: "false",
      underlineLinks: "true",
      reduceMotion: "true",
      motion: "minimal",
      density: "compact",
      colourVision: "standard",
      bolderText: "false",
      easyFont: "false",
      help: "off",
      clickOutside: "true",
      theme: "dark",
      contrast: "standard",
      embedded: "false",
    },
  );
});

test("inside the desktop, its settings lay over the stored ones", () => {
  const stored = parseAppearance(
    JSON.stringify({ help: false, density: "compact", textSize: 20 }),
  );
  assert.equal(withHost(stored, undefined), stored);
  const a = withHost(stored, {
    theme: "light",
    help: true,
    motion: "minimal",
    density: "roomy",
    colourVision: "tritan",
    bolderText: true,
  });
  assert.equal(a.help, true);
  assert.equal(a.motion, "minimal");
  assert.equal(a.density, "roomy");
  assert.equal(a.colourVision, "tritan");
  assert.equal(a.bolderText, true);
  // What the desktop does not send stays as stored.
  assert.equal(a.textSize, 20);
  assert.equal(a.easyFont, false);
  // Unknown values keep the stored choice.
  const b = withHost(stored, {
    density: "huge" as never,
    colourVision: "x",
    textSize: 99,
  });
  assert.equal(b.density, "compact");
  assert.equal(b.colourVision, "standard");
  assert.equal(b.textSize, 20);
});
