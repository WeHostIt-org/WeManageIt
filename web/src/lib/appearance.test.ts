import { assert, test } from "../modules/observe/lib/testing";
import {
  defaultAppearance,
  parseAppearance,
  resolveAppearance,
  setAppearance,
} from "./appearance";

const light = { dark: false, more: false };

test("nothing stored, or something unreadable, gives the default", () => {
  assert.deepEqual(parseAppearance(null), defaultAppearance);
  assert.deepEqual(parseAppearance(""), defaultAppearance);
  assert.deepEqual(parseAppearance("{not json"), defaultAppearance);
  assert.deepEqual(parseAppearance("null"), defaultAppearance);
  assert.equal(parseAppearance(null).theme, "dark");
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
    reduceMotion: true,
    density: "compact",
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
  assert.equal(b.theme, "dark");
  assert.equal(b.contrast, "system");
  assert.equal(b.textSize, 16);
  assert.equal(b.reduceMotion, false);
  assert.equal(b.density, "comfortable");
  assert.equal(b.underlineLinks, true);
});

test("system follows the operating system; the desktop's theme wins", () => {
  const system = parseAppearance(
    JSON.stringify({ theme: "system", contrast: "system" }),
  );
  assert.deepEqual(resolveAppearance(system, light), {
    theme: "light",
    contrast: "standard",
  });
  assert.deepEqual(resolveAppearance(system, { dark: true, more: true }), {
    theme: "dark",
    contrast: "more",
  });
  const chosen = parseAppearance(
    JSON.stringify({ theme: "light", contrast: "standard" }),
  );
  assert.deepEqual(resolveAppearance(chosen, { dark: true, more: true }), {
    theme: "light",
    contrast: "standard",
  });
  assert.deepEqual(
    resolveAppearance(chosen, light, { theme: "dark", contrast: "more" }),
    { theme: "dark", contrast: "more" },
  );
  assert.deepEqual(resolveAppearance(chosen, light, { page: "x" }), {
    theme: "light",
    contrast: "standard",
  });
});

test("the attributes on <html> carry the whole preference", () => {
  const root = { style: {}, dataset: {} } as unknown as HTMLElement;
  const a = parseAppearance(
    JSON.stringify({ textSize: 18, density: "compact", reduceMotion: true }),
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
      density: "compact",
      theme: "dark",
      contrast: "standard",
      embedded: "false",
    },
  );
});
