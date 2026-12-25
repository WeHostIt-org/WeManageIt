// Renders the product icons in every size the web app and WeManageIt
// Desktop use: node scripts/icons.mjs (needs a Chromium-based browser;
// WMI_BROWSER_EXECUTABLE points at one).
//
// The sources are two pixel drawings per product: favicon.svg (a 24 by 24
// tile, for 48 pixels and less) and icon.svg (a 64 by 64 box on a clear
// background, for everything larger). The full WeManageIt's are in
// public/icons/, each standalone app's in public/icons/<edition>/; Core
// serves the running edition's under /icons/ (internal/server/icons.go).
// Drawings are enlarged by whole steps wherever the size allows, so every
// pixel stays square.
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";

const icons = fileURLToPath(new URL("../public/icons/", import.meta.url));
const desktop = fileURLToPath(
  new URL("../../desktop/packaging/icons/", import.meta.url),
);
const desktopApp = fileURLToPath(
  new URL("../../desktop/app/icons/app/", import.meta.url),
);
const editions = ["full", "status", "observe", "vulnerabilities", "backup"];
// The favicon tile's own background, behind icons that may not be clear.
const tile = "#141414";

const browser = await chromium.launch(
  process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {},
);
const page = await browser.newPage();

/** render draws an SVG `inner` pixels wide in the middle of a PNG of
 * `size` pixels, on `background` or on nothing. */
async function render(svg, size, { inner = size, background } = {}) {
  await page.setViewportSize({ width: size, height: size });
  const at = Math.floor((size - inner) / 2);
  await page.setContent(
    `<style>body{margin:0;background:${background ?? "transparent"}}svg{position:absolute;display:block;left:${at}px;top:${at}px;width:${inner}px;height:${inner}px}</style>${svg}`,
  );
  return page.screenshot({ omitBackground: !background });
}

/** ico packs PNGs, by size, into a Windows icon. */
function ico(images) {
  const head = Buffer.alloc(6 + 16 * images.length);
  head.writeUInt16LE(1, 2);
  head.writeUInt16LE(images.length, 4);
  let offset = head.length;
  images.forEach(([size, png], i) => {
    const at = 6 + 16 * i;
    head.writeUInt8(size % 256, at);
    head.writeUInt8(size % 256, at + 1);
    head.writeUInt16LE(1, at + 4);
    head.writeUInt16LE(32, at + 6);
    head.writeUInt32LE(png.length, at + 8);
    head.writeUInt32LE(offset, at + 12);
    offset += png.length;
  });
  return Buffer.concat([head, ...images.map(([, png]) => png)]);
}

/** icns packs PNGs, by Apple's four-letter type, into a macOS icon. */
function icns(images) {
  const chunk = (type, body) => {
    const head = Buffer.alloc(8);
    head.write(type, 0, "latin1");
    head.writeUInt32BE(body.length + 8, 4);
    return Buffer.concat([head, body]);
  };
  return chunk(
    "icns",
    Buffer.concat(images.map(([type, png]) => chunk(type, png))),
  );
}

mkdirSync(desktop, { recursive: true });
mkdirSync(desktopApp, { recursive: true });
for (const edition of editions) {
  const dir = edition === "full" ? icons : `${icons}${edition}/`;
  const favicon = readFileSync(`${dir}favicon.svg`, "utf8");
  const icon = readFileSync(`${dir}icon.svg`, "utf8");
  const png = {};
  for (const size of [16, 24, 32, 48]) png[size] = await render(favicon, size);
  for (const size of [64, 128, 192, 256, 512, 1024])
    png[size] = await render(icon, size);
  const pack = (sizes) => ico(sizes.map((size) => [size, png[size]]));

  writeFileSync(`${dir}favicon.ico`, pack([16, 32, 48]));
  writeFileSync(`${dir}icon-192.png`, png[192]);
  writeFileSync(`${dir}icon-512.png`, png[512]);
  // Apple devices put clear icons on black and round the corners.
  writeFileSync(
    `${dir}apple-touch-icon.png`,
    await render(icon, 180, { inner: 128, background: tile }),
  );
  // Maskable icons keep their content within the central 80% circle.
  writeFileSync(
    `${dir}maskable-512.png`,
    await render(icon, 512, { inner: 384, background: tile }),
  );

  // The desktop client's window shows the icon of the server's edition.
  writeFileSync(`${desktopApp}${edition}.png`, png[128]);
  if (edition !== "full") continue;

  // Its packages are one app for every edition: WeManageIt's own icon.
  for (const size of [16, 24, 32, 48, 64, 128, 256, 512])
    writeFileSync(`${desktop}${size}.png`, png[size]);
  writeFileSync(
    `${desktop}wemanageit-desktop.ico`,
    pack([16, 24, 32, 48, 64, 128, 256]),
  );
  writeFileSync(
    `${desktop}wemanageit-desktop.icns`,
    icns([
      ["ic07", png[128]],
      ["ic08", png[256]],
      ["ic09", png[512]],
      ["ic10", png[1024]],
      ["ic11", png[32]],
      ["ic12", png[64]],
      ["ic13", png[256]],
      ["ic14", png[512]],
    ]),
  );
}
await browser.close();
