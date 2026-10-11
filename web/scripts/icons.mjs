// Renders web/public/icons/icon.svg into the PNG sizes the web app
// manifest and Apple devices use: node scripts/icons.mjs (needs a
// Chromium-based browser; WMI_BROWSER_EXECUTABLE points at one).
import { readFileSync } from "node:fs";
import { chromium } from "playwright";

const svg = readFileSync(
  new URL("../public/icons/icon.svg", import.meta.url),
  "utf8",
);
const browser = await chromium.launch(
  process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {},
);
const outputs = [
  ["icon-192.png", 192, false],
  ["icon-512.png", 512, false],
  ["apple-touch-icon.png", 180, false],
  // Maskable icons keep their content within the central 80% safe zone.
  ["maskable-512.png", 512, true],
];
for (const [name, size, maskable] of outputs) {
  const page = await browser.newPage({
    viewport: { width: size, height: size },
  });
  const inner = maskable
    ? `<div style="width:${size}px;height:${size}px;background:#142c2b;display:grid;place-items:center"><div style="width:${size * 0.8}px;height:${size * 0.8}px">${svg}</div></div>`
    : `<div style="width:${size}px;height:${size}px">${svg}</div>`;
  await page.setContent(
    `<html><body style="margin:0;background:transparent">${inner}</body></html>`,
  );
  await page.screenshot({
    path: new URL(`../public/icons/${name}`, import.meta.url).pathname.replace(
      /^\/([A-Za-z]:)/,
      "$1",
    ),
    omitBackground: !maskable,
  });
  await page.close();
}
await browser.close();
