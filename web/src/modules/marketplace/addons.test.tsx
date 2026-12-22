// A retired Core add-on (the Valkey add-on, built into Core) reads as
// retired on its card instead of claiming Core uses it, and an add-on that
// is not retired shows no such mark.
import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import { AddonsSection, Retired, type Addon, type AddonList } from "./Addons";
import { readOf } from "../../lib/liststate-testing";

function addon(patch: Partial<Addon>): Addon {
  return {
    id: "garage",
    name: "Garage",
    category: "storage",
    summary: "An S3 store.",
    improves: "A local S3 target.",
    upstream: "https://garagehq.deuxfleurs.fr/",
    source: "https://git.deuxfleurs.fr/Deuxfleurs/garage",
    license: "AGPL-3.0",
    version: "2.4.1",
    heavy: false,
    optIn: false,
    footprint: { cpu: "0.25 vCPU", memory: "100–300 MB", disk: "Any" },
    integration: { state: "available", summary: "Used.", usedBy: [] },
    connect: [],
    note: "",
    generated: [],
    parameters: [],
    images: [],
    definition: "",
    status: "not-installed",
    installations: [],
    ...patch,
  };
}

test("a retired add-on is marked with its reason", () => {
  const valkey = addon({
    id: "valkey",
    name: "Valkey",
    retired: "Built into Core",
    integration: { state: "none", summary: "Not used.", usedBy: [] },
    status: "running",
  });
  assert.equal(
    renderToStaticMarkup(<Retired addon={addon({})} />),
    "",
    "not retired",
  );
  assert.ok(
    renderToStaticMarkup(<Retired addon={valkey} />).includes(
      "Retired: Built into Core",
    ),
  );
  const html = renderToStaticMarkup(
    <AddonsSection
      read={readOf<AddonList>({
        data: { version: 9, addons: [addon({}), valkey] },
      })}
      onOpen={() => {}}
    />,
  );
  assert.equal(html.split("Retired: Built into Core").length - 1, 1, html);
  assert.ok(html.includes("retired, Built into Core, Running"), html);
  assert.ok(html.includes("Used by Core today"), "the other card");
});
