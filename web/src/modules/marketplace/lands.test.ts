import { assert, test } from "../observe/lib/testing";
import { lands, type Manifest } from "./types";

test("a card says where a plugin lands", () => {
  const plugin = (page?: { title: string }) =>
    ({ page, handlers: {} }) as unknown as Manifest;
  assert.equal(lands(plugin({ title: "Mail" })), "Integrations › Mail");
  assert.equal(
    lands({
      ...plugin({ title: "Mail" }),
      ownArea: { title: "Post", line: "Letters" },
    }),
    "Products › Post",
  );
  assert.equal(lands(plugin()), "Flow Nodes Only");
});
