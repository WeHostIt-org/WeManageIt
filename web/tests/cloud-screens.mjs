import { chromium, expect } from "@playwright/test";
import { spawnSync } from "node:child_process";
import { createWorkspace, fieldLabel } from "./support.mjs";

// The Cloud screens (docs/CLOUD.md) against a real, disposable Core. Set
// WMI_BASE_URL, WMI_SETUP_TOKEN and WMI_DATABASE_URL, that Core's database:
// the accounts are written there with psql, because a real one would be a
// provider's. They are not read in the background, and nothing here asks a
// provider for anything: every answer is Core's own.
const base = process.env.WMI_BASE_URL?.replace(/\/$/, "");
const token = process.env.WMI_SETUP_TOKEN;
const database = process.env.WMI_DATABASE_URL;
if (!base || !token || !database)
  throw new Error("Set WMI_BASE_URL, WMI_SETUP_TOKEN and WMI_DATABASE_URL");

const id = (n) => `44444444-4444-4444-8444-${String(n).padStart(12, "0")}`;
const [hetzner, ocean, pool] = [id(1), id(2), id(3)];
const server = (n, name, over = {}) => {
  const v = {
    provider_id: hetzner,
    external_id: String(48000 + n),
    origin: "created",
    ownership: "this",
    state: "enrolled",
    status: "running",
    type: "cx32",
    location: "fsn1",
    image: "ubuntu-24.04",
    vcpus: 4,
    memory_mb: 8192,
    disk_gb: 80,
    monthly: 6_800_000,
    ipv4: `203.0.113.${n}`,
    ...over,
  };
  const keys = Object.keys(v);
  const text = (x) =>
    typeof x === "string" && !x.startsWith("now()") ? `'${x}'` : x;
  return `INSERT INTO cloud_servers(id,name,seen_at,provider_created,${keys}) VALUES('${id(n)}','${name}',now(),now()-interval '40 days',${keys.map((k) => text(v[k]))});`;
};
const host = (used, guests, ports) => ({
  host_kind: "pterodactyl",
  host_memory_mb: 7680,
  host_used_mb: used,
  host_guests: guests,
  host_players: guests * 4,
  host_free_ports: ports,
  host_at: "now()",
});
const seed = `
INSERT INTO cloud_providers(id,name,provider,token,currency,sync,actions,destroy,max_servers,max_vcpus,max_memory_gb,max_monthly,state,checked_at,resources_at) VALUES
 ('${hetzner}','Hetzner Projects','hetzner','x','EUR',false,true,true,10,8,32,250000000,'ok',now(),now()),
 ('${ocean}','Droplets','digitalocean','x','USD',false,false,false,0,0,0,0,'ok',now(),now());
INSERT INTO cloud_catalog_cache(provider_id,kind,item,name,vcpus,memory_mb,disk_gb,monthly,hourly,prices,read_at) VALUES
 ('${hetzner}','type','cx22','CX22',2,4096,40,3790000,6000,'{"fsn1":3790000}',now()),
 ('${hetzner}','type','cx32','CX32',4,8192,80,6800000,11000,'{"fsn1":6800000}',now()),
 ('${hetzner}','type','cx52','CX52',16,32768,320,32400000,52000,'{"fsn1":32400000}',now()),
 ('${hetzner}','location','fsn1','Falkenstein',0,0,0,0,0,'{}',now()),
 ('${hetzner}','image','ubuntu-24.04','Ubuntu 24.04',0,0,0,0,0,'{}',now()),
 ('${hetzner}','price','volume-gb','',0,0,0,44000,0,'{}',now()),
 ('${hetzner}','price','snapshot-gb','',0,0,0,11000,0,'{}',now());
INSERT INTO cloud_pools(id,name,provider_id,type,location,image,unit_monthly,min_size,max_size,mode,metric,out_above,in_below,scale_in,decision,evaluated_at,policy,queued_orders,queued_memory_mb,queued_at) VALUES
 ('${pool}','game-nodes','${hetzner}','cx32','fsn1','ubuntu-24.04',6800000,2,6,'propose','capacity',80,30,true,'No change',now(),'{"headroom":2,"guestMemoryMb":4096,"monthCap":"40","timezone":"America/Toronto","fromHour":6,"toHour":2}',2,8192,now());
${server(10, "game-1", { pool_id: pool, role: "game-node", customer: "Example Gaming", game: "Minecraft", revenue: 70_000_000, revenue_at: "now()", ...host(7168, 6, 4) })}
${server(11, "game-2", { pool_id: pool, role: "game-node", customer: "Example Gaming", game: "Minecraft", ...host(2048, 2, 18) })}
${server(12, "edge-1", { type: "cx22", monthly: 3_790_000, snapshot_hours: 24, snapshot_next: "now()+interval '9 hours'" })}
${server(13, "ci-7", { type: "cx22", monthly: 3_790_000, expires_at: "now()+interval '3 hours'" })}
${server(14, "stray", { origin: "found", ownership: "untagged", state: "present" })}
INSERT INTO cloud_resources(id,provider_id,kind,external_id,name,location,detail,size_gb,monthly,in_use,status,origin,purpose,server_id,provider_created,first_seen,unused_since,seen_at) VALUES
 ('${id(20)}','${hetzner}','snapshot','s1','edge-1 2026-12-28','','',31,360000,false,'available','created','schedule','${id(12)}',now()-interval '1 day',now(),NULL,now()),
 ('${id(21)}','${hetzner}','volume','v1','data-old','fsn1','',100,4400000,false,'available','found','',NULL,now()-interval '90 days',now()-interval '90 days',now()-interval '45 days',now()),
 ('${id(22)}','${hetzner}','ssh-key','k1','ops-laptop','','SHA256:9f2c',0,0,false,'','found','',NULL,NULL,now(),NULL,now()),
 ('${id(23)}','${hetzner}','network','n1','internal','','10.0.0.0/16',0,0,true,'','found','',NULL,NULL,now(),NULL,now()),
 ('${id(24)}','${hetzner}','ip','a1','','fsn1','198.51.100.24',0,500000,true,'','found','','${id(12)}',NULL,now(),NULL,now());
INSERT INTO cloud_quotas(provider_id,name,used,most,read_at) VALUES('${hetzner}','Servers',9,10,now()),('${ocean}','Droplets',1,25,now());
INSERT INTO cloud_cost_days(day,provider_id,kind,item_id,pool_id,customer,game,amount,revenue)
 SELECT d::date,'${hetzner}','server',s.id,s.pool_id,s.customer,s.game,s.monthly/30,s.revenue/30 FROM generate_series(date_trunc('month',now() at time zone 'utc')-interval '1 month',now() at time zone 'utc','1 day') d, cloud_servers s;
INSERT INTO cloud_cost_days(day,provider_id,kind,item_id,amount)
 SELECT d::date,'${hetzner}','volume','${id(21)}',146000 FROM generate_series(date_trunc('month',now() at time zone 'utc'),now() at time zone 'utc','1 day') d;
INSERT INTO cloud_cost_state(id,counted_to) VALUES(true,now()) ON CONFLICT(id) DO UPDATE SET counted_to=now();
`;

const browser = await chromium.launch({
  headless: true,
  executablePath: process.env.WMI_BROWSER_EXECUTABLE || undefined,
});
const page = await browser.newPage({
  viewport: { width: 1440, height: 1200 },
  reducedMotion: "reduce",
});
page.setDefaultTimeout(7000);
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const shots = process.env.WMI_SCREENSHOT_DIR;
const shot = async (name) => {
  if (shots)
    await page.screenshot({
      path: `${shots}/cloud-${name}.png`,
      fullPage: true,
    });
};
const field = (label, within = page) => within.getByLabel(fieldLabel(label));
const open = async (hash) => {
  await page.goto(`${base}/${hash}`);
  await page.reload();
};

const narrow = async (name) => {
  await page.setViewportSize({ width: 390, height: 1200 });
  const wider = await page.evaluate(
    () => document.documentElement.scrollWidth - innerWidth,
  );
  if (wider > 0) throw new Error(`${name} is ${wider}px too wide on a phone`);
  await shot(name + "-phone");
  await page.setViewportSize({ width: 1440, height: 1200 });
};
const row = (text) => page.getByRole("row").filter({ hasText: text });
const password = "cloud-screens-password-2026";
const failed = [];
const part = async (name, run) => {
  try {
    await run();
  } catch (e) {
    failed.push(`${name}: ${e.message}`);
    await shot("failure-" + name.toLowerCase().replaceAll(" ", "-"));
    await page.reload();
  }
};
let dialog;

try {
  await page.goto(base);
  await field("Setup token").fill(token);
  await field("Username").fill("cloud-admin");
  await field("Password").fill(password);
  await createWorkspace(page);
  const put = spawnSync("psql", [database, "-q", "-v", "ON_ERROR_STOP=1"], {
    input: seed,
  });
  if (put.status !== 0) throw new Error("Seeding: " + put.stderr);

  await part("Overview", async () => {
    await open("#Cloud");
    await expect(
      page.getByText("Hetzner Projects: Servers", { exact: true }),
    ).toBeVisible();
    await expect(page.getByText("9 of 10")).toBeVisible();
    await expect(page.getByText("Unused Volume: 1")).toBeVisible();
    await expect(page.getByText(/^ci-7 is destroyed/)).toBeVisible();
    await shot("overview");
    await narrow("overview");
    await page.getByRole("button", { name: "Open Housekeeping" }).click();
    await expect(page.getByRole("tab", { selected: true })).toHaveText(
      "Housekeeping",
    );
  });

  await part("Housekeeping", async () => {
    await open("#Cloud?tab=housekeeping");
    await page.getByRole("button", { name: "Clean up data-old" }).click();
    dialog = page.getByRole("dialog", { name: "Delete “data-old”?" });
    await expect(dialog.getByText("WeManageIt did not make it.")).toBeVisible();
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await shot("housekeeping");
  });

  await part("Costs", async () => {
    await open("#Cloud?tab=costs");
    await expect(page.getByText("Spent This Month")).toBeVisible();
    await expect(
      page.getByRole("img", { name: /^Spend for each day/ }),
    ).toBeVisible();
    await field("Group By").selectOption("pool");
    await expect(row("game-nodes").getByText(/% of 40\.00$/)).toBeVisible();
    await expect(row("In No Pool")).toBeVisible();
    await shot("costs");
    await narrow("costs");
    await field("Group By").selectOption("customer");
    await expect(row("Example Gaming")).toBeVisible();
    await field("Group By").selectOption("kind");
    await expect(row("Volumes")).toBeVisible();
  });

  await part("Invoice", async () => {
    await open("#Cloud?tab=costs");
    await page.getByRole("button", { name: "Import Invoice" }).click();
    dialog = page.getByRole("dialog", { name: "Import Invoice" });
    await field("Connection", dialog).selectOption("Hetzner Projects");
    await field("CSV File", dialog).setInputFiles({
      name: "december.csv",
      mimeType: "text/csv",
      buffer: Buffer.from(
        'description,resource_id,total_net\n"CX32 ""game-1""",48010,6.80\nBackup,48010,1.36\nSomething Else,1,4.50\n',
      ),
    });
    await expect(dialog.getByText(/^3 lines\./)).toBeVisible();
    await expect(field("Amount", dialog)).toHaveValue("total_net");
    await expect(field("Server ID", dialog)).toHaveValue("resource_id");
    await shot("import");
    await dialog.getByRole("button", { name: "Import Invoice" }).click();
    dialog = page.getByRole("dialog", { name: /^Hetzner Projects, / });
    await expect(dialog.getByText("12.66 EUR")).toBeVisible();
    await expect(dialog.getByText("Not matched")).toBeVisible();
    await expect(dialog.getByText("Counted, but Not on the")).toBeVisible();
    await shot("compare");
    await dialog
      .locator(".form-actions")
      .getByRole("button", { name: "Close" })
      .click();
    await expect(page.getByText("3 lines, 2 matched")).toBeVisible();
  });

  await part("Resources", async () => {
    await open("#Cloud?tab=resources");
    await expect(row("data-old").getByText(/^Nothing Since/)).toBeVisible();
    await expect(row("198.51.100.24").getByText("edge-1")).toBeVisible();
    await shot("resources");
    await narrow("resources");
    await page.getByRole("button", { name: /^More.*data-old/ }).click();
    await page.getByRole("menuitem", { name: "Delete…" }).click();
    dialog = page.getByRole("dialog", { name: "Delete “data-old”?" });
    const ask = dialog.getByRole("button", { name: "Ask to Delete" });
    await expect(ask).toBeDisabled();
    await field("Type data-old to Confirm", dialog).fill("data-old");
    await ask.click();
    await expect(dialog).toBeHidden();
    await expect(row("Delete data-old")).toContainText("Waiting for Approval");
    await expect(row("Volume · 100 GB")).toContainText("Change Waiting");
    await page
      .getByRole("button", { name: "Cancel change of data-old" })
      .click();
    await page
      .getByRole("button", { name: "Cancel Change", exact: true })
      .click();
    await expect(row("Delete data-old")).toContainText("Cancelled");
  });

  await part("Firewall template", async () => {
    await open("#Cloud?tab=settings");
    await page.getByRole("button", { name: "New Template" }).click();
    dialog = page.getByRole("dialog", { name: "New Firewall Template" });
    await field("Name", dialog).fill("Game Node");
    await dialog.getByRole("button", { name: "Add Rule" }).click();
    const rule = dialog.getByRole("group", { name: "Rule 2" });
    await field("Protocol", rule).selectOption("udp");
    await field("Ports", rule).fill("70000");
    await expect(
      dialog.getByRole("button", { name: "Save Template" }),
    ).toBeDisabled();
    await field("Ports", rule).fill("25565-25600");
    await field("From", rule).fill("198.51.100.7/24");
    await shot("template");
    await dialog.getByRole("button", { name: "Save Template" }).click();
    await expect(row("Game Node")).toContainText(
      "22; 25565-25600/udp from 198.51.100.0/24",
    );
    await field("If the Agent Never Enrols").selectOption("ask");
    await page.getByRole("button", { name: "Save Settings" }).first().click();
    await page.reload();
    await expect(field("If the Agent Never Enrols")).toHaveValue("ask");
    await shot("settings");
    await narrow("settings");
  });

  await part("Create Server", async () => {
    // The assistant's link opens the page filled in.
    await page.goto(
      base +
        "/#Cloud?create=1&connection=" +
        hetzner +
        "&name=game-6&type=cx32",
    );
    await expect(
      page.getByRole("heading", { name: "Create Server" }),
    ).toBeVisible();
    await expect(field("Name")).toHaveValue("game-6");
    await expect(
      page.getByRole("radio", { checked: true }),
    ).toHaveAccessibleName(/cx32/);
    // CX52 is over the connection's largest size.
    await expect(page.getByRole("radio")).toHaveCount(2);
    await expect(page.getByText("Server 5 of 10")).toBeVisible();
    await expect(page.getByText("Someone must approve it")).toBeVisible();
    await field("How Many").fill("2");
    await expect(page.getByText("13.60 EUR")).toBeVisible();
    await field("How Many").fill("1");
    await field("Firewall Template").selectOption({ label: "Game Node" });
    await page.getByLabel("ops-laptop").check();
    await field("Tags").fill("Bad Tag");
    await expect(
      page.getByRole("button", { name: "Create Server" }),
    ).toBeDisabled();
    await field("Tags").fill("env=production");
    await field("Name").fill("game-1");
    await expect(page.getByText(/already/)).toBeVisible();
    await field("Name").fill("game-6");
    await expect(page.getByText(/already/)).toBeHidden();
    await shot("create");
    await narrow("create");
    await page.getByRole("button", { name: "Create Server" }).click();
    await expect(row("Create game-6")).toContainText("Waiting for Approval");
    await page.getByRole("button", { name: "Cancel creating game-6" }).click();
    await page
      .getByRole("button", { name: "Cancel Change", exact: true })
      .click();
    await expect(row("Create game-6")).toContainText("Cancelled");
    await shot("activity");
  });

  await part("Server details", async () => {
    await open("#Cloud?tab=servers&server=" + id(12));
    dialog = page.getByRole("dialog", { name: "edge-1" });
    await expect(dialog.getByText("edge-1 2026-12-28")).toBeVisible();
    await expect(dialog.getByText(/^Every day, keeps 7\./)).toBeVisible();
    await shot("server");
    await narrow("server");
    await field("Role", dialog).fill("proxy");
    await field("Take a Snapshot", dialog).selectOption("Every Week");
    await dialog.getByRole("button", { name: "Save Details" }).click();
    await expect(dialog.getByText(/^Every week, keeps 7\./)).toBeVisible();
    await expect(field("Role", dialog)).toHaveValue("proxy");
    await dialog.getByRole("button", { name: /Rebuild from it/ }).click();
    const rebuild = page.getByRole("dialog", { name: "Rebuild “edge-1”?" });
    await expect(rebuild.getByText(/disk is erased/)).toBeVisible();
    await expect(
      rebuild.getByRole("button", { name: "Rebuild Server" }),
    ).toBeDisabled();
    await shot("rebuild");
    await rebuild.getByRole("button", { name: "Cancel" }).click();
    await dialog.getByRole("button", { name: /^More/ }).click();
    await shot("server-more");
    await page.getByRole("menuitem", { name: "Destroy Server" }).click();
    const destroy = page.getByRole("dialog", { name: "Destroy “edge-1”?" });
    await expect(
      destroy.getByLabel(/Take a Last Snapshot First/),
    ).toBeVisible();
    await destroy.getByRole("button", { name: "Cancel" }).click();
  });

  await part("Pool", async () => {
    await open("#Cloud?tab=pools");
    await page.getByRole("button", { name: "game-nodes", exact: true }).click();
    dialog = page.getByRole("dialog", { name: "game-nodes" });
    await expect(dialog.getByText("Waiting Orders")).toBeVisible();
    await expect(row("game-1").last()).toContainText("7 GB of 7.5 GB");
    await dialog.getByRole("button", { name: "Hold Size" }).click();
    let small = page.getByRole("dialog", { name: "Hold the Size of" });
    await field("Servers", small).fill("4");
    await small.getByRole("button", { name: "Hold Size" }).click();
    await expect(dialog.getByText(/^Held at 4 servers until/)).toBeVisible();
    await dialog.getByRole("button", { name: "Add Time" }).click();
    small = page.getByRole("dialog", { name: "Add Scheduled Capacity" });
    await field("Name", small).fill("Weekend Evenings");
    await field("At Least This Many Servers", small).fill("5");
    await field("Starts", small).fill("2027-01-01T17:00");
    await field("Ends", small).fill("2027-01-03T23:00");
    await field("Time Zone", small).selectOption("America/Toronto");
    await shot("window");
    await small.getByRole("button", { name: "Add Time" }).click();
    await expect(row("Weekend Evenings")).toContainText("America/Toronto");
    await expect(row("Weekend Evenings")).toContainText(/Jan 1.*Jan 3/);
    await dialog.getByRole("button", { name: "End Hold" }).click();
    await expect(
      dialog.locator(".notice", { hasText: "Held at" }),
    ).toBeHidden();
    await shot("pool");
    await narrow("pool");
    await dialog.getByRole("button", { name: "Edit Pool" }).click();
    dialog = page.getByRole("dialog", { name: "Edit Pool game-nodes" });
    await dialog.getByRole("tab", { name: "When to Change" }).click();
    await expect(field("From", dialog)).toHaveValue("6");
    await shot("pool-when");
    await dialog.getByRole("button", { name: "Sun" }).click();
    await dialog.getByRole("tab", { name: "Room and Budget" }).click();
    await expect(field("Memory for Each Guest (MB)", dialog)).toHaveValue(
      "4096",
    );
    await field("Most a Month (EUR)", dialog).fill("60");
    await shot("pool-room");
    await dialog.getByRole("tab", { name: "New Servers" }).click();
    await field("Role", dialog).fill("game-node");
    await shot("pool-new");
    await dialog.getByRole("button", { name: "Save Pool" }).click();
    await expect(dialog).toBeHidden();
    await page.getByRole("button", { name: "game-nodes", exact: true }).click();
    dialog = page.getByRole("dialog", { name: "game-nodes" });
    await expect(
      dialog
        .getByText("60.00 EUR a month")
        .or(dialog.getByText("60 EUR a month")),
    ).toBeVisible();
    await expect(dialog.getByText(/^06:00 to 02:00, Mon/)).toBeVisible();
  });

  await part("OVHcloud connection", async () => {
    await open("#Cloud?tab=providers");
    await page.getByRole("button", { name: "Add Connection" }).click();
    dialog = page.getByRole("dialog", { name: "Add Connection" });
    await expect(field("Servers the Account Allows", dialog)).toBeVisible();
    await field("Provider", dialog).selectOption("OVHcloud");
    await expect(field("Project ID", dialog)).toBeVisible();
    await expect(field("Password", dialog)).toBeVisible();
    await expect(field("Regions", dialog)).toBeVisible();
    await shot("connection");
  });

  if (errors.length) failed.push("Page errors: " + errors.join("; "));
  if (failed.length) throw new Error(failed.join("\n\n"));
  console.log("Cloud screens passed");
} catch (e) {
  await shot("failure");
  throw e;
} finally {
  await browser.close();
}
