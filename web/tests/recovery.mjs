import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Recovery in Backups: protected containers and machines, the restore
// wizard for a container (alongside and in place) and a bare-metal restore,
// restore tests, recovery media and the container and machine source
// editors. Core, sign-in and the page are real; what agents answer is a
// fixture, since captures and restores are covered by Go tests with a real
// agent and restic. WMI_SCREENSHOTS saves screenshots into that directory.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
const shots = process.env.WMI_SCREENSHOTS;
let server;
let token = process.env.WMI_SETUP_TOKEN;
if (process.env.WMI_SERVER_EXECUTABLE) {
  server = spawn(process.env.WMI_SERVER_EXECUTABLE, [], {
    env: process.env,
    windowsHide: true,
    stdio: ["ignore", "pipe", "pipe"],
  });
  token = await new Promise((resolve, reject) => {
    let output = "";
    const timeout = setTimeout(
      () => reject(new Error("Server startup timed out")),
      30000,
    );
    server.on("exit", (code) => {
      clearTimeout(timeout);
      reject(new Error(`Server exited ${code}`));
    });
    server.stderr.on("data", (data) => {
      output += data;
      const match = output.match(
        /setup token \(required only once\): ([a-f0-9]+)/,
      );
      if (match && output.includes("listening")) {
        clearTimeout(timeout);
        resolve(match[1]);
      }
    });
  });
}
if (!token) throw new Error("Set WMI_SETUP_TOKEN or WMI_SERVER_EXECUTABLE");
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
  serviceWorkers: "block",
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const json = (route, body, status = 200) =>
  route.fulfill({
    status,
    contentType: "application/json",
    body: JSON.stringify(body),
  });
const shot = async (name) => {
  if (shots)
    await page.screenshot({ path: `${shots}/${name}.png`, fullPage: true });
};

const storage = {
  id: "22222222-3333-4444-8555-666666666666",
  name: "storage-01",
  endpoint: "agent://22222222-3333-4444-8555-666666666666",
  tags: [],
  hasTLS: true,
  kind: "docker",
};
const rescue = {
  id: "33333333-4444-4555-8666-777777777777",
  name: "recovery-web-01",
  endpoint: "agent://33333333-4444-4555-8666-777777777777",
  tags: ["recovery"],
  hasTLS: true,
  kind: "docker",
};
const now = Date.now();
const iso = (hoursAgo) => new Date(now - hoursAgo * 3600e3).toISOString();
const items = [
  {
    kind: "machine",
    name: "storage-01",
    host: "storage-01",
    policies: ["machine-nightly"],
    points: 1,
    latest: iso(5),
    latestId: "m-1",
    bytes: 21474836480,
    mode: "filesystem",
    testStatus: "passed",
    testedAt: iso(30),
  },
  {
    kind: "container",
    name: "shop-db",
    host: "storage-01",
    policies: ["shop"],
    points: 2,
    latest: iso(2),
    latestId: "c-2",
    bytes: 734003200,
    testStatus: "",
    testedAt: null,
  },
];
const points = {
  container: [
    {
      id: "c-2",
      snapshot: "4f9a1c2be0d1",
      time: iso(2),
      repository: "primary",
      repositoryId: "r1",
      policy: "shop",
      host: "storage-01",
      bytes: 734003200,
      files: 1840,
      part: "data",
      capture: "x2",
      image: true,
      held: false,
      testStatus: "",
      testedAt: null,
    },
    {
      id: "c-1",
      snapshot: "9e81aa0c33f2",
      time: iso(26),
      repository: "offsite",
      repositoryId: "r2",
      policy: "shop",
      host: "storage-01",
      bytes: 711000000,
      files: 1802,
      part: "data",
      capture: "x1",
      image: false,
      held: true,
      testStatus: "passed",
      testedAt: iso(20),
    },
  ],
  machine: [
    {
      id: "m-1",
      snapshot: "77c0de11aa00",
      time: iso(5),
      repository: "primary",
      repositoryId: "r1",
      policy: "machine-nightly",
      host: "storage-01",
      bytes: 21474836480,
      files: 412000,
      part: "files",
      capture: "m1",
      image: false,
      held: false,
      testStatus: "passed",
      testedAt: iso(30),
    },
  ],
};
const containerManifest = {
  kind: "container",
  server: "storage-01",
  manifest: {
    name: "shop-db",
    host: "storage-01",
    capturedAt: iso(2),
    image: "postgres:16.4",
    imageId: "sha256:abc",
    repoDigests: ["postgres@sha256:abc"],
    architecture: "amd64",
    consistency: "exec",
    running: true,
    mounts: [
      {
        type: "volume",
        name: "shop_pgdata",
        source: "/var/lib/docker/volumes/shop_pgdata/_data",
        destination: "/var/lib/postgresql/data",
        readOnly: false,
        data: true,
      },
      {
        type: "bind",
        source: "/srv/shop/initdb",
        destination: "/docker-entrypoint-initdb.d",
        readOnly: true,
        data: true,
      },
      {
        type: "tmpfs",
        source: "",
        destination: "/run/postgresql",
        readOnly: false,
        data: false,
        reason: "Not data: tmpfs mount",
      },
    ],
    networks: ["shop_default"],
    compose: {
      project: "shop",
      service: "db",
      configFiles: ["/srv/shop/compose.yaml"],
    },
    imageFile: "/shop-db.image.tar",
  },
};
const machineManifest = {
  kind: "machine",
  server: "storage-01",
  manifest: {
    hostname: "storage-01",
    capturedAt: iso(5),
    mode: "filesystem",
    boot: "uefi",
    loader: "grub",
    kernel: "6.1.0-25-amd64",
    os: "Debian GNU/Linux 12 (bookworm)",
    disks: [
      {
        path: "/dev/vda",
        size: 21474836480,
        model: "QEMU HARDDISK",
        serial: "S1",
        table: "gpt",
        partitions: [
          {
            path: "/dev/vda1",
            number: 1,
            size: 536870912,
            fstype: "vfat",
            mountpoint: "/boot/efi",
          },
          {
            path: "/dev/vda2",
            number: 2,
            size: 20937965568,
            fstype: "ext4",
            mountpoint: "/",
          },
        ],
      },
    ],
    mounts: [],
    lvm: [],
    unsupported: [],
  },
};
let ran = null;
let planned = null;
let saved = null;
let installed = null;
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("recovery-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-recovery-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();

  await page.route(/\/api\/environments$/, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const res = await route.fetch();
    json(route, [...(await res.json()), storage, rescue]);
  });
  await page.route(/\/api\/backup-recovery\/items$/, (r) => json(r, { items }));
  await page.route(/\/api\/backup-recovery\/timeline\?/, (r) => {
    const q = new URL(r.request().url()).searchParams;
    const list = points[q.get("kind")];
    const at = q.get("at");
    json(r, {
      points: list,
      selected: at
        ? (list.find((p) => new Date(p.time) <= new Date(at))?.id ?? null)
        : null,
    });
  });
  await page.route(/\/api\/backup-snapshots\/[^/]+\/manifest$/, (r) =>
    json(
      r,
      r.request().url().includes("/m-") ? machineManifest : containerManifest,
    ),
  );
  await page.route(/\/api\/backup-recovery\/disks\?/, (r) =>
    json(r, [
      {
        path: "/dev/sda",
        size: 8589934592,
        model: "Small SSD",
        serial: "N2",
        partitions: [],
        mounted: [],
        removable: false,
      },
      {
        path: "/dev/nvme0n1",
        size: 256060514304,
        model: "Samsung 980",
        serial: "S5GX",
        partitions: ["/dev/nvme0n1p1"],
        mounted: [],
        removable: false,
      },
      {
        path: "/dev/sdc",
        size: 32000000000,
        model: "USB stick",
        serial: "U1",
        partitions: ["/dev/sdc1"],
        mounted: ["/dev/sdc1 on /run/live/medium"],
        removable: true,
      },
    ]),
  );
  await page.route(
    /\/api\/backup-recovery\/(container|machine)\/plan$/,
    (r) => {
      planned = JSON.parse(r.request().postData());
      const body = {
        id: "plan-1",
        snapshotId: planned.snapshotId,
        // The plan is of the point chosen.
        snapshot: [...points.container, ...points.machine].find(
          (p) => p.id === planned.snapshotId,
        ).snapshot,
        time: [...points.container, ...points.machine].find(
          (p) => p.id === planned.snapshotId,
        ).time,
        repository: "primary",
        host: "storage-01",
        digest: "d1",
        status: "planned",
        jobId: "",
        expiresAt: new Date(now + 3600e3).toISOString(),
      };
      if (r.request().url().includes("/machine/"))
        return json(r, {
          ...body,
          kind: "machine",
          server: "recovery-web-01",
          environmentId: rescue.id,
          confirm: "storage-01",
          machine: {
            hostname: "storage-01",
            mode: "filesystem",
            boot: "uefi",
            erase: [
              {
                path: "/dev/nvme0n1",
                size: 256060514304,
                model: "Samsung 980",
                serial: "S5GX",
                partitions: ["/dev/nvme0n1p1"],
                mounted: [],
                removable: false,
              },
            ],
            mapping: [
              {
                original: "/dev/vda",
                size: 21474836480,
                target: "/dev/nvme0n1",
              },
            ],
            steps: [
              "Erase /dev/nvme0n1 and write the GPT partition table of /dev/vda",
              "Make vfat on /dev/nvme0n1p1 with UUID ABCD-1234",
              "Make ext4 on /dev/nvme0n1p2 with UUID root-uuid",
              "Restore every file system from the snapshot",
              "Install GRUB for UEFI and write its configuration",
              "Regenerate the initramfs",
            ],
            conflicts: [],
            warnings: [
              "The agent identity is restored: the machine reconnects as the same server. Choose a new identity when the original machine still runs",
            ],
          },
        });
      const replace = planned.mode === "replace";
      json(r, {
        ...body,
        kind: "container",
        server: "storage-01",
        environmentId: storage.id,
        confirm: replace ? "shop-db" : "",
        container: {
          name: replace ? "shop-db" : planned.name,
          mode: planned.mode,
          image: { ref: "postgres:16.4", action: "present" },
          volumes: [
            {
              original: "shop_pgdata",
              name: "shop_pgdata-restored-1a2b3c4d",
              destination: "/var/lib/postgresql/data",
              files: 1830,
              bytes: 733000000,
            },
          ],
          binds: [
            {
              source: "/srv/shop/initdb",
              destination: "/docker-entrypoint-initdb.d",
              target: "/srv/restored/shop-db/srv/shop/initdb",
              action: "restore",
              files: 10,
              bytes: 1003200,
            },
          ],
          networks: [{ name: "shop_default", action: "join" }],
          ports: planned.dropPorts ? [] : ["5432 → 5432/tcp"],
          replaces: replace ? "shop-db-replaced-1a2b3c4d" : undefined,
          conflicts:
            !replace && !planned.dropPorts
              ? [
                  "Port 5432 is in use by shop-db; drop the published ports or stop it",
                ]
              : [],
          warnings: [],
          files: 1840,
          bytes: 734003200,
        },
      });
    },
  );
  await page.route(/\/api\/backup-recovery\/plans\/plan-1\/run$/, (r) => {
    ran = JSON.parse(r.request().postData());
    json(
      r,
      { id: "55555555-6666-4777-8888-999999999999", state: "pending" },
      202,
    );
  });
  await page.route(/\/api\/backup-recovery\/plans\/plan-1$/, (r) =>
    json(r, {
      id: "plan-1",
      kind: "container",
      status: "restored",
      result: { steps: [], created: ["volume shop_pgdata-restored-1a2b3c4d"] },
    }),
  );
  let polls = 0;
  await page.route(/\/api\/jobs\/55555555-6666-4777-8888-999999999999$/, (r) =>
    json(r, {
      id: "55555555-6666-4777-8888-999999999999",
      sequence: 4,
      kind: "backup.recovery",
      resource: "backup-recovery",
      label: "Restore",
      actor: "recovery-admin",
      state: ++polls > 1 ? "succeeded" : "running",
      createdAt: new Date().toISOString(),
      output:
        "Checking that storage-01 is still as reviewed.\nUnchanged. Restoring from primary on storage-01.\nCreating the volume shop_pgdata-restored-1a2b3c4d and restoring shop_pgdata into it.\n  1830 files, 699.0 MiB.\nRestored container shop-db-restored.\n",
    }),
  );
  await page.route(/\/api\/agents\/install$/, (r) => {
    installed = JSON.parse(r.request().postData());
    json(
      r,
      {
        keyId: "k",
        core: base,
        name: "recovery-2026",
        expiresAt: new Date(now + 4 * 3600e3).toISOString(),
        command:
          "curl -fsSL 'https://manage.example.org/agent/v1/install.sh' | sudo sh -s -- --core 'https://manage.example.org' --key 'redacted-key' --method recovery --name 'recovery-2026'",
        ipxe: "#!ipxe\nkernel https://boot.example.org/live/vmlinuz boot=live\ninitrd https://boot.example.org/live/initrd.img\nboot\n",
      },
      201,
    );
  });

  await page.reload();
  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Backup & Recovery/ })
    .click();
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Backups", exact: true })
    .click();
  await page.getByRole("tab", { name: "Recovery" }).click();
  const list = page.getByRole("region", { name: "Containers and machines" });
  await expect(
    list.getByRole("button", { name: "shop-db", exact: true }),
  ).toBeVisible();
  await expect(list.getByText("Never tested")).toBeVisible();
  // Testing is a labelled action; it is enabled with a server to test on.
  await expect(
    list.getByRole("button", { name: "Test restore" }).first(),
  ).toBeEnabled();
  await expect(
    page.getByRole("definition").filter({ hasText: "1 of 2" }),
  ).toBeVisible();
  await shot("recovery-list");

  // A container, alongside the original: point in time, target, review.
  await list.getByRole("button", { name: "shop-db", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "Restore shop-db" }),
  ).toBeVisible();
  await expect(page.getByText("postgres:16.4").first()).toBeVisible();
  await expect(page.getByText("kept as is: tmpfs mount")).toBeVisible();
  const yesterday = new Date(now - 20 * 3600e3);
  const p = (n) => String(n).padStart(2, "0");
  await page
    .getByLabel("Restore to a point in time")
    .fill(
      `${yesterday.getFullYear()}-${p(yesterday.getMonth() + 1)}-${p(yesterday.getDate())}T${p(yesterday.getHours())}:${p(yesterday.getMinutes())}`,
    );
  await page.getByRole("button", { name: "Pick that point" }).click();
  await expect(page.getByRole("radio").nth(1)).toBeChecked();
  await expect(
    page.getByText(/The newest point at or before then/),
  ).toBeVisible();
  await page.getByRole("radio").first().check();
  await shot("recovery-point");
  await page.getByRole("button", { name: "Choose where" }).click();
  await expect(page.getByLabel("Container name")).toHaveValue(
    "shop-db-restored",
  );
  await page.getByLabel(/Leave published ports out/).uncheck();
  await page.getByRole("button", { name: "Review restore" }).click();
  await expect(page.getByText("Port 5432 is in use by shop-db")).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Continue to confirm" }),
  ).toBeDisabled();
  await page.getByRole("button", { name: "Back", exact: true }).click();
  await page.getByLabel(/Leave published ports out/).check();
  await page.getByRole("button", { name: "Review restore" }).click();
  assert.equal(planned.dropPorts, true);
  assert.equal(planned.snapshotId, "c-2");
  await expect(page.getByText("shop_pgdata-restored-1a2b3c4d")).toBeVisible();
  await shot("recovery-review");
  await page.getByRole("button", { name: "Continue to confirm" }).click();
  await expect(page.getByText("Nothing that exists is changed.")).toBeVisible();
  // The confirmation names the snapshot the side panel shows.
  await expect(
    page
      .getByRole("region", { name: "Confirm the restore" })
      .getByText("4f9a1c2b"),
  ).toBeVisible();
  // Each step starts at the wizard's heading.
  await expect(
    page.getByRole("heading", { name: "Restore shop-db" }),
  ).toBeFocused();
  await page.getByRole("button", { name: "Restore container" }).click();
  assert.deepEqual(ran, { digest: "d1", confirm: "" });
  await expect(
    page.getByText("Restored container shop-db-restored."),
  ).toBeVisible();
  await expect(
    page.locator(".status-text.good", { hasText: "Restored" }),
  ).toBeVisible();
  await shot("recovery-progress");
  await page.getByRole("button", { name: "Back to recovery" }).click();

  // In place of the original: the name must be typed.
  await list.getByRole("button", { name: "Restore…" }).nth(1).click();
  await page.getByRole("button", { name: "Choose where" }).click();
  await page.getByRole("radio", { name: /In place of shop-db/ }).check();
  await page.getByRole("button", { name: "Review restore" }).click();
  assert.equal(planned.mode, "replace");
  await expect(
    page.getByText("shop-db-replaced-1a2b3c4d").first(),
  ).toBeVisible();
  await page.getByRole("button", { name: "Continue to confirm" }).click();
  const replace = page.getByRole("button", { name: "Replace and restore" });
  await expect(replace).toBeDisabled();
  await page.getByLabel("Type shop-db to confirm").fill("shop-db");
  await expect(replace).toBeEnabled();
  await page.getByRole("button", { name: "Back", exact: true }).click();
  await page.getByRole("button", { name: "Back", exact: true }).click();
  await page.getByRole("button", { name: "Back", exact: true }).click();
  await page.getByRole("button", { name: "Cancel" }).click();

  // Bare metal: the recovery server, the disk mapping, what is erased.
  await list.getByRole("button", { name: "storage-01", exact: true }).click();
  await expect(page.getByText("Debian GNU/Linux 12 (bookworm)")).toBeVisible();
  await page.getByRole("button", { name: "Choose where" }).click();
  await expect(page.getByLabel(fieldLabel("Recovery Server"))).toHaveValue(
    rescue.id,
  );
  const mapping = page.getByLabel("Restore /dev/vda onto");
  await expect(mapping).toHaveValue("/dev/nvme0n1");
  await expect(
    mapping.locator("option", { hasText: "/dev/sdc" }),
  ).toBeDisabled();
  await expect(
    mapping.locator("option", { hasText: "too small" }),
  ).toBeDisabled();
  await shot("recovery-machine-target");
  await page.getByRole("button", { name: "Review restore" }).click();
  assert.deepEqual(planned.disks, { "/dev/vda": "/dev/nvme0n1" });
  assert.equal(planned.environmentId, rescue.id);
  await expect(
    page.getByText("Everything on these disks is erased"),
  ).toBeVisible();
  await page.getByRole("button", { name: "Continue to confirm" }).click();
  const erase = page.getByRole("button", { name: "Erase disks and restore" });
  await expect(erase).toBeDisabled();
  await page.getByLabel("Type storage-01 to confirm").fill("storage-0");
  await expect(erase).toBeDisabled();
  await page.getByLabel("Type storage-01 to confirm").fill("storage-01");
  await shot("recovery-machine-confirm");
  await erase.click();
  assert.deepEqual(ran, { digest: "d1", confirm: "storage-01" });
  await page.getByRole("button", { name: "Back to recovery" }).click();

  // Recovery media.
  await page.getByLabel("Recovery Server name").fill("recovery-2026");
  await page
    .getByRole("button", { name: "Create recovery command" })
    .first()
    .click();
  assert.equal(installed.method, "recovery");
  await expect(page.getByLabel("Command for the live system")).toHaveValue(
    /--method recovery/,
  );
  await page.getByText("Netboot with iPXE").click();
  await expect(page.getByLabel("iPXE script")).toHaveValue(/#!ipxe/);

  // A container source in the policy editor.
  await page.route(/\/api\/backup-repositories(\?.*)?$/, (r) =>
    r.request().method() === "GET"
      ? json(r, [
          {
            id: "r1",
            name: "primary",
            kind: "local",
            config: {},
            enabled: true,
            immutability: "",
            url: "/srv/backups",
            hasPassword: true,
            envKeys: [],
            policies: 0,
            snapshots: 0,
            version: 1,
            createdAt: iso(100),
            check: null,
            verify: null,
            size: null,
            queue: [],
            sharedEnv: {},
          },
        ])
      : r.fallback(),
  );
  await page.route(/\/api\/backup-policies\/review$/, (r) =>
    json(r, {
      action: "",
      target: [],
      changes: [],
      total: 0,
      hidden: 0,
      prerequisites: [],
      access: [],
      notifies: [],
      effects: [],
      runs: "",
      blocked: false,
    }),
  );
  await page.route(/\/api\/backup-policies(\?.*)?$/, (r) => {
    if (r.request().method() === "POST") {
      saved = JSON.parse(r.request().postData());
      return json(r, { id: "p1", version: 1, warnings: [] });
    }
    return json(r, []);
  });
  await page.getByRole("tab", { name: "Policies" }).click();
  await page.getByRole("button", { name: "New policy" }).first().click();
  await page.getByLabel(fieldLabel("Name")).fill("shop");
  await page.getByLabel("Kind").first().selectOption("container");
  await page.getByLabel(fieldLabel("Container")).fill("shop-db");
  await page.getByRole("radio", { name: /Run commands inside it/ }).check();
  await page
    .getByLabel("Before the copy, inside the container")
    .fill("pg_dumpall\n-f\n/var/lib/postgresql/data/dump.sql");
  await page.getByLabel(/Also save the image/).check();
  await shot("recovery-source-editor");
  await page.getByRole("button", { name: "Review policy" }).click();
  await page.getByRole("button", { name: "Save policy" }).click();
  await expect.poll(() => saved).not.toBeNull();
  assert.deepEqual(
    {
      kind: saved.sources[0].kind,
      container: saved.sources[0].container,
      consistency: saved.sources[0].consistency,
      preExec: saved.sources[0].preExec,
      includeImage: saved.sources[0].includeImage,
    },
    {
      kind: "container",
      container: "shop-db",
      consistency: "exec",
      preExec: ["pg_dumpall", "-f", "/var/lib/postgresql/data/dump.sql"],
      includeImage: true,
    },
  );

  // Phones: no sideways scrolling in the list or the wizard.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("tab", { name: "Recovery" }).click();
  await shot("recovery-mobile-list");
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Recovery overflows on mobile",
  );
  await page
    .getByRole("region", { name: "Containers and machines" })
    .getByRole("button", { name: "storage-01", exact: true })
    .click();
  await shot("recovery-mobile-wizard");
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "The restore wizard overflows on mobile",
  );
  assert.deepEqual(errors, []);
  console.log(
    "Recovery browser checks passed: protected containers and machines with tests, point-in-time selection, container restore alongside with a port conflict and its fix, review, run and live progress, replacing with a typed name, bare-metal disk mapping with in-use and small disks refused, erase confirmation, recovery media with iPXE, the container source editor and mobile layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
