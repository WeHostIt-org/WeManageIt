import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../modules/observe/lib/testing";
import { groupTabs, outOfView, TabMenuItems } from "./TabMenu";
import { Tabs } from "./workspace";

const tab = (label: string, group = "") => ({
  label,
  group,
  disabled: false,
  choose: () => {},
});

test("a tab cut off at either end is out of view", () => {
  const row = { left: 0, right: 100 };
  assert.equal(outOfView({ left: 10, right: 100 }, row), false);
  assert.equal(outOfView({ left: 60, right: 120 }, row), true);
  assert.equal(outOfView({ left: -20, right: 30 }, row), true);
});

test("the menu lists the tabs under their groups, in order", () => {
  const tabs = [tab("Guests", "Inventory"), tab("Tasks", "Operate")];
  assert.deepEqual(
    groupTabs([...tabs, tab("Nodes", "Inventory")]).map((g) => [
      g.name,
      g.tabs.map((t) => t.label),
    ]),
    [
      ["Inventory", ["Guests", "Nodes"]],
      ["Operate", ["Tasks"]],
    ],
  );
  const out = renderToStaticMarkup(
    <TabMenuItems tabs={tabs} onChoose={() => {}} />,
  );
  assert.match(out, /role="group" aria-label="Inventory"/);
  assert.equal(out.match(/role="menuitem"/g)?.length, 2);
});

test("the row marks where each group of tabs starts", () => {
  const out = renderToStaticMarkup(
    <Tabs
      label="Cluster"
      active="a"
      onChange={() => {}}
      tabs={[
        { id: "a", label: "Overview" },
        { id: "b", label: "Guests", group: "Inventory" },
        { id: "c", label: "Nodes", group: "Inventory" },
        { id: "d", label: "Tasks", group: "Operate" },
      ]}
    >
      <p>Panel</p>
    </Tabs>,
  );
  assert.equal(out.match(/data-group-start/g)?.length, 2);
  assert.equal(out.match(/data-group="Inventory"/g)?.length, 2);
});
