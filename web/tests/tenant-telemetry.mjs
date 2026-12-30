import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { chromium, expect } from "@playwright/test";
import { createWorkspace, fieldLabel } from "./support.mjs";

// A tenant's logs and metrics (docs/TENANTS.md "Logs and Metrics You
// Keep") against a real, disposable Core: how long they are kept, what they
// take, downloading and deleting them. Set WMI_BASE_URL, WMI_SETUP_TOKEN and
// WMI_DATABASE_URL, which stands in for enrolling two servers.
const base = process.env.WMI_BASE_URL?.replace(/\/$/, "");
const { WMI_SETUP_TOKEN, WMI_DATABASE_URL } = process.env;
if (!base || !WMI_SETUP_TOKEN || !WMI_DATABASE_URL)
  throw new Error("Set the environment this test's header names");
const shots = process.env.WMI_SCREENSHOT_DIR;
const shot = async (page, name) =>
  shots &&
  page.screenshot({ path: `${shots}/telemetry-${name}.png`, fullPage: true });

const browser = await chromium.launch({
  timeout: 20_000,
  executablePath: process.env.WMI_BROWSER_EXECUTABLE,
});
const errors = [];
const person = async (size = { width: 1440, height: 900 }) => {
  const context = await browser.newContext({ baseURL: base, viewport: size });
  const page = await context.newPage();
  page.setDefaultTimeout(8_000);
  page.on("pageerror", (e) => errors.push(e.message));
  return page;
};
const call = (page, path, method = "GET", body) =>
  page.evaluate(
    async ([path, method, body]) => {
      const r = await fetch("/api" + path, {
        method,
        headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
        body: body && JSON.stringify(body),
      });
      const text = await r.text();
      if (!r.ok) throw new Error(`${method} ${path}: ${r.status} ${text}`);
      return text ? JSON.parse(text) : null;
    },
    [path, method, body],
  );
const nav = (page) => page.getByRole("navigation", { name: "Tenant pages" });
const go = (page, name) =>
  nav(page)
    .getByRole("button", { name: new RegExp(`^${name}( \\d+)?$`) })
    .click();
const wide = (page) =>
  page.evaluate(
    () =>
      document.documentElement.scrollWidth -
      document.documentElement.clientWidth,
  );

try {
  const staff = await person();
  await staff.goto("/");
  const first = (name) => staff.getByLabel(fieldLabel(name));
  await first("Setup token").fill(WMI_SETUP_TOKEN);
  await first("Username").fill("alex");
  await first("Password").fill("a-long-enough-password");
  await createWorkspace(staff);
  const settings = await call(staff, "/tenancy/settings");
  await call(staff, "/tenancy/settings", "PUT", {
    enabled: true,
    version: settings.version,
  });
  const made = await call(staff, "/tenants", "POST", {
    slug: "northwind",
    name: "Northwind",
    ownerInvitation: true,
  });
  for (const name of ["web-01", "db-01"])
    execFileSync("psql", [
      WMI_DATABASE_URL,
      "-qc",
      `WITH e AS (INSERT INTO environments(id,name,endpoint,tags) VALUES(gen_random_uuid(),'${name}','agent://x','{}') RETURNING id)
       INSERT INTO tenant_nodes(environment_id,mode,tenant_id) SELECT e.id,'dedicated',t.id FROM e,tenants t WHERE t.slug='northwind'`,
    ]);
  const join = async (token, username) => {
    const page = await person();
    await page.goto("/");
    const password = "a-long-enough-password";
    await call(page, "/tenancy/invitations/accept", "POST", {
      token,
      username,
      password,
    });
    await call(page, "/auth/login", "POST", { username, password });
    await page.goto("/");
    await expect(nav(page)).toBeVisible();
    return page;
  };
  const observe = await call(staff, "/observe/settings");
  await call(staff, "/observe/settings", "PUT", { ...observe, enabled: true });
  const plan = await call(staff, "/tenancy/plans", "POST", {
    name: "Small",
    description: "",
    archived: false,
    version: 0,
    limits: {
      log_ingest: { soft: null, hard: 5000 },
      log_retention: { soft: null, hard: 5 },
      flow_runs_at_once: { soft: null, hard: 2 },
    },
  });
  const quota = await call(staff, `/tenants/${made.tenant.id}/quota`);
  await call(staff, `/tenants/${made.tenant.id}/quota`, "PUT", {
    planId: plan.id,
    overrides: {},
    version: quota.version,
  });
  // Two lines of the tenant's and one of the platform's.
  await expect
    .poll(() => {
      try {
        execFileSync("psql", [
          WMI_DATABASE_URL,
          "-v",
          "ON_ERROR_STOP=1",
          "-qc",
          `WITH t AS (SELECT t.id,n.environment_id::text AS env FROM tenants t JOIN tenant_nodes n ON n.tenant_id=t.id WHERE t.slug='northwind' ORDER BY 2 LIMIT 1),
           s AS (INSERT INTO public_telemetry.obs_log_streams(labels,labels_hash,environment_id) SELECT jsonb_build_object('wmi_owner',id::text,'container','t'||id||'-web','wmi_environment',env),'\\x01'::bytea,env FROM t
            UNION ALL SELECT jsonb_build_object('container','platform-db','wmi_environment',env),'\\x02'::bytea,env FROM t RETURNING id,labels)
           INSERT INTO public_telemetry.obs_logs(ts_ns,stream_id,body) SELECT (extract(epoch FROM now())*1000)::bigint*1000000-n,s.id,CASE WHEN labels ? 'wmi_owner' THEN 'northwind line '||n ELSE 'platform line' END FROM s,generate_series(1,2) n;
           INSERT INTO tenant_telemetry_usage(tenant_id,day,log_bytes,log_dropped) SELECT id,(now() AT TIME ZONE 'UTC')::date,5000,1200 FROM tenants WHERE slug='northwind' ON CONFLICT(tenant_id,day) DO UPDATE SET log_bytes=5000,log_dropped=1200`,
        ]);
        return "";
      } catch (e) {
        return String(e.stderr ?? e);
      }
    })
    .toBe("");
  const dana = await join(made.invitation.token, "dana");

  // What is kept, and what a limit kept out.
  await go(dana, "Usage");
  const panel = dana.getByRole("region", { name: "Logs and Metrics" });
  await expect(panel).toContainText("5 days, the longest allowed");
  await expect(panel).toContainText("1.2 KiB over the limit was not kept");
  await expect(dana.getByRole("row", { name: /^Logs per Day/ })).toContainText(
    "At limit",
  );
  await panel.getByRole("button", { name: "Change How Long" }).click();
  let dialog = dana.getByRole("dialog");
  await dialog.getByLabel(/^Days to keep logs/).fill("3");
  await shot(dana, "keep");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(panel).toContainText("3 days of 5 allowed");
  await shot(dana, "usage");

  // The download holds the tenant's own lines and says it is whole.
  await go(dana, "Logs");
  await expect(dana.getByText("northwind line 1")).toBeVisible();
  await expect(dana.getByText("platform line")).toHaveCount(0);
  const download = async () => {
    const got = dana.waitForEvent("download");
    await dana.getByRole("link", { name: "Download" }).click();
    return readFileSync(await (await got).path(), "utf8");
  };
  let file = await download();
  if (
    !file.includes("northwind line 2") ||
    file.includes("platform") ||
    !file.includes('"complete":true')
  )
    throw new Error("download: " + file);
  await shot(dana, "logs");
  await go(dana, "Metrics");
  await expect(dana.getByRole("link", { name: "Download" })).toBeVisible();

  // Deleting needs the tenant's short name.
  await go(dana, "Usage");
  await panel.getByRole("button", { name: "Delete Logs or Metrics" }).click();
  const remove = dialog.getByRole("button", { name: "Delete", exact: true });
  await expect(remove).toBeDisabled();
  await dialog.getByLabel("Type northwind to confirm").fill("northwind");
  await shot(dana, "delete");
  await remove.click();
  await expect(panel).toContainText("2 lines of logs deleted.");
  await go(dana, "Logs");
  await expect(dana.getByText("No Lines")).toBeVisible();

  // On a phone.
  await dana.setViewportSize({ width: 390, height: 844 });
  if ((await wide(dana)) > 0) throw new Error("Logs is wider than a phone");
  await dana.setViewportSize({ width: 1440, height: 900 });
  await go(dana, "Usage");
  await dana.setViewportSize({ width: 390, height: 844 });
  await expect(panel).toBeVisible();
  if ((await wide(dana)) > 0) throw new Error("Usage is wider than a phone");
  await shot(dana, "phone");
  if (errors.length) throw new Error("page errors: " + errors.join("; "));
  console.log("tenant logs and metrics: ok");
} catch (e) {
  const pages = browser.contexts().flatMap((c) => c.pages());
  if (process.env.WMI_FAILURE_SCREENSHOT)
    await pages[1]
      ?.screenshot({ path: process.env.WMI_FAILURE_SCREENSHOT })
      .catch(() => {});
  throw e;
} finally {
  await browser.close();
}
