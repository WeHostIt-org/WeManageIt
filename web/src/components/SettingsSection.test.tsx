import { renderToStaticMarkup } from "react-dom/server";
import {
  settingsCategories,
  scopeLabels,
  scopeOf,
} from "../lib/settings-catalog";
import { assert, test } from "../modules/observe/lib/testing";
import SettingsSection, { differs, SettingScope } from "./SettingsSection";

test("every settings card says what it applies to", () => {
  for (const c of settingsCategories)
    for (const card of c.cards) assert(scopeLabels[scopeOf(card.id)], card.id);
  assert(scopeOf("reading") === "browser", "reading is the browser's");
  const own = settingsCategories
    .filter((c) => c.slug === "account")
    .flatMap((c) => c.cards)
    .filter((c) => c.id !== "reading");
  assert(own.length > 0, "account cards");
  assert(
    own.every((c) => scopeOf(c.id) === "account"),
    "account",
  );
});

test("a new version alone is no unsaved change", () => {
  assert(!differs({ days: 3, version: 1 }, { days: 3, version: 2 }), "same");
  assert(differs({ days: 4, version: 1 }, { days: 3, version: 1 }), "days");
  assert(
    !differs({ days: 4, name: "a" }, { days: 3, name: "a" }, ["name"]),
    "key",
  );
  assert(!differs(null, { days: 3 }), "not loaded");
});

test("a section names its scope and marks unsaved changes", () => {
  const html = (changed: boolean) =>
    renderToStaticMarkup(
      <SettingsSection title="Retention" scope="instance" changed={changed}>
        <p>Field</p>
      </SettingsSection>,
    );
  assert(
    html(false).includes("Applies to: Everyone on This Instance"),
    "scope",
  );
  assert(!html(false).includes("Unsaved changes"), "clean");
  assert(html(true).includes("Unsaved changes"), "changed");
  const line = renderToStaticMarkup(
    <SettingScope
      scope="account"
      detail="for this device"
      value={{ days: 4, version: 1 }}
      saved={{ days: 3, version: 1 }}
    />,
  );
  assert(line.includes("Your Account, for this device"), "detail");
  assert(line.includes("Unsaved changes"), "compared with the saved copy");
});
