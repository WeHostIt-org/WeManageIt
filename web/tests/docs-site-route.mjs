// Route Through of a Docs public site in a real browser, no Core needed (see
// harness.mjs): caching and protecting the site at the provider (WMI-1769).
//
//   node tests/docs-site-route.mjs
import assert from "node:assert/strict";
import { src, start } from "./harness.mjs";

const t = await start({
  name: "docs-site-route",
  imports: `import { SiteRoutePanel } from ${src("modules/docs/SiteRoute")};`,
  pages: `{ route: () => <div style={{ maxWidth: 640 }}><SiteRoutePanel base="/docs/spaces/s1/site" hostVerified hostname="docs.example.com" /></div> }`,
});
const path = "/docs/spaces/s1/site/route";
const routing = {
  via: "cloudflare|c1",
  target: "",
  cache: false,
  protect: false,
  purgedAt: null,
  purgeError: "",
  defaultTarget: "https://wmi.example.com",
  state: "made",
  host: "docs.example.com",
  note: "Proxied CNAME record",
  error: "",
  at: new Date().toISOString(),
  routers: [
    {
      id: "cloudflare|c1",
      name: "Cloudflare",
      label: "Proxied DNS record",
      caches: true,
      protects: true,
    },
    { id: "pangolin|", name: "Pangolin", label: "HTTP resource" },
  ],
  version: 3,
};
const cache = (p) =>
  p.getByRole("checkbox", { name: "Cache the Site at the Provider" });
const protect = (p) =>
  p.getByRole("checkbox", { name: "Check for Bots and Limit Requests" });

await t.check("caching and protection are saved where offered", async () => {
  const p = await t.open("route", { [path]: routing });
  await cache(p).check();
  await protect(p).check();
  await t.shot(p, "docs-site-route");
  await p.getByRole("button", { name: "Save Route" }).click();
  await assert.doesNotReject(async () => {
    for (let i = 0; i < 50 && !p.sent.length; i++) await p.waitForTimeout(50);
    assert.ok(p.sent.length);
  });
  const sent = JSON.stringify(p.sent);
  assert.ok(/cache\W+true/.test(sent) && /protect\W+true/.test(sent), sent);
  await p.close();
});

await t.check("a plugin without them offers neither", async () => {
  const p = await t.open("route", { [path]: routing });
  await cache(p).waitFor();
  await p.getByRole("combobox").selectOption("pangolin|");
  assert.equal((await cache(p).count()) + (await protect(p).count()), 0);
  await p.close();
});

await t.check("a failed clearing says how long copies last", async () => {
  const p = await t.open("route", {
    [path]: { ...routing, cache: true, purgeError: "no permission" },
  });
  await p.getByText("no permission. They last ten minutes at most").waitFor();
  await p.close();
});

await t.finish();
