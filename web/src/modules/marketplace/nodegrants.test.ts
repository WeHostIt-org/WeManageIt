import { assert, test } from "../observe/lib/testing";
import { droppedNodeChecks, nodeGrants, nodeUnguarded } from "./nodegrants";
import type { Manifest, NodeOperation } from "./types";

// A game panel plugin with a guarded Flow operation, as Core's tests have it.
const panel = (op: Partial<NodeOperation> = {}): Manifest => ({
  id: "dev.example.panel",
  name: "Panel",
  version: "1.0.0",
  publisher: "Example",
  summary: "A game panel.",
  category: "gaming",
  license: "MIT",
  api: 12,
  connection: { fields: [] },
  egress: [],
  handlers: {
    deleteNode: { file: "h.ts", export: "deleteNode", mode: "node" },
    readNode: { file: "h.ts", export: "readNode", mode: "read" },
  },
  nodes: [
    {
      id: "server",
      title: "Game Server",
      operations: [
        { id: "get", title: "Get Server", handler: "readNode" },
        {
          id: "delete",
          title: "Delete Server",
          action: "infra",
          handler: "deleteNode",
          right: "delete",
          enabledBy: "allowDelete",
          change: true,
          approval: { approvers: "admins" },
          ...op,
        },
      ],
    },
  ],
});

test("node grants name each Flow change as Core does", () => {
  assert(
    JSON.stringify(nodeGrants(panel())) ===
      JSON.stringify(["node:server:delete:infra"]),
    "reads are no grant; the change is",
  );
  assert(nodeUnguarded(panel()).length === 0, "fully guarded");
});

test("an update that drops a Flow operation's check needs consent and says so", () => {
  for (const [drop, want] of [
    [{ right: undefined }, "its right"],
    [{ enabledBy: undefined }, "its connection switch"],
    [{ change: false }, "the Change Calendar"],
    [{ approval: undefined }, "its own approval"],
  ] as const) {
    const next = panel(drop);
    const added = nodeUnguarded(next).filter(
      (g) => !nodeUnguarded(panel()).includes(g),
    );
    assert(added.length === 1, `${want}: ${added}`);
    const said = droppedNodeChecks(next, panel());
    assert(
      said.length === 1 &&
        said[0].endsWith(want) &&
        said[0].includes("Delete Server"),
      `${want}: ${said}`,
    );
  }
});
