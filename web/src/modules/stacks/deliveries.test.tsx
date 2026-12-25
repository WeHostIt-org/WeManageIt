import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import { BindingDeliveries } from "./BindingDeliveries";
import { keptDeliveries, usage, withDelivery } from "./deliveries";
import { cleanConfiguration, emptyConfiguration } from "./StackConfiguration";

const bound = {
  ...emptyConfiguration(),
  bindings: { DB_PASSWORD: "PROD_DB_PASSWORD", TOKEN: "API_TOKEN" },
};

test("a bound value is a variable until something else is chosen", () => {
  const file = withDelivery(bound, "TOKEN", "file");
  assert.deepEqual(file.deliveries, { TOKEN: "file" });
  assert.deepEqual(withDelivery(file, "TOKEN", "env").deliveries, {});
  assert.equal(cleanConfiguration(bound).deliveries, undefined);
  // What is no longer bound, and an owner no file needs, are not saved.
  assert.deepEqual(
    keptDeliveries({
      bindings: { TOKEN: "API_TOKEN" },
      deliveries: { TOKEN: "file", GONE: "memory" },
      secretOwner: "1000:1000",
    }),
    { deliveries: { TOKEN: "file" }, secretOwner: undefined },
  );
});

test("each bound value has its choice, and the page says how to use it", () => {
  const draw = (c: typeof bound) =>
    renderToStaticMarkup(<BindingDeliveries value={c} onChange={() => {}} />);
  const html = draw(withDelivery(bound, "TOKEN", "memory"));
  assert.ok(
    html.includes("Deliver DB_PASSWORD As") &&
      html.includes("Deliver TOKEN As"),
  );
  assert.ok(html.includes("Owner of the Files in Memory"));
  assert.ok(html.includes(usage("TOKEN", "memory")));
  assert.ok(!draw(bound).includes("Owner of the Files in Memory"));
  assert.equal(draw({ ...bound, bindings: {} as never }), "");
});
