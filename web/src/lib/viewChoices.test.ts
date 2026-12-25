import { assert, test } from "../modules/observe/lib/testing";
import { chooseView, onViewChoice, setViewer, viewChoice } from "./viewChoices";
import { tableKey } from "./tableDensity";

test("a view choice belongs to the person who made it", () => {
  const kept = new Map<string, string>();
  const before = globalThis.localStorage;
  Object.defineProperty(globalThis, "localStorage", {
    configurable: true,
    value: {
      getItem: (k: string) => kept.get(k) ?? null,
      setItem: (k: string, v: string) => void kept.set(k, v),
    },
  });
  try {
    let told = 0;
    const stop = onViewChoice(() => told++);
    setViewer("u1");
    chooseView("environments", "table");
    assert(viewChoice("environments") === "table" && told === 2);
    setViewer("u2");
    assert(viewChoice("environments") === "");
    setViewer("u1");
    assert(viewChoice("environments") === "table");
    chooseView("environments", "");
    assert(
      viewChoice("environments") === "" && kept.get("wmi.view.u1") === "{}",
    );
    stop();
  } finally {
    Object.defineProperty(globalThis, "localStorage", {
      configurable: true,
      value: before,
    });
  }
});

test("a table is told apart by its page and its name", () => {
  assert(
    tableKey("#Databases?db=1", "Databases") === "table:Databases:Databases",
  );
  assert(tableKey("#wiki/api/x", "A  table ") === "table:wiki:A table");
  assert(tableKey("", "") === "table::");
});
