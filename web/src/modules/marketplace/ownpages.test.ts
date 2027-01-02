import { assert, test } from "../observe/lib/testing";
import { ownPages, type Manifest } from "./types";

test("a plugin's own area lists what its connection offers", () => {
  const m = {
    sources: [{}],
    page: {
      title: "Streaming",
      tabs: [
        { id: "overview", label: "Overview", sections: [] },
        { id: "extra", label: "Extra", sections: [], requires: "extra" },
        { id: "mine", label: "Mine", sections: [], tenantsOnly: true },
      ],
    },
  } as unknown as Manifest;
  const ids = (offered?: string[]) => ownPages(m, offered).map((t) => t.id);
  assert.deepEqual(ids(), ["overview", "wmi-events"]);
  assert.deepEqual(ids(["overview", "extra"]), [
    "overview",
    "extra",
    "wmi-events",
  ]);
  assert.deepEqual(ownPages(undefined), []);
});
