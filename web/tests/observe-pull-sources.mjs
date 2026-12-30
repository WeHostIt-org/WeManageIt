import { chromium, expect } from "@playwright/test";
import { createSocket } from "node:dgram";
import { createServer } from "node:net";
import { createWorkspace, fieldLabel } from "./support.mjs";

// Observe › Ingestion › Pull Sources against a real, disposable Core
// (WMI_BASE_URL and WMI_SETUP_TOKEN): a subscription to an MQTT broker is
// previewed with real messages, saved, connects, counts and is deleted, and
// an SNMP device is tried, saved, read and fails when it falls silent.
const base = process.env.WMI_BASE_URL?.replace(/\/$/, "");
const token = process.env.WMI_SETUP_TOKEN;
if (!base || !token) throw new Error("Set WMI_BASE_URL and WMI_SETUP_TOKEN");

// A broker with just enough of MQTT 3.1.1: whoever subscribes is sent a
// message every 100 ms.
const text = (s) => {
  const b = Buffer.from(s);
  return Buffer.concat([Buffer.from([b.length >> 8, b.length & 255]), b]);
};
const packet = (type, ...parts) => {
  const body = Buffer.concat(parts);
  return Buffer.concat([Buffer.from([type, body.length]), body]);
};
const broker = createServer((socket) => {
  let buffer = Buffer.alloc(0);
  let timer;
  socket.on("error", () => {});
  socket.on("close", () => clearInterval(timer));
  socket.on("data", (d) => {
    buffer = Buffer.concat([buffer, d]);
    for (;;) {
      let size = 0;
      let at = 1;
      for (let shift = 0; at < buffer.length; shift += 7) {
        size |= (buffer[at] & 127) << shift;
        if (!(buffer[at++] & 128)) break;
      }
      if (buffer.length < 2 || buffer.length < at + size) return;
      const type = buffer[0] >> 4;
      const body = buffer.subarray(at, at + size);
      buffer = buffer.subarray(at + size);
      if (type === 1) socket.write(packet(0x20, Buffer.from([0, 0])));
      if (type === 12) socket.write(packet(0xd0));
      if (type === 10) socket.write(packet(0xb0, body.subarray(0, 2)));
      if (type === 8) {
        socket.write(packet(0x90, body.subarray(0, 2), Buffer.from([0])));
        let n = 0;
        timer = setInterval(() => {
          n++;
          socket.write(
            packet(
              0x30,
              text(`factory/l1/press-${(n % 2) + 1}/state`),
              Buffer.from(JSON.stringify({ temp: 70 + n, state: "running" })),
            ),
          );
        }, 100);
      }
    }
  });
});
await new Promise((done) => broker.listen(0, "127.0.0.1", done));
const address = `127.0.0.1:${broker.address().port}`;

// An SNMPv2c switch with two ports, the second down.
const values = {
  "1.3.6.1.2.1.1.1.0": "Test Switch",
  "1.3.6.1.2.1.1.3.0": 821407700,
  "1.3.6.1.2.1.1.5.0": "core-switch",
  "1.3.6.1.2.1.2.2.1.2.1": "GigabitEthernet1/0/1",
  "1.3.6.1.2.1.2.2.1.2.2": "GigabitEthernet1/0/2",
  "1.3.6.1.2.1.2.2.1.8.1": 1,
  "1.3.6.1.2.1.2.2.1.8.2": 2,
  "1.3.6.1.4.1.9.1.0": 41,
};
const parts = (oid) => oid.split(".").map(Number);
const after = (a, b) => {
  const [x, y] = [parts(a), parts(b)];
  for (let i = 0; i < Math.min(x.length, y.length); i++)
    if (x[i] !== y[i]) return x[i] - y[i];
  return x.length - y.length;
};
const oids = Object.keys(values).sort(after);
const tlv = (tag, ...body) => {
  const b = Buffer.concat(body);
  return Buffer.concat([
    b.length < 128
      ? Buffer.from([tag, b.length])
      : Buffer.from([tag, 0x82, b.length >> 8, b.length & 255]),
    b,
  ]);
};
const int = (n) => {
  const b = Buffer.alloc(5);
  b.writeUInt32BE(n, 1);
  return tlv(2, b);
};
const oidBytes = (oid) => {
  const [a, b, ...rest] = parts(oid);
  const out = [a * 40 + b];
  for (const n of rest) {
    const bytes = [n & 127];
    for (let m = n >>> 7; m; m >>>= 7) bytes.unshift((m & 127) | 128);
    out.push(...bytes);
  }
  return tlv(6, Buffer.from(out));
};
// read splits one element into its tag, body and what follows.
const readTlv = (b) => {
  let size = b[1];
  let at = 2;
  if (size & 128) {
    size = b.readUIntBE(2, b[1] & 127);
    at += b[1] & 127;
  }
  return {
    tag: b[0],
    body: b.subarray(at, at + size),
    rest: b.subarray(at + size),
  };
};
const children = (b) => {
  const out = [];
  while (b.length) {
    const x = readTlv(b);
    out.push(x);
    b = x.rest;
  }
  return out;
};
const oidText = (b) => {
  const out = [Math.floor(b[0] / 40), b[0] % 40];
  let n = 0;
  for (const x of b.subarray(1)) {
    n = n * 128 + (x & 127);
    if (!(x & 128)) {
      out.push(n);
      n = 0;
    }
  }
  return out.join(".");
};
let silent = false;
const device = createSocket("udp4");
device.on("message", (m, from) => {
  const [, community, pdu] = children(readTlv(m).body);
  if (silent || community.body.toString() !== "ops-community") return;
  const [id, , repeat, list] = children(pdu.body);
  const answers = [];
  const add = (oid, v) =>
    answers.push(
      tlv(
        0x30,
        oidBytes(oid),
        v === undefined
          ? Buffer.from([pdu.tag === 0xa0 ? 0x80 : 0x82, 0])
          : typeof v === "number"
            ? int(v)
            : tlv(4, Buffer.from(v)),
      ),
    );
  for (const vb of children(list.body)) {
    const oid = oidText(children(vb.body)[0].body);
    if (pdu.tag === 0xa0) add(oid, values[oid]);
    else {
      const next = oids
        .filter((o) => after(o, oid) > 0)
        .slice(0, repeat.body.readUIntBE(0, repeat.body.length));
      for (const o of next) add(o, values[o]);
      if (!next.length) add(oid);
    }
  }
  const answer = tlv(
    0x30,
    int(1),
    tlv(4, community.body),
    tlv(0xa2, tlv(2, id.body), int(0), int(0), tlv(0x30, ...answers)),
  );
  device.send(answer, from.port, from.address);
});
await new Promise((done) => device.bind(0, "127.0.0.1", done));
const deviceAddress = `127.0.0.1:${device.address().port}`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const page = await browser.newPage({ viewport: { width: 1440, height: 1500 } });
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const shot = async (name) => {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir) await page.screenshot({ path: `${dir}/pull-${name}.png` });
};
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("pull-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("pull-sources-password-2026");
  await createWorkspace(page);
  await page.goto(`${base}/#observe/ingestion`);
  await page.getByRole("tab", { name: "Pull Sources" }).click();
  await expect(
    page.getByRole("heading", { name: "Scrape Jobs" }),
  ).toBeVisible();
  await expect(page.getByText("No subscriptions.")).toBeVisible();
  await shot("empty");

  await page.getByRole("button", { name: "New Subscription" }).click();
  const form = page.getByRole("dialog", { name: "New Subscription" });
  const listen = form.getByRole("button", { name: "Listen" });
  await expect(listen).toBeDisabled();
  await form.getByLabel(fieldLabel("Name")).fill("Line Temperatures");
  await form.getByLabel(fieldLabel("Address")).fill(address);
  await form.getByLabel("Allow private network addresses").check();
  await form
    .getByLabel(fieldLabel("Topics"))
    .fill("factory/{line}/{machine}/state");
  await expect(form.getByText("Labels here: line, machine.")).toBeVisible();
  await form
    .getByLabel(fieldLabel("Metric Name"))
    .fill("machine_temperature_celsius");
  await form.getByLabel(fieldLabel("Field in the Message")).fill("state");
  await listen.click();
  const heard = form.getByRole("region", { name: "Messages heard" });
  await expect(heard).toBeVisible({ timeout: 20000 });
  await expect(heard.getByText("no number at state").first()).toBeVisible();
  // The messages heard are mapped again as the settings change.
  await form.getByLabel(fieldLabel("Field in the Message")).fill("temp");
  await expect(
    heard
      .getByText('machine_temperature_celsius{line="l1", machine="press-2"} 71')
      .first(),
  ).toBeVisible({ timeout: 10000 });
  await shot("form");
  await form.getByRole("radio", { name: /^Logs/ }).check();
  await expect(
    heard.locator(".ox-becomes", { hasText: '{"temp":71,"state":"running"}' }),
  ).toBeVisible({ timeout: 10000 });
  await form.getByRole("radio", { name: /^Metrics/ }).check();
  await form.getByRole("button", { name: "Add Subscription" }).click();
  await expect(form).toHaveCount(0);

  const row = page.getByRole("row", { name: /Line Temperatures/ });
  await expect(row.getByText("Connected")).toBeVisible({ timeout: 20000 });
  await expect(row.getByText(/^[1-9]\d* a minute/)).toBeVisible({
    timeout: 20000,
  });
  await shot("list");
  await page.setViewportSize({ width: 390, height: 1200 });
  await shot("list-phone");
  await page.getByRole("button", { name: "Edit Line Temperatures" }).click();
  await page.getByRole("dialog", { name: "Edit Line Temperatures" }).waitFor();
  const wide = await page.evaluate(
    () => document.documentElement.scrollWidth - innerWidth,
  );
  if (wide > 0) throw new Error(`The page is ${wide}px too wide on a phone`);
  await shot("form-phone");
  await page.getByRole("button", { name: "Cancel" }).click();
  await page.setViewportSize({ width: 1440, height: 1500 });

  await expect(page.getByText("No SNMP devices.")).toBeVisible();
  await page.getByRole("button", { name: "New SNMP Device" }).click();
  const snmp = page.getByRole("dialog", { name: "New SNMP Device" });
  const readNow = snmp.getByRole("button", { name: "Read Now" });
  await expect(readNow).toBeDisabled();
  await snmp.getByLabel(fieldLabel("Name")).fill("Core Switch");
  await snmp.getByLabel(fieldLabel("Address")).fill(deviceAddress);
  await snmp.getByLabel(fieldLabel("Every (Seconds)")).fill("10");
  await snmp.getByLabel("Allow private network addresses").check();
  await expect(
    snmp.getByLabel(fieldLabel("Authentication Password")),
  ).toBeVisible();
  await snmp.getByLabel(fieldLabel("Version")).selectOption("2c");
  await snmp.getByLabel(fieldLabel("Community")).fill("ops-community");
  await snmp.getByRole("checkbox", { name: /^UPS/ }).check();
  await snmp.getByRole("checkbox", { name: /^Your Own OIDs/ }).check();
  await snmp.getByLabel(fieldLabel("OID")).fill("1.3.6.1.4.1.9.1.0");
  await snmp.getByLabel(fieldLabel("Metric Name")).fill("rack_celsius");
  await readNow.click();
  const answers = snmp.getByRole("region", { name: "Values read" });
  await expect(
    answers.getByText('snmp_interface_up{interface="GigabitEthernet1/0/2"} 0'),
  ).toBeVisible({ timeout: 20000 });
  await expect(answers.getByText("rack_celsius 41")).toBeAttached();
  await expect(snmp.getByText("The device has no UPS values")).toBeVisible();
  await answers.scrollIntoViewIfNeeded();
  await shot("snmp-form");
  // Another choice of what to read asks for a new look.
  await snmp.getByRole("checkbox", { name: /^UPS/ }).uncheck();
  await expect(answers).toHaveCount(0);
  await snmp.getByRole("button", { name: "Add SNMP Device" }).click();
  await expect(snmp).toHaveCount(0);
  const switchRow = page.getByRole("row", { name: /Core Switch/ });
  await expect(switchRow.getByText("Answering")).toBeVisible({
    timeout: 20000,
  });
  await expect(
    switchRow.getByText(/system, interfaces and 1 own OID, every 10 s/),
  ).toBeVisible();
  await shot("snmp-list");
  silent = true;
  await expect(switchRow.getByText("Failing")).toBeVisible({ timeout: 30000 });
  await expect(switchRow.getByText(/no answer from SNMP agent/)).toBeVisible();
  await page.setViewportSize({ width: 390, height: 1200 });
  await page.getByRole("button", { name: "Edit Core Switch" }).click();
  await page.getByRole("dialog", { name: "Edit Core Switch" }).waitFor();
  const wider = await page.evaluate(
    () => document.documentElement.scrollWidth - innerWidth,
  );
  if (wider > 0) throw new Error(`The page is ${wider}px too wide on a phone`);
  await shot("snmp-form-phone");
  await page.getByRole("button", { name: "Cancel" }).click();
  await page.setViewportSize({ width: 1440, height: 1500 });
  await page.getByRole("button", { name: "Delete Core Switch" }).click();
  await page.getByRole("button", { name: "Delete SNMP Device" }).click();
  await expect(page.getByText("No SNMP devices.")).toBeVisible();

  await page.getByRole("button", { name: "Delete Line Temperatures" }).click();
  await page.getByRole("button", { name: "Delete Subscription" }).click();
  await expect(page.getByText("No subscriptions.")).toBeVisible();
  if (errors.length) throw new Error("Page errors: " + errors.join("; "));
  console.log("Pull sources passed");
} catch (e) {
  await shot("failure");
  throw e;
} finally {
  await browser.close();
  broker.close();
  device.close();
}
