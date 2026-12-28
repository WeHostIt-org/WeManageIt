import { assert, test } from "../modules/observe/lib/testing";
import type { ImpactItem } from "../modules/inventory/types";
import { byStack } from "./impactnames";

const items = (...names: string[]): ImpactItem[] =>
  names.map((name) => ({
    id: name,
    key: name,
    kind: "container",
    name,
    criticality: 0,
    why: "",
  }));
const said = (list: ImpactItem[], ...stacks: string[]) =>
  byStack(list, stacks).map((g) => [g.stack, ...g.items.map((i) => i.name)]);

test("a Stack's name is said once before its containers", () => {
  assert.deepEqual(
    said(
      items(
        "ovh-stage01_games/web",
        "ovh-stage01_games_web",
        "ovh-stage01_games_db",
        "proxy",
      ),
      "ovh-stage01_games",
    ),
    [
      ["ovh-stage01_games", "web", "db"],
      ["", "proxy"],
    ],
  );
});

test("the longer of two Stack names wins, and one container is no group", () => {
  assert.deepEqual(
    said(
      items("shop-eu-web-1", "shop-eu-db-1", "shop-web-1", "shopping"),
      "shop",
      "shop-eu",
    ),
    [
      ["shop-eu", "web-1", "db-1"],
      ["", "shop-web-1", "shopping"],
    ],
  );
});
